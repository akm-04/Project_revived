#!/usr/bin/env python3
"""Publish one asset-experimental tree to the real-client test harness.

The OTA code build reads exactly one recovered folder, so a task test that only
points recovered_res_path at work/asset_experimental/<task>/res would drop every
already accepted file in inputs/Recovered_assets/Recovered/res. This wrapper
therefore stages the accepted tree with the task's files laid on top into one
merged tree under tmp/asset/test_res/<task>/res, points recovered_res_path at
that merged tree, builds a silent code release with the lazy refresh and
publishes it. --restore points the setting back at the accepted tree and
deletes the stage. The accepted tree is kept in the lane's LIVE.json.

--event <activity_id> also opens a recovered activity window on the phone: after
the code release is published it deploys a DISPLAY definition and schedules it
globally for --days, recording the definition revision and the global group in
LIVE.json. --restore ends those recorded events before it switches the res tree
back, and never touches an event it did not start. The operator cannot close a
group before it starts, so --restore refuses a recorded SCHEDULED group instead
of leaving it joinable for servers that appear later.
"""

import argparse
import csv
import errno
import fcntl
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from contextlib import contextmanager
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path, PurePosixPath

SCRIPT_DIRECTORY = Path(__file__).resolve().parent


def find_repository_root(start):
    """The workspace root, found by its ops/state.py: this file also runs from a task scratch folder."""
    for candidate in (start, *start.parents):
        if (candidate / "ops" / "state.py").is_file():
            return candidate
    return start.parent.parent


REPO_ROOT = find_repository_root(SCRIPT_DIRECTORY)
sys.path.insert(0, str(REPO_ROOT / "ops"))
import state
import workspace_registry


def default_lane_root(repository_root):
    """The asset lane's experimental folder: the registry's when seeded, else today's literal."""
    registry = state.current_registry(repository_root)
    if registry is not None:
        return Path(repository_root) / registry.lane_map()["asset-experimental"][1]
    return Path(repository_root) / "work" / "asset_experimental"


LANE_ROOT = default_lane_root(REPO_ROOT)
LIVE_FILE = LANE_ROOT / "LIVE.json"
LOCK_FILE = LANE_ROOT / ".live.lock"
ACCEPTED_RES_PATH = REPO_ROOT / "inputs" / "Recovered_assets" / "Recovered" / "res"
STAGE_ROOT = REPO_ROOT / "tmp" / "asset" / "test_res"
ACTIVITY_IDS_FILE = REPO_ROOT / "work" / "backend_i11a" / "internal" / "content" / "events" / "activity_ids.json"
INTEGRATION_LOCK_TIMEOUT = 120
OPERATOR_BINARY = REPO_ROOT / "test_harness" / "runtime" / "bin" / "gxb-operator"
AGENT_ROOT = REPO_ROOT / "test_harness" / "runtime" / "agent"
PASSWORD_FILE = REPO_ROOT / "test_harness" / "runtime" / "state" / "operator_password"

TASK_ID_PATTERN = re.compile(r"x\d{2}-[a-z0-9-]+")
EXTRA_CATALOGUE_NAME = "_extra_catalogue.csv"
COPY_FALLBACK_ERRNOS = frozenset(
    {errno.EXDEV, errno.EPERM, errno.EACCES, errno.EOPNOTSUPP, errno.EMLINK, errno.ENOSYS}
)
# 1026 is the worldboss activity another owner registers (T0012 / LQ-20).
# Every activity with a shipped definition in the deployed backend is a built
# event with its own archetype; a DISPLAY revision would shadow it (1149, 11-29).
RESERVED_ACTIVITY_IDS = frozenset({1026})
SHIPPED_DEFINITIONS_DIR = REPO_ROOT / "test_harness" / "backend" / "internal" / "content" / "events" / "definitions"


def reserved_activity_ids():
    shipped = {int(path.stem) for path in SHIPPED_DEFINITIONS_DIR.glob("*.json") if path.stem.isdigit()}
    return RESERVED_ACTIVITY_IDS | shipped
EVENT_DAY_CHOICES = (1, 3, 7)
EVENTS_LIST_LIMIT = 200
EVENTS_DEFINITION_LIST_LIMIT = 200
EVENT_LIVE_STATES = ("RUNNING", "CLAIM_WINDOW")
EVENT_UPCOMING_STATES = ("SCHEDULED", "RUNNING", "CLAIM_WINDOW")
EVENT_FINISHED_STATES = ("ENDED", "CANCELLED", "ARCHIVED")


class Refused(Exception):
    pass


@dataclass
class StagedTree:
    path: Path
    accepted_files: int
    task_files: int
    overridden: list
    copied_files: int
    total_files: int
    removed: list


def filter_password(text, password):
    if not password:
        return text
    return "".join(line for line in text.splitlines(keepends=True) if password not in line)


def resolve_task_tree(task_id, lane_root):
    if not isinstance(task_id, str) or not TASK_ID_PATTERN.fullmatch(task_id):
        raise Refused(f"task id {task_id!r} is not xNN-slug lowercase")
    base = Path(lane_root).resolve()
    tree = base
    for part in (task_id, "res", "web"):
        tree = tree / part
        if tree.is_symlink():
            raise Refused(f"{tree} is a symlink")
    try:
        resolved = tree.resolve(strict=True)
    except FileNotFoundError:
        raise Refused(f"{tree} does not exist")
    except OSError as error:
        raise Refused(f"{tree} cannot be resolved: {error}")
    if not resolved.is_dir():
        raise Refused(f"{resolved} is not a directory")
    if not resolved.is_relative_to(base):
        raise Refused(f"{resolved} is outside {base}")
    entries = list(resolved.rglob("*"))
    linked = next((entry for entry in entries if entry.is_symlink()), None)
    if linked is not None:
        raise Refused(f"{linked} is a symlink")
    if not any(entry.is_file() for entry in entries):
        raise Refused(f"{resolved} has no regular files")
    return resolved, resolved.parent


def resolve_accepted_tree(accepted_res_path):
    if not accepted_res_path:
        raise Refused("LIVE.json has no accepted_res_path to restore")
    root = Path(accepted_res_path)
    if not root.is_absolute():
        raise Refused(f"accepted_res_path {accepted_res_path!r} is not absolute")
    try:
        resolved = root.resolve(strict=True)
    except FileNotFoundError:
        raise Refused(f"accepted_res_path {accepted_res_path!r} does not exist")
    except OSError as error:
        raise Refused(f"accepted_res_path {accepted_res_path!r} cannot be resolved: {error}")
    if not resolved.is_dir():
        raise Refused(f"{resolved} is not a directory")
    if not (resolved / "web").is_dir():
        raise Refused(f"{resolved} has no web folder")
    return resolved


def resolve_restore_tree(live):
    """The accepted tree --restore points back at; the canonical accepted res when LIVE has no usable record."""
    recorded = live.get("accepted_res_path")
    if not isinstance(recorded, str) or not recorded:
        recorded = str(ACCEPTED_RES_PATH)
    return resolve_accepted_tree(recorded)


def regular_files(root):
    """Every regular file under root, sorted; a symlink anywhere is refused like a task tree is."""
    found = []
    for directory, directory_names, file_names in os.walk(root, followlinks=False):
        for name in directory_names:
            path = Path(directory) / name
            if path.is_symlink():
                raise Refused(f"{path} is a symlink")
        for name in file_names:
            path = Path(directory) / name
            if path.is_symlink():
                raise Refused(f"{path} is a symlink")
            if path.is_file():
                found.append(path)
    found.sort()
    return found


def prepare_destination(destination, stage_path, overridden):
    """Make the parent path and clear whatever the task is about to replace; record each replaced path."""
    relative_text = destination.relative_to(stage_path).as_posix()
    parent = destination.parent
    while parent != stage_path:
        if parent.exists() and not parent.is_dir():
            parent.unlink()
            overridden.add(parent.relative_to(stage_path).as_posix())
        parent = parent.parent
    destination.parent.mkdir(parents=True, exist_ok=True)
    if destination.is_symlink() or destination.is_file():
        destination.unlink()
        overridden.add(relative_text)
        return
    if destination.is_dir():
        for removed in regular_files(destination):
            overridden.add(removed.relative_to(stage_path).as_posix())
        shutil.rmtree(destination)
        overridden.add(relative_text)


def link_or_copy(source, destination):
    try:
        os.link(source, destination)
        return "hardlink"
    except OSError as error:
        if error.errno not in COPY_FALLBACK_ERRNOS:
            raise Refused(f"cannot hardlink {source} to {destination}: {error}")
        shutil.copy2(source, destination)
        return "copy"


def read_removal_list(task_root):
    """<task>/REMOVE.txt: one res/web-relative path per line that the stage must not carry (blank and # lines skipped)."""
    removal_file = task_root.parent / "REMOVE.txt"
    if not removal_file.exists():
        return []
    paths = []
    for line in removal_file.read_text().splitlines():
        text = line.strip()
        if not text or text.startswith("#"):
            continue
        relative = PurePosixPath(text)
        if relative.is_absolute() or ".." in relative.parts:
            raise Refused(f"REMOVE.txt path {text!r} must be res/web-relative")
        if (task_root / "web" / relative).exists():
            raise Refused(f"REMOVE.txt path {text!r} is also supplied by the task tree")
        paths.append(relative)
    return paths


def remove_listed_files(stage_path, removal_paths):
    removed = []
    for relative in removal_paths:
        target = stage_path / "web" / relative
        if not target.is_file() or target.is_symlink():
            raise Refused(f"REMOVE.txt path {relative.as_posix()!r} is not a file in the staged tree")
        target.unlink()
        removed.append(f"web/{relative.as_posix()}")
    return removed


def read_extra_catalogue(path):
    """One _extra_catalogue.csv as (path, md5, size) rows; a malformed row, a duplicate or an unsafe path is refused."""
    if not path.exists():
        return []
    rows = []
    seen = set()
    with path.open(newline="") as handle:
        for number, record in enumerate(csv.reader(handle), start=1):
            if number == 1 and len(record) == 3 and record[0].strip() == "path":
                continue
            if len(record) != 3:
                raise Refused(f"{path} row {number} has {len(record)} fields")
            catalog_path = record[0].strip().replace("\\", "/")
            digest = record[1].strip().lower()
            parts = catalog_path.split("/")
            if not catalog_path or catalog_path.startswith("/") or any(part in ("", ".", "..") for part in parts):
                raise Refused(f"{path} row {number} has an unsafe path {catalog_path!r}")
            if not re.fullmatch(r"[0-9a-f]{32}", digest):
                raise Refused(f"{path} row {number} has md5 {record[1]!r}")
            try:
                size = int(record[2].strip())
            except ValueError:
                raise Refused(f"{path} row {number} has size {record[2]!r}")
            if size <= 0:
                raise Refused(f"{path} row {number} has size {record[2]!r}")
            if catalog_path in seen:
                raise Refused(f"{path} row {number} repeats {catalog_path}")
            seen.add(catalog_path)
            rows.append((catalog_path, digest, size))
    return rows


def merged_extra_catalogue(accepted_rows, task_rows):
    """Accepted order, a task row with the same path replacing it in place, new task rows appended."""
    merged = list(accepted_rows)
    positions = {row[0]: position for position, row in enumerate(merged)}
    replaced = 0
    for row in task_rows:
        position = positions.get(row[0])
        if position is None:
            positions[row[0]] = len(merged)
            merged.append(row)
            continue
        merged[position] = row
        replaced += 1
    return merged, replaced


def staged_extra_file(stage_path, catalog_path):
    """The staged file for a catalogue path, through the same candidate forms the OTA build reads."""
    parts = catalog_path.split("/")
    candidates = []

    def add(relative):
        if relative and relative not in candidates:
            candidates.append(relative)

    add(parts)
    if parts and parts[0] == "res":
        add(parts[1:])
    if len(parts) >= 2 and parts[0] == "res" and parts[1] == "web":
        add(["res", *parts[2:]])
        add(parts[2:])
    for relative in candidates:
        candidate = stage_path.joinpath(*relative)
        if candidate.is_file() and not candidate.is_symlink():
            return candidate
    return None


def file_md5(path):
    digest = hashlib.md5()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def verify_extra_rows(stage_path, rows):
    """Keep the rows the stage carries and verifies; drop a missing file and refuse a byte mismatch."""
    kept = []
    dropped = []
    for catalog_path, digest, size in rows:
        staged = staged_extra_file(stage_path, catalog_path)
        if staged is None:
            dropped.append(catalog_path)
            continue
        if staged.stat().st_size != size or file_md5(staged) != digest:
            raise Refused(f"{staged} does not match extra catalogue row {catalog_path}")
        kept.append((catalog_path, digest, size))
    return kept, dropped


def write_extra_catalogue(stage_path, rows):
    target = stage_path / EXTRA_CATALOGUE_NAME
    with target.open("w", newline="") as handle:
        writer = csv.writer(handle, lineterminator="\n")
        writer.writerow(["path", "md5", "size"])
        writer.writerows(rows)


def stage_merged_tree(task_id, accepted_root, task_root):
    removal_paths = read_removal_list(task_root)
    accepted_extra_rows = read_extra_catalogue(accepted_root / EXTRA_CATALOGUE_NAME)
    task_extra_rows = read_extra_catalogue(task_root / EXTRA_CATALOGUE_NAME)
    stage_path = STAGE_ROOT / task_id / "res"
    shutil.rmtree(STAGE_ROOT / task_id, ignore_errors=True)
    stage_path.mkdir(parents=True)
    overridden = set()
    copied_files = 0
    file_counts = []
    for source_root in (accepted_root, task_root):
        sources = regular_files(source_root)
        file_counts.append(len(sources))
        for source in sources:
            if source == source_root / EXTRA_CATALOGUE_NAME:
                continue
            destination = stage_path / source.relative_to(source_root)
            prepare_destination(destination, stage_path, overridden)
            if link_or_copy(source, destination) == "copy":
                copied_files += 1
    removed = remove_listed_files(stage_path, removal_paths)
    merged_rows, replaced = merged_extra_catalogue(accepted_extra_rows, task_extra_rows)
    merged_rows, dropped_rows = verify_extra_rows(stage_path, merged_rows)
    if accepted_extra_rows or task_extra_rows:
        write_extra_catalogue(stage_path, merged_rows)
    print(
        f"extra rows: accepted {len(accepted_extra_rows)}, task {len(task_extra_rows)}, "
        f"replaced {replaced}, dropped {len(dropped_rows)}, merged {len(merged_rows)}"
    )
    return StagedTree(
        path=stage_path,
        accepted_files=file_counts[0],
        task_files=file_counts[1],
        overridden=sorted(overridden),
        copied_files=copied_files,
        total_files=len(regular_files(stage_path)),
        removed=removed,
    )


def is_staged_path(path_text):
    if not isinstance(path_text, str) or not path_text:
        return False
    try:
        return Path(path_text).resolve().is_relative_to(STAGE_ROOT.resolve())
    except (OSError, ValueError):
        return False


def staged_task_from_live(live):
    task_id = live.get("live_task")
    if isinstance(task_id, str) and TASK_ID_PATTERN.fullmatch(task_id):
        return task_id
    live_res_path = live.get("live_res_path")
    if not isinstance(live_res_path, str):
        return None
    try:
        relative = Path(live_res_path).resolve().relative_to(STAGE_ROOT.resolve())
    except (OSError, ValueError):
        return None
    return relative.parts[0] if relative.parts else None


def remove_staged_tree(task_id):
    if not isinstance(task_id, str) or not TASK_ID_PATTERN.fullmatch(task_id):
        return None
    stage_directory = STAGE_ROOT / task_id
    shutil.rmtree(stage_directory, ignore_errors=True)
    return stage_directory


def load_live():
    if not LIVE_FILE.exists():
        return {}
    try:
        document = json.loads(LIVE_FILE.read_text())
    except (OSError, json.JSONDecodeError) as error:
        raise Refused(f"{LIVE_FILE} is unreadable: {error}")
    if not isinstance(document, dict):
        raise Refused(f"{LIVE_FILE} is not a JSON object")
    return document


def record_accepted(live, current_recovered_res_path):
    # An empty accepted path is still a recorded answer; re-recording would accept an experimental tree.
    if "accepted_res_path" in live:
        return False
    accepted_path = current_recovered_res_path
    if is_staged_path(accepted_path):
        accepted_path = str(ACCEPTED_RES_PATH)
    live["accepted_res_path"] = accepted_path
    return True


def write_live(live):
    LIVE_FILE.parent.mkdir(parents=True, exist_ok=True)
    descriptor, temporary = tempfile.mkstemp(dir=LIVE_FILE.parent, prefix=".LIVE-", suffix=".json")
    try:
        with os.fdopen(descriptor, "w") as handle:
            json.dump(live, handle, indent=2, sort_keys=True)
            handle.write("\n")
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, LIVE_FILE)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


@contextmanager
def integration_lock():
    """integration.lock first, then this lane's .live.lock (H2); a timeout is a refusal carrying the holder."""
    try:
        with workspace_registry.lock("integration", "asset-publish", INTEGRATION_LOCK_TIMEOUT, REPO_ROOT):
            yield
    except workspace_registry.LockTimeout as error:
        raise Refused(str(error))


@contextmanager
def lane_lock():
    LANE_ROOT.mkdir(parents=True, exist_ok=True)
    handle = open(LOCK_FILE, "a+")
    try:
        try:
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise Refused("another publish is running")
        yield
    finally:
        handle.close()


def read_password():
    try:
        text = PASSWORD_FILE.read_text()
    except OSError as error:
        raise Refused(f"cannot read {PASSWORD_FILE}: {error}")
    lines = text.splitlines()
    if not lines or not lines[0]:
        raise Refused(f"{PASSWORD_FILE} is empty")
    return lines[0]


def run_operator(arguments, password, stdin_text=None):
    if not OPERATOR_BINARY.is_file():
        raise Refused(f"{OPERATOR_BINARY} is missing")
    command = [str(OPERATOR_BINARY), "--root", str(AGENT_ROOT), *arguments]
    options = {"input": stdin_text, "capture_output": True, "text": True}
    if stdin_text is None:
        options["stdin"] = subprocess.DEVNULL
    try:
        completed = subprocess.run(command, **options)
    except OSError as error:
        raise Refused(f"cannot run {OPERATOR_BINARY}: {error}")
    if completed.returncode == 0:
        return completed.stdout
    shown = filter_password(completed.stdout + completed.stderr, password)
    if shown.strip():
        print(shown.rstrip("\n"))
    raise Refused(f"{arguments[0]} failed with exit code {completed.returncode}")


def json_objects(text):
    decoder = json.JSONDecoder()
    objects = []
    index = 0
    while index < len(text):
        while index < len(text) and text[index].isspace():
            index += 1
        if index >= len(text):
            break
        try:
            value, end = decoder.raw_decode(text, index)
        except json.JSONDecodeError:
            newline = text.find("\n", index)
            if newline < 0:
                break
            index = newline + 1
            continue
        objects.append(value)
        index = end
    return objects


def last_json_object(output, what):
    objects = json_objects(output)
    if not objects or not isinstance(objects[-1], dict):
        raise Refused(f"{what} printed no JSON object")
    return objects[-1]


def operation_result(output, what):
    reply = last_json_object(output, what)
    result = reply.get("result")
    if not isinstance(result, dict):
        raise Refused(f"{what} answered no result object")
    return result


def read_status(password):
    output = run_operator(["read", "ota.status"], password)
    try:
        status = json.loads(output)
    except json.JSONDecodeError as error:
        shown = filter_password(output, password)
        if shown.strip():
            print(shown.rstrip("\n"))
        raise Refused(f"ota.status did not answer JSON: {error}")
    settings = status.get("settings")
    if not isinstance(settings, dict):
        raise Refused("ota.status answered no settings object")
    return status, settings


def set_recovered_res_path(settings, path_text, reason, password):
    next_settings = dict(settings)
    next_settings["recovered_res_path"] = path_text
    run_operator(
        ["cmd", "ota.settings.set", "--reason", reason, json.dumps(next_settings)],
        password,
    )


def build_code_release(version, password):
    output = run_operator(
        ["ota", "build", "--lane", "code", "--version", version, "--lazy-refresh"],
        password,
    )
    objects = json_objects(output)
    if not objects:
        raise Refused("ota build printed no operation document")
    operation = objects[-1]
    if not isinstance(operation, dict):
        raise Refused("ota build printed no operation document")
    if operation.get("state") != "DONE":
        detail = operation.get("error") or "the build operation did not finish"
        raise Refused(f"ota build is {operation.get('state')}: {detail}")
    result = operation.get("result")
    report = result.get("report") if isinstance(result, dict) else None
    if not isinstance(report, dict):
        raise Refused("the build operation carried no build report")
    recovered_lazy_rows = report.get("lazy_recovered")
    if not isinstance(recovered_lazy_rows, int):
        raise Refused("the build report has no lazy_recovered count")
    release_version = report.get("version") or version
    return release_version, recovered_lazy_rows


def publish_release(version, reason, password):
    run_operator(["ota", "publish", version, "--reason", reason], password)


def load_activity_ids():
    try:
        document = json.loads(ACTIVITY_IDS_FILE.read_text())
    except (OSError, json.JSONDecodeError) as error:
        raise Refused(f"cannot read {ACTIVITY_IDS_FILE}: {error}")
    identifiers = document.get("activity_ids") if isinstance(document, dict) else None
    if not isinstance(identifiers, list):
        raise Refused(f"{ACTIVITY_IDS_FILE} has no activity_ids list")
    known = set()
    for identifier in identifiers:
        if not isinstance(identifier, int) or isinstance(identifier, bool):
            raise Refused(f"{ACTIVITY_IDS_FILE} holds a non-integer activity id")
        known.add(identifier)
    return frozenset(known)


def validate_event_request(event_ids):
    """Local refusals before any operator call: duplicates, built owners and non-client ids."""
    if not event_ids:
        return
    known = load_activity_ids()
    seen = set()
    for activity_id in event_ids:
        if activity_id in seen:
            raise Refused(f"activity {activity_id} is given more than once")
        seen.add(activity_id)
        if activity_id in reserved_activity_ids():
            raise Refused(f"activity {activity_id} already has a built event owner; the asset wrapper cannot open it")
        if activity_id not in known:
            raise Refused(f"activity {activity_id} is not a client activity id in {ACTIVITY_IDS_FILE}")


def page_occurrences(page):
    rows = []
    for row in page.get("occurrences") or []:
        if isinstance(row, dict):
            rows.append(row)
    for group in page.get("groups") or []:
        if not isinstance(group, dict):
            continue
        for row in group.get("occurrences") or []:
            if isinstance(row, dict):
                rows.append(row)
    return rows


def activity_ids_in_states(page, states):
    return {
        row.get("activity_id")
        for row in page_occurrences(page)
        if row.get("state") in states and isinstance(row.get("activity_id"), int)
    }


def recorded_activity_ids(live):
    records = live.get("events")
    if not isinstance(records, list):
        return set()
    return {
        record.get("activity_id")
        for record in records
        if isinstance(record, dict) and isinstance(record.get("activity_id"), int)
    }


def read_events_list(password):
    output = run_operator(["read", "events.list", f"limit={EVENTS_LIST_LIMIT}"], password)
    try:
        page = json.loads(output)
    except json.JSONDecodeError as error:
        shown = filter_password(output, password)
        if shown.strip():
            print(shown.rstrip("\n"))
        raise Refused(f"events.list did not answer JSON: {error}")
    if not isinstance(page, dict):
        raise Refused("events.list answered no JSON object")
    return page


def check_foreign_events(event_ids, live, password):
    """Refuse an id another owner already runs; returns the page that was read."""
    page = read_events_list(password)
    foreign = activity_ids_in_states(page, EVENT_LIVE_STATES) - recorded_activity_ids(live)
    blocked = [activity_id for activity_id in event_ids if activity_id in foreign]
    if blocked:
        raise Refused(f"activity {blocked[0]} already has a RUNNING or CLAIM_WINDOW event the wrapper did not start")
    return page


def next_free_revision(activity_id, reason, password):
    payload = json.dumps({"activity_id": activity_id, "limit": EVENTS_DEFINITION_LIST_LIMIT})
    output = run_operator(["cmd", "events.definition.list", "--reason", reason, payload], password)
    definitions = operation_result(output, "events.definition.list").get("definitions")
    if not isinstance(definitions, list):
        raise Refused("events.definition.list answered no definitions list")
    revisions = [
        row.get("revision")
        for row in definitions
        if isinstance(row, dict) and isinstance(row.get("revision"), int)
    ]
    return max(revisions, default=0) + 1


def deploy_display_definition(activity_id, revision, days, reason, password):
    payload = json.dumps(
        {
            "activity_id": activity_id,
            "revision": revision,
            "archetype": "DISPLAY",
            "client_requirements": {},
            "default_days": days,
        }
    )
    output = run_operator(["cmd", "events.definition.deploy", "--reason", reason, payload], password)
    result = operation_result(output, "events.definition.deploy")
    if result.get("activity_id") != activity_id or not isinstance(result.get("revision"), int):
        raise Refused("events.definition.deploy answered no definition for this activity")
    return result


def utc_now_text():
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def schedule_global_event(activity_id, days, start, reason, password):
    # The GUI's duration presets run from now (duration_picker.js:15); an
    # omitted start would hold the test window until the next 05:00 GMT+8 day.
    payload = json.dumps(
        {"activity_id": activity_id, "scope": "global", "start": start, "duration": f"{days}d"}
    )
    output = run_operator(["cmd", "events.schedule", "--reason", reason, payload], password)
    result = operation_result(output, "events.schedule")
    group = result.get("group")
    if not isinstance(group, dict) or not isinstance(group.get("group_id"), int):
        raise Refused("the global schedule answered no group_id")
    occurrences = result.get("occurrences")
    if not isinstance(occurrences, list):
        raise Refused("the global schedule answered no occurrences list")
    return result


def replace_event_record(live, record):
    records = live.get("events")
    if not isinstance(records, list):
        records = []
    records = [
        entry
        for entry in records
        if not (isinstance(entry, dict) and entry.get("activity_id") == record["activity_id"])
    ]
    records.append(record)
    live["events"] = records


def start_requested_events(event_ids, days, upcoming_ids, live, reason, password):
    """Deploy and schedule each requested activity, writing LIVE.json after every started step."""
    for activity_id in event_ids:
        if activity_id in upcoming_ids:
            print(f"event: activity {activity_id} already runs from this wrapper; not scheduled again")
            continue
        revision = next_free_revision(activity_id, reason, password)
        deployed = deploy_display_definition(activity_id, revision, days, reason, password)
        record = {
            "activity_id": activity_id,
            "definition_revision": deployed["revision"],
            "group_id": None,
            "occurrence_ids": [],
        }
        replace_event_record(live, record)
        write_live(live)
        print(f"event: activity {activity_id} definition revision {deployed['revision']} deployed")
        try:
            scheduled = schedule_global_event(activity_id, days, utc_now_text(), reason, password)
        except Refused:
            print(
                f"event: activity {activity_id} was deployed but not scheduled; "
                "LIVE.json keeps its definition revision for --restore"
            )
            raise
        group = scheduled["group"]
        record["group_id"] = group["group_id"]
        record["occurrence_ids"] = [
            occurrence["id"]
            for occurrence in scheduled["occurrences"]
            if isinstance(occurrence, dict) and isinstance(occurrence.get("id"), int)
        ]
        replace_event_record(live, record)
        write_live(live)
        print(
            f"event: activity {activity_id} scheduled globally as group {group['group_id']} "
            f"({group.get('state')}) for {days}d"
        )


def group_end_actions(group, activity_id):
    """End commands for one recorded group; events.end_now refuses a group before it starts."""
    state = group.get("state")
    if state in EVENT_FINISHED_STATES:
        return []
    if state in EVENT_LIVE_STATES:
        return [
            {
                "activity_id": activity_id,
                "command": "events.end_now",
                "payload": {"group_id": group["id"]},
                "revision": group.get("revision"),
            }
        ]
    raise Refused(
        f"recorded activity {activity_id} global group is {state or 'unknown'}; the operator has no "
        "command that closes a scheduled group, so --restore cannot end it. The record is kept"
    )


def restore_actions(records, page):
    """The commands that end exactly the recorded events, plus any record the page cannot confirm.

    A group that has not started refuses here: no operator command closes it, so restore stops
    before it switches the res tree and clears the record.
    """
    groups = {
        group["id"]: group
        for group in page.get("groups") or []
        if isinstance(group, dict) and isinstance(group.get("id"), int)
    }
    actions = []
    unresolved = []
    for record in records:
        if not isinstance(record, dict) or not isinstance(record.get("activity_id"), int):
            continue
        activity_id = record["activity_id"]
        group_id = record.get("group_id")
        if not isinstance(group_id, int):
            continue
        group = groups.get(group_id)
        if group is None or group.get("activity_id") != activity_id:
            unresolved.append(activity_id)
            continue
        actions.extend(group_end_actions(group, activity_id))
    return actions, unresolved


def end_recorded_events(live, reason, password):
    """End the events this wrapper started before --restore switches the res tree back."""
    records = live.get("events")
    if not isinstance(records, list) or not records:
        return 0
    page = read_events_list(password)
    actions, unresolved = restore_actions(records, page)
    if unresolved:
        raise Refused(
            f"cannot find the recorded event of activity {unresolved[0]} in events.list; "
            "nothing was ended and the record is kept"
        )
    for action in actions:
        if not isinstance(action["revision"], int):
            raise Refused(f"events.list gave no revision for activity {action['activity_id']}; nothing more was ended")
        print(f"event: ending activity {action['activity_id']} with {action['command']} {json.dumps(action['payload'])}")
        run_operator(
            ["cmd", action["command"], "--reason", reason, "--revision", str(action["revision"]), json.dumps(action["payload"])],
            password,
        )
    if not actions:
        print("events: recorded events are already ended")
    return len(actions)


def print_summary(label, res_tree, release_version, recovered_lazy_rows, staged):
    print(f"task: {label}")
    print(f"res path: {res_tree}")
    if staged is not None:
        print(f"staged tree: {staged.path}")
        print(
            f"staged files: {staged.total_files} "
            f"(accepted {staged.accepted_files}, task {staged.task_files}, "
            f"overridden {len(staged.overridden)}, removed {len(staged.removed)}, copied {staged.copied_files})"
        )
        for relative_text in staged.overridden:
            print(f"override: {relative_text}")
        for relative_text in staged.removed:
            print(f"remove: {relative_text}")
    print(f"release: {release_version}")
    print(f"recovered lazy rows: {recovered_lazy_rows}")
    print("OK")


def publish(task_id, restore=False, event_ids=(), days=1):
    if event_ids:
        validate_event_request(event_ids)
    with integration_lock(), lane_lock():
        live = load_live()
        previous_live = dict(live)
        if restore:
            res_root = resolve_restore_tree(live)
            res_tree = res_root / "web"
            label = "restore"
            task_root = None
        else:
            res_tree, task_root = resolve_task_tree(task_id, LANE_ROOT)
            res_root = None
            label = task_id
        password = read_password()
        logged_in = False
        try:
            run_operator(["login"], password, stdin_text=password + "\n")
            logged_in = True
            reason = "asset test restore accepted tree" if restore else f"asset test publish {label}"
            status, settings = read_status(password)
            current_recovered_res_path = settings.get("recovered_res_path")
            if not isinstance(current_recovered_res_path, str):
                raise Refused("ota.status settings carry no recovered_res_path")
            if record_accepted(live, current_recovered_res_path):
                write_live(live)
                if live["accepted_res_path"] != current_recovered_res_path:
                    print(f"accepted tree: {live['accepted_res_path']} (live setting pointed at a task stage)")
            next_version = status.get("next_version")
            if not isinstance(next_version, str) or not next_version:
                raise Refused("no OTA release exists yet; the lead publishes the first release before asset tests")
            upcoming_ids = set()
            if restore:
                end_recorded_events(live, reason, password)
            elif event_ids:
                page = check_foreign_events(event_ids, live, password)
                upcoming_ids = activity_ids_in_states(page, EVENT_UPCOMING_STATES) & recorded_activity_ids(live)
            staged = None
            if not restore:
                accepted_root = resolve_accepted_tree(str(ACCEPTED_RES_PATH))
                staged = stage_merged_tree(task_id, accepted_root, task_root)
                res_root = staged.path
            set_recovered_res_path(settings, str(res_root), reason, password)
            release_version, recovered_lazy_rows = build_code_release(next_version, password)
            publish_release(release_version, reason, password)
            live.update(
                {
                    "live_task": None if restore else task_id,
                    "live_res_path": str(res_root),
                    "release": release_version,
                    "at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
                }
            )
            if restore:
                live["events"] = []
            write_live(live)
            if event_ids:
                start_requested_events(event_ids, days, upcoming_ids, live, reason, password)
            print_summary(label, res_tree, release_version, recovered_lazy_rows, staged)
            if restore:
                removed = remove_staged_tree(staged_task_from_live(previous_live))
                if removed is not None:
                    print(f"removed stage: {removed}")
        finally:
            if logged_in:
                try:
                    run_operator(["logout"], password)
                except Refused:
                    pass


def count_regular_files(path_text):
    if not isinstance(path_text, str) or not path_text:
        return 0
    root = Path(path_text)
    if not root.is_dir():
        return 0
    total = 0
    for entry in root.rglob("*"):
        if entry.is_symlink():
            continue
        if entry.is_file():
            total += 1
    return total


def print_status():
    live = load_live()
    if not live:
        print("no live record")
        return
    live_tree = live.get("live_res_path")
    if not isinstance(live_tree, str) or not live_tree:
        live_tree = live.get("accepted_res_path")
    report = dict(live)
    report["events"] = live.get("events", [])
    report["live_tree"] = live_tree
    report["live_tree_kind"] = "staged" if is_staged_path(live_tree) else "direct"
    report["file_count"] = count_regular_files(live_tree)
    print(json.dumps(report, indent=2, sort_keys=True))


def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Publish an asset-experimental tree through a silent OTA code release."
    )
    parser.add_argument("task_id", nargs="?", help="asset-experimental task id (xNN-slug)")
    parser.add_argument("--restore", action="store_true", help="switch back to the accepted tree and publish")
    parser.add_argument("--status", action="store_true", help="print the live record without a CLI login")
    parser.add_argument(
        "--event",
        dest="event_ids",
        action="append",
        type=int,
        default=[],
        metavar="ACTIVITY_ID",
        help="deploy and schedule a DISPLAY event for this client activity id (repeatable)",
    )
    parser.add_argument(
        "--days",
        type=int,
        choices=EVENT_DAY_CHOICES,
        default=None,
        help="how many days the scheduled event runs (default 1)",
    )
    arguments = parser.parse_args(argv)
    chosen = [arguments.task_id is not None, arguments.restore, arguments.status]
    if sum(chosen) != 1:
        parser.error("give one task id, --restore or --status")
    if arguments.event_ids and (arguments.restore or arguments.status):
        parser.error("--event applies to a task publish only")
    if arguments.days is not None and not arguments.event_ids:
        parser.error("--days needs at least one --event")
    days = arguments.days if arguments.days is not None else 1
    try:
        if arguments.status:
            print_status()
            return 0
        publish(arguments.task_id, restore=arguments.restore, event_ids=arguments.event_ids, days=days)
        return 0
    except Refused as error:
        print(f"refused: {error}")
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
