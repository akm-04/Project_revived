#!/usr/bin/env python3
"""Self-test for the staged asset-test publish script, using temporary trees and a fake operator binary."""

import contextlib
import csv
import errno
import hashlib
import importlib.util
import io
import json
import os
import shutil
import sys
import tempfile
import unittest
from contextlib import contextmanager
from pathlib import Path
from unittest import mock

MODULE_PATH = Path(__file__).resolve().with_name("asset_test_publish.py")

FAKE_OPERATOR = """#!{interpreter}
import json
import os
import sys
from pathlib import Path

state = Path(os.environ["FAKE_OPERATOR_STATE"])
arguments = sys.argv[1:]
with open(state / "calls.jsonl", "a") as handle:
    handle.write(json.dumps(arguments) + "\\n")
command = arguments[2] if len(arguments) > 2 else ""
rest = arguments[3:]


def event_state():
    path = state / "events.json"
    if not path.exists():
        return {{"definitions": {{}}, "groups": [], "next_group": 1, "next_occurrence": 1}}
    return json.loads(path.read_text())


def save_events(document):
    (state / "events.json").write_text(json.dumps(document))


def stored_password():
    path = state / "password"
    return path.read_text() if path.exists() else ""


def fail(message):
    print(message + stored_password())
    raise SystemExit(5)


if command == "login":
    (state / "password").write_text(sys.stdin.readline().rstrip("\\n"))
    raise SystemExit(0)
if command == "logout":
    raise SystemExit(0)
if command == "read" and rest[0:1] == ["ota.status"]:
    settings = json.loads((state / "settings.json").read_text())
    print(json.dumps({{"next_version": "1.631.99", "settings": settings}}))
    raise SystemExit(0)
if command == "read" and rest[0:1] == ["events.list"]:
    events = event_state()
    print(json.dumps({{"occurrences": events.get("occurrences", []), "groups": events["groups"]}}))
    raise SystemExit(0)
if command == "cmd":
    name = rest[0]
    payload = "{{}}"
    index = 1
    while index < len(rest):
        value = rest[index]
        if value.startswith("--") and index + 1 < len(rest):
            index += 2
            continue
        payload = value
        index += 1
    body = json.loads(payload)
    if name == "ota.settings.set":
        (state / "settings.json").write_text(json.dumps(body))
        raise SystemExit(0)
    if name == "events.definition.list":
        events = event_state()
        wanted = body.get("activity_id")
        rows = []
        for identifier, revisions in events["definitions"].items():
            if wanted is not None and int(identifier) != wanted:
                continue
            for entry in revisions:
                rows.append({{"activity_id": int(identifier), "revision": entry["revision"], "archetype": entry["body"].get("archetype")}})
        print(json.dumps({{"state": "APPLIED", "result": {{"definitions": rows}}, "replayed": False}}))
        raise SystemExit(0)
    if name == "events.definition.deploy":
        events = event_state()
        identifier = str(body["activity_id"])
        if os.environ.get("FAKE_OPERATOR_FAIL_DEPLOY") == identifier:
            fail("deploy exploded: ")
        existing = events["definitions"].setdefault(identifier, [])
        for entry in existing:
            if entry["revision"] == body["revision"]:
                if entry["body"] == body:
                    result = {{"activity_id": body["activity_id"], "revision": body["revision"], "sha256": "same", "created": False}}
                    print(json.dumps({{"state": "APPLIED", "result": result, "replayed": True}}))
                    raise SystemExit(0)
                raise SystemExit(6)
        existing.append({{"revision": body["revision"], "body": body}})
        save_events(events)
        result = {{"activity_id": body["activity_id"], "revision": body["revision"], "sha256": "deadbeef", "created": True}}
        print(json.dumps({{"state": "APPLIED", "result": result, "replayed": False}}))
        raise SystemExit(0)
    if name == "events.schedule":
        events = event_state()
        identifier = str(body["activity_id"])
        if os.environ.get("FAKE_OPERATOR_FAIL_SCHEDULE") == identifier:
            fail("schedule exploded: ")
        group_id = events["next_group"]
        occurrence_id = events["next_occurrence"]
        events["next_group"] = group_id + 1
        events["next_occurrence"] = occurrence_id + 1
        starts_at = body.get("start", "2026-11-29T05:00:00Z")
        group_state = "RUNNING" if "start" in body else "SCHEDULED"
        occurrence = {{"id": occurrence_id, "logical_server_id": 1, "activity_id": body["activity_id"], "definition_revision": 1, "state": group_state, "starts_at": starts_at, "ends_at": None, "claim_until": None, "source": "OPERATOR", "revision": 1, "global_group_id": group_id}}
        group = {{"id": group_id, "activity_id": body["activity_id"], "definition_revision": 1, "state": group_state, "starts_at": starts_at, "ends_at": None, "revision": 1, "occurrences": [occurrence]}}
        events["groups"].append(group)
        save_events(events)
        group_reply = {{"group_id": group_id, "state": group_state, "revision": 1, "starts_at": starts_at, "ends_at": None, "ended_at": None, "occurrence_count": 1}}
        print(json.dumps({{"state": "APPLIED", "result": {{"occurrences": [occurrence], "group": group_reply}}, "replayed": False}}))
        raise SystemExit(0)
    if name in ("events.end_now", "events.cancel"):
        if os.environ.get("FAKE_OPERATOR_REFUSE_END") == "1":
            print("refused: OPERATOR_REVISION_STALE")
            raise SystemExit(1)
        events = event_state()
        target_state = "ENDED" if name == "events.end_now" else "CANCELLED"
        if "group_id" in body:
            for group in events["groups"]:
                if group["id"] == body["group_id"]:
                    group["state"] = target_state
                    for occurrence in group["occurrences"]:
                        occurrence["state"] = target_state
        if "occurrence_id" in body:
            for group in events["groups"]:
                for occurrence in group["occurrences"]:
                    if occurrence["id"] == body["occurrence_id"]:
                        occurrence["state"] = target_state
        save_events(events)
        print(json.dumps({{"state": "APPLIED", "result": {{}}, "replayed": False}}))
        raise SystemExit(0)
    raise SystemExit(9)
if command == "ota" and "build" in rest:
    print(json.dumps({{"state": "DONE", "result": {{"report": {{"version": "1.631.99", "lazy_recovered": 7}}}}}}))
    raise SystemExit(0)
if command == "ota" and "publish" in rest:
    if os.environ.get("FAKE_OPERATOR_FAIL_PUBLISH") == "1":
        print("publish exploded: " + stored_password())
        print("publish context line")
        print("publish stderr: " + stored_password(), file=sys.stderr)
        raise SystemExit(5)
    raise SystemExit(0)
raise SystemExit(9)
"""


def load_module():
    spec = importlib.util.spec_from_file_location("asset_test_publish_under_test", MODULE_PATH)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


@contextmanager
def no_lock():
    yield


class AssetTestPublishTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp(prefix="asset-publish-"))
        self.addCleanup(shutil.rmtree, self.root, ignore_errors=True)
        self.lane_root = self.root / "lane"
        self.lane_root.mkdir()
        self.accepted_root = self.root / "accepted" / "res"
        self.stage_root = self.root / "stage"
        self.password = "s3cret-test-value"
        self.password_file = self.root / "operator_password"
        self.password_file.write_text(self.password + "\n")
        self.activity_ids_file = self.root / "activity_ids.json"
        self.activity_ids_file.write_text(
            json.dumps({"activity_ids": [1008, 1026, 1050, 1051, 1052, 1060, 1071, 1090]})
        )
        self.fake_state = self.root / "fake-state"
        self.fake_state.mkdir()
        self.write_settings({"recovered_res_path": str(self.accepted_root)})
        self.operator = self.create_fake_operator()
        self.module = load_module()
        self.live_file = self.lane_root / "LIVE.json"
        self.patch_module_attributes()
        self.environment = mock.patch.dict(
            os.environ, {"FAKE_OPERATOR_STATE": str(self.fake_state)}, clear=False
        )
        self.environment.start()
        self.addCleanup(self.environment.stop)
        self.create_trees()
        self.last_output = ""

    def patch_module_attributes(self):
        attributes = {
            "LANE_ROOT": self.lane_root,
            "LIVE_FILE": self.live_file,
            "LOCK_FILE": self.lane_root / ".live.lock",
            "ACCEPTED_RES_PATH": self.accepted_root,
            "STAGE_ROOT": self.stage_root,
            "PASSWORD_FILE": self.password_file,
            "OPERATOR_BINARY": self.operator,
            "AGENT_ROOT": self.root / "agent",
            "ACTIVITY_IDS_FILE": self.activity_ids_file,
        }
        for name, value in attributes.items():
            patcher = mock.patch.object(self.module, name, value)
            patcher.start()
            self.addCleanup(patcher.stop)
        for name in ("integration_lock", "lane_lock"):
            patcher = mock.patch.object(self.module, name, no_lock)
            patcher.start()
            self.addCleanup(patcher.stop)
        patcher = mock.patch.object(self.module, "utc_now_text", lambda: "2026-11-28T15:30:00+00:00")
        patcher.start()
        self.addCleanup(patcher.stop)

    def create_fake_operator(self):
        operator = self.root / "bin" / "gxb-operator"
        operator.parent.mkdir()
        operator.write_text(FAKE_OPERATOR.format(interpreter=sys.executable))
        operator.chmod(0o755)
        return operator

    def write_settings(self, settings):
        (self.fake_state / "settings.json").write_text(json.dumps(settings))

    def read_settings(self):
        return json.loads((self.fake_state / "settings.json").read_text())

    def read_events(self):
        path = self.fake_state / "events.json"
        if not path.exists():
            return {"definitions": {}, "groups": [], "next_group": 1, "next_occurrence": 1}
        return json.loads(path.read_text())

    def write_events(self, document):
        (self.fake_state / "events.json").write_text(json.dumps(document))

    def seed_group(self, activity_id, state, group_id, occurrence_ids):
        events = self.read_events()
        occurrences = [
            {
                "id": occurrence_id,
                "logical_server_id": 1,
                "activity_id": activity_id,
                "definition_revision": 1,
                "state": state,
                "starts_at": "2026-11-29T05:00:00Z",
                "ends_at": None,
                "claim_until": None,
                "source": "OPERATOR",
                "revision": 1,
                "global_group_id": group_id,
            }
            for occurrence_id in occurrence_ids
        ]
        events["groups"].append(
            {
                "id": group_id,
                "activity_id": activity_id,
                "definition_revision": 1,
                "state": state,
                "starts_at": "2026-11-29T05:00:00Z",
                "ends_at": None,
                "revision": 1,
                "occurrences": occurrences,
            }
        )
        events["next_group"] = max(events.get("next_group", 1), group_id + 1)
        events["next_occurrence"] = max(
            events.get("next_occurrence", 1), max(occurrence_ids, default=0) + 1
        )
        self.write_events(events)

    def seed_live(self, events=None):
        self.live_file.write_text(
            json.dumps(
                {
                    "accepted_res_path": str(self.accepted_root),
                    "live_task": "x03-merged-test",
                    "live_res_path": str(self.staged_root()),
                    "release": "1.631.98",
                    "events": events or [],
                }
            )
        )

    def write_extra_catalogue(self, path, rows):
        lines = ["path,md5,size"]
        for catalog_path, content in rows:
            lines.append(f"{catalog_path},{hashlib.md5(content).hexdigest()},{len(content)}")
        path.write_text("\n".join(lines) + "\n")

    def stage_extra_rows(self):
        with (self.staged_root() / "_extra_catalogue.csv").open(newline="") as handle:
            return list(csv.reader(handle))

    def create_trees(self):
        accepted_web = self.accepted_root / "web"
        (accepted_web / "images").mkdir(parents=True)
        (accepted_web / "sound").mkdir(parents=True)
        accepted_kept = b"accepted-kept"
        accepted_both = b"accepted-both"
        accepted_sound = b"accepted-sound"
        (accepted_web / "images" / "kept.png").write_bytes(accepted_kept)
        (accepted_web / "images" / "both.png").write_bytes(accepted_both)
        (accepted_web / "sound" / "kept.mp3").write_bytes(accepted_sound)
        self.write_extra_catalogue(
            self.accepted_root / "_extra_catalogue.csv",
            [
                ("res/web/images/kept.png", accepted_kept),
                ("res/web/images/both.png", accepted_both),
                ("res/web/sound/kept.mp3", accepted_sound),
            ],
        )
        task = self.task_res_root()
        (task / "web" / "images").mkdir(parents=True)
        task_both = b"task-both"
        task_new = b"task-new"
        (task / "web" / "images" / "both.png").write_bytes(task_both)
        (task / "web" / "images" / "new.png").write_bytes(task_new)
        self.write_extra_catalogue(
            task / "_extra_catalogue.csv",
            [
                ("res/web/images/both.png", task_both),
                ("res/web/images/new.png", task_new),
            ],
        )

    def task_res_root(self):
        return self.lane_root / "x03-merged-test" / "res"

    def staged_root(self):
        return self.stage_root / "x03-merged-test" / "res"

    def run_main(self, arguments):
        output = io.StringIO()
        with contextlib.redirect_stdout(output), contextlib.redirect_stderr(output):
            code = self.module.main(arguments)
        self.last_output = output.getvalue()
        return code

    def operator_calls(self):
        path = self.fake_state / "calls.jsonl"
        if not path.exists():
            return []
        return [json.loads(line) for line in path.read_text().splitlines() if line]

    def called_commands(self):
        return [" ".join(call[2:4]) for call in self.operator_calls() if len(call) > 3]

    def command_payloads(self, name):
        payloads = []
        for call in self.operator_calls():
            if len(call) > 3 and call[2] == "cmd" and call[3] == name:
                payloads.append(json.loads(call[-1]))
        return payloads

    def test_publish_stages_accepted_and_task_files(self):
        code = self.run_main(["x03-merged-test"])

        self.assertEqual(code, 0)
        stage = self.staged_root()
        self.assertEqual((stage / "web" / "images" / "kept.png").read_bytes(), b"accepted-kept")
        self.assertEqual((stage / "web" / "sound" / "kept.mp3").read_bytes(), b"accepted-sound")
        self.assertEqual((stage / "web" / "images" / "new.png").read_bytes(), b"task-new")
        self.assertEqual(
            self.stage_extra_rows(),
            [
                ["path", "md5", "size"],
                ["res/web/images/kept.png", hashlib.md5(b"accepted-kept").hexdigest(), "13"],
                ["res/web/images/both.png", hashlib.md5(b"task-both").hexdigest(), "9"],
                ["res/web/sound/kept.mp3", hashlib.md5(b"accepted-sound").hexdigest(), "14"],
                ["res/web/images/new.png", hashlib.md5(b"task-new").hexdigest(), "8"],
            ],
        )
        self.assertIn("extra rows: accepted 3, task 2, replaced 1, dropped 0, merged 4", self.last_output)
        self.assertTrue((self.accepted_root / "_extra_catalogue.csv").read_text().startswith("path,md5,size\nres/web/images/kept.png,"))
        self.assertEqual(
            os.stat(stage / "web" / "images" / "kept.png").st_ino,
            os.stat(self.accepted_root / "web" / "images" / "kept.png").st_ino,
        )

    def test_task_file_overrides_accepted_file_and_is_listed(self):
        code = self.run_main(["x03-merged-test"])

        self.assertEqual(code, 0)
        stage = self.staged_root()
        self.assertEqual((stage / "web" / "images" / "both.png").read_bytes(), b"task-both")
        self.assertIn("override: web/images/both.png", self.last_output)
        self.assertIn("staged files: 5", self.last_output)
        self.assertIn(f"staged tree: {stage}", self.last_output)
        self.assertEqual(self.read_settings()["recovered_res_path"], str(stage))
        live = json.loads(self.live_file.read_text())
        self.assertEqual(live["live_task"], "x03-merged-test")
        self.assertEqual(live["live_res_path"], str(stage))
        self.assertEqual(live["accepted_res_path"], str(self.accepted_root))

    def test_removal_list_drops_accepted_files_from_the_stage_only(self):
        (self.task_res_root().parent / "REMOVE.txt").write_text("# shadows\nsound/kept.mp3\n")

        code = self.run_main(["x03-merged-test"])

        self.assertEqual(code, 0)
        self.assertFalse((self.staged_root() / "web" / "sound" / "kept.mp3").exists())
        self.assertEqual((self.accepted_root / "web" / "sound" / "kept.mp3").read_bytes(), b"accepted-sound")
        self.assertIn("remove: web/sound/kept.mp3", self.last_output)
        self.assertIn("staged files: 4", self.last_output)

    def test_extra_catalogue_drops_a_row_whose_file_is_removed(self):
        (self.task_res_root().parent / "REMOVE.txt").write_text("sound/kept.mp3\n")

        code = self.run_main(["x03-merged-test"])

        self.assertEqual(code, 0)
        paths = [row[0] for row in self.stage_extra_rows()[1:]]
        self.assertNotIn("res/web/sound/kept.mp3", paths)
        self.assertIn("extra rows: accepted 3, task 2, replaced 1, dropped 1, merged 3", self.last_output)

    def test_extra_catalogue_refuses_a_mismatched_staged_file(self):
        self.write_extra_catalogue(
            self.task_res_root() / "_extra_catalogue.csv",
            [("res/web/images/new.png", b"not the staged bytes")],
        )

        with self.assertRaisesRegex(self.module.Refused, "does not match extra catalogue row"):
            self.module.stage_merged_tree("x03-merged-test", self.accepted_root, self.task_res_root())

    def test_removal_list_refuses_unknown_escaping_or_task_supplied_paths(self):
        for line in ("images/missing.png", "../web/images/kept.png", "images/new.png"):
            (self.task_res_root().parent / "REMOVE.txt").write_text(line + "\n")
            with self.assertRaises(self.module.Refused):
                self.module.stage_merged_tree("x03-merged-test", self.accepted_root, self.task_res_root())

    def test_status_reports_live_tree_and_file_count(self):
        self.assertEqual(self.run_main(["x03-merged-test"]), 0)
        code = self.run_main(["--status"])

        self.assertEqual(code, 0)
        report = json.loads(self.last_output)
        self.assertEqual(report["live_tree"], str(self.staged_root()))
        self.assertEqual(report["live_tree_kind"], "staged")
        self.assertEqual(report["file_count"], 5)
        self.assertEqual(report["events"], [])

    def test_restore_points_back_and_removes_stage(self):
        self.assertEqual(self.run_main(["x03-merged-test"]), 0)
        self.assertTrue(self.staged_root().is_dir())

        code = self.run_main(["--restore"])

        self.assertEqual(code, 0)
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.accepted_root))
        self.assertFalse((self.stage_root / "x03-merged-test").exists())
        live = json.loads(self.live_file.read_text())
        self.assertIsNone(live["live_task"])
        self.assertEqual(live["live_res_path"], str(self.accepted_root))
        self.assertIn("task: restore", self.last_output)
        self.assertNotIn(self.password, self.last_output)

    def test_password_never_appears_in_output_on_failure(self):
        with mock.patch.dict(os.environ, {"FAKE_OPERATOR_FAIL_PUBLISH": "1"}):
            code = self.run_main(["x03-merged-test"])

        self.assertEqual(code, 1)
        self.assertIn("refused: ota failed with exit code 5", self.last_output)
        self.assertIn("publish context line", self.last_output)
        self.assertNotIn("publish exploded:", self.last_output)
        self.assertNotIn(self.password, self.last_output)

    def test_successful_output_never_contains_password(self):
        code = self.run_main(["x03-merged-test"])

        self.assertEqual(code, 0)
        self.assertNotIn(self.password, self.last_output)

    def test_copy_fallback_when_hardlink_is_refused(self):
        accepted = self.module.resolve_accepted_tree(str(self.accepted_root))
        cross_device = OSError(errno.EXDEV, "cross-device link")

        with mock.patch.object(self.module.os, "link", side_effect=cross_device):
            staged = self.module.stage_merged_tree("x03-merged-test", accepted, self.task_res_root())

        self.assertEqual(staged.copied_files, 5)
        self.assertEqual(staged.total_files, 5)
        self.assertEqual((staged.path / "web" / "images" / "both.png").read_bytes(), b"task-both")
        self.assertEqual((staged.path / "web" / "images" / "kept.png").read_bytes(), b"accepted-kept")

    def test_publish_with_event_deploys_and_schedules_globally(self):
        code = self.run_main(
            ["x03-merged-test", "--event", "1050", "--event", "1051", "--days", "3"]
        )

        self.assertEqual(code, 0, self.last_output)
        self.assertEqual(
            self.command_payloads("events.definition.deploy"),
            [
                {
                    "activity_id": 1050,
                    "revision": 1,
                    "archetype": "DISPLAY",
                    "client_requirements": {},
                    "default_days": 3,
                },
                {
                    "activity_id": 1051,
                    "revision": 1,
                    "archetype": "DISPLAY",
                    "client_requirements": {},
                    "default_days": 3,
                },
            ],
        )
        self.assertEqual(
            self.command_payloads("events.schedule"),
            [
                {
                    "activity_id": 1050,
                    "scope": "global",
                    "start": "2026-11-28T15:30:00+00:00",
                    "duration": "3d",
                },
                {
                    "activity_id": 1051,
                    "scope": "global",
                    "start": "2026-11-28T15:30:00+00:00",
                    "duration": "3d",
                },
            ],
        )
        live = json.loads(self.live_file.read_text())
        self.assertEqual(
            live["events"],
            [
                {
                    "activity_id": 1050,
                    "definition_revision": 1,
                    "group_id": 1,
                    "occurrence_ids": [1],
                },
                {
                    "activity_id": 1051,
                    "definition_revision": 1,
                    "group_id": 2,
                    "occurrence_ids": [2],
                },
            ],
        )
        self.assertNotIn(self.password, self.last_output)
        commands = self.called_commands()
        self.assertLess(commands.index("ota publish"), commands.index("cmd events.definition.deploy"))

    def test_second_publish_does_not_reschedule_a_recorded_event(self):
        self.assertEqual(self.run_main(["x03-merged-test", "--event", "1050"]), 0)
        code = self.run_main(["x03-merged-test", "--event", "1050"])

        self.assertEqual(code, 0, self.last_output)
        self.assertEqual(len(self.command_payloads("events.definition.deploy")), 1)
        self.assertEqual(len(self.command_payloads("events.schedule")), 1)
        self.assertIn("already runs from this wrapper", self.last_output)
        live = json.loads(self.live_file.read_text())
        self.assertEqual(len(live["events"]), 1)
        self.assertEqual(live["events"][0]["group_id"], 1)

    def test_run_twice_uses_the_next_free_definition_revision(self):
        self.assertEqual(self.run_main(["x03-merged-test", "--event", "1050"]), 0)
        self.assertEqual(self.run_main(["--restore"]), 0)
        code = self.run_main(["x03-merged-test", "--event", "1050"])

        self.assertEqual(code, 0, self.last_output)
        revisions = [payload["revision"] for payload in self.command_payloads("events.definition.deploy")]
        self.assertEqual(revisions, [1, 2])

    def test_unknown_activity_is_refused_before_any_operator_call(self):
        code = self.run_main(["x03-merged-test", "--event", "9999"])

        self.assertEqual(code, 1)
        self.assertIn("not a client activity id", self.last_output)
        self.assertEqual(self.operator_calls(), [])

    def test_reserved_activity_ids_are_refused(self):
        for activity_id in (1008, 1026, 1071):
            code = self.run_main(["x03-merged-test", "--event", str(activity_id)])

            self.assertEqual(code, 1)
            self.assertIn("built event owner", self.last_output)
        self.assertEqual(self.operator_calls(), [])

    def test_duplicate_activity_is_refused(self):
        code = self.run_main(["x03-merged-test", "--event", "1050", "--event", "1050"])

        self.assertEqual(code, 1)
        self.assertIn("given more than once", self.last_output)
        self.assertEqual(self.operator_calls(), [])

    def test_foreign_live_event_is_refused_before_publish(self):
        self.seed_group(1052, "RUNNING", group_id=9, occurrence_ids=[90])

        code = self.run_main(["x03-merged-test", "--event", "1052"])

        self.assertEqual(code, 1)
        self.assertIn("did not start", self.last_output)
        commands = self.called_commands()
        self.assertNotIn("cmd events.definition.deploy", commands)
        self.assertNotIn("cmd events.schedule", commands)
        self.assertNotIn("cmd ota.settings.set", commands)
        self.assertNotIn("ota publish", commands)

    def test_days_must_be_one_three_or_seven(self):
        with self.assertRaises(SystemExit):
            self.run_main(["x03-merged-test", "--event", "1050", "--days", "2"])
        with self.assertRaises(SystemExit):
            self.run_main(["x03-merged-test", "--days", "3"])

    def test_status_lists_recorded_events(self):
        self.assertEqual(self.run_main(["x03-merged-test", "--event", "1050"]), 0)
        code = self.run_main(["--status"])

        self.assertEqual(code, 0)
        report = json.loads(self.last_output)
        self.assertEqual(len(report["events"]), 1)
        self.assertEqual(report["events"][0]["activity_id"], 1050)

    def test_event_failure_never_prints_password(self):
        with mock.patch.dict(os.environ, {"FAKE_OPERATOR_FAIL_DEPLOY": "1050"}):
            code = self.run_main(["x03-merged-test", "--event", "1050"])

        self.assertEqual(code, 1)
        self.assertNotIn(self.password, self.last_output)
        self.assertNotIn("deploy exploded:", self.last_output)
        live = json.loads(self.live_file.read_text())
        self.assertEqual(live.get("events", []), [])
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.staged_root()))

    def test_partial_failure_records_the_deploy_and_restore_cleans_it(self):
        with mock.patch.dict(os.environ, {"FAKE_OPERATOR_FAIL_SCHEDULE": "1051"}):
            code = self.run_main(["x03-merged-test", "--event", "1050", "--event", "1051"])

        self.assertEqual(code, 1)
        self.assertIn("refused: cmd failed with exit code 5", self.last_output)
        self.assertIn("activity 1051 definition revision 1 deployed", self.last_output)
        self.assertIn("was deployed but not scheduled", self.last_output)
        self.assertNotIn(self.password, self.last_output)
        live = json.loads(self.live_file.read_text())
        self.assertEqual(
            live["events"],
            [
                {
                    "activity_id": 1050,
                    "definition_revision": 1,
                    "group_id": 1,
                    "occurrence_ids": [1],
                },
                {
                    "activity_id": 1051,
                    "definition_revision": 1,
                    "group_id": None,
                    "occurrence_ids": [],
                },
            ],
        )
        code = self.run_main(["--restore"])

        self.assertEqual(code, 0, self.last_output)
        self.assertEqual(self.command_payloads("events.end_now"), [{"group_id": 1}])
        live = json.loads(self.live_file.read_text())
        self.assertEqual(live["events"], [])
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.accepted_root))

    def test_restore_ends_only_the_recorded_running_group(self):
        self.seed_group(1050, "RUNNING", group_id=7, occurrence_ids=[70])
        self.seed_group(1060, "RUNNING", group_id=8, occurrence_ids=[80])
        self.seed_live(
            [{"activity_id": 1050, "definition_revision": 1, "group_id": 7, "occurrence_ids": [70]}]
        )

        code = self.run_main(["--restore"])

        self.assertEqual(code, 0, self.last_output)
        self.assertEqual(self.command_payloads("events.end_now"), [{"group_id": 7}])
        end_calls = [call for call in self.operator_calls() if call[2:4] == ["cmd", "events.end_now"]]
        self.assertEqual(end_calls[0][end_calls[0].index("--revision") + 1], "1")
        self.assertEqual(self.command_payloads("events.cancel"), [])
        events = self.read_events()
        self.assertEqual(events["groups"][0]["state"], "ENDED")
        self.assertEqual(events["groups"][1]["state"], "RUNNING")
        live = json.loads(self.live_file.read_text())
        self.assertEqual(live["events"], [])
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.accepted_root))

    def test_restore_refuses_a_scheduled_recorded_group(self):
        self.seed_group(1060, "RUNNING", group_id=8, occurrence_ids=[80])
        self.seed_group(1050, "SCHEDULED", group_id=7, occurrence_ids=[70, 71])
        records = [
            {"activity_id": 1060, "definition_revision": 1, "group_id": 8, "occurrence_ids": [80]},
            {"activity_id": 1050, "definition_revision": 1, "group_id": 7, "occurrence_ids": [70, 71]},
        ]
        self.seed_live(records)

        code = self.run_main(["--restore"])

        self.assertEqual(code, 1)
        self.assertIn("activity 1050 global group is SCHEDULED", self.last_output)
        self.assertIn("no command that closes a scheduled group", self.last_output)
        self.assertEqual(self.command_payloads("events.end_now"), [])
        self.assertEqual(self.command_payloads("events.cancel"), [])
        commands = self.called_commands()
        self.assertNotIn("cmd ota.settings.set", commands)
        self.assertNotIn("ota build", commands)
        self.assertNotIn("ota publish", commands)
        events = self.read_events()
        self.assertEqual(
            [occurrence["state"] for occurrence in events["groups"][1]["occurrences"]],
            ["SCHEDULED", "SCHEDULED"],
        )
        self.assertEqual(json.loads(self.live_file.read_text())["events"], records)
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.accepted_root))

    def test_restore_keeps_the_record_when_the_group_cannot_be_found(self):
        self.seed_live(
            [{"activity_id": 1050, "definition_revision": 1, "group_id": 7, "occurrence_ids": [70]}]
        )

        code = self.run_main(["--restore"])

        self.assertEqual(code, 1)
        self.assertIn("cannot find the recorded event", self.last_output)
        self.assertEqual(self.command_payloads("events.end_now"), [])
        self.assertEqual(self.command_payloads("events.cancel"), [])
        live = json.loads(self.live_file.read_text())
        self.assertEqual(len(live["events"]), 1)
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.accepted_root))

    def test_restore_fails_closed_when_the_end_is_refused(self):
        self.seed_group(1050, "RUNNING", group_id=7, occurrence_ids=[70])
        self.seed_live(
            [{"activity_id": 1050, "definition_revision": 1, "group_id": 7, "occurrence_ids": [70]}]
        )

        with mock.patch.dict(os.environ, {"FAKE_OPERATOR_REFUSE_END": "1"}):
            code = self.run_main(["--restore"])

        self.assertEqual(code, 1)
        self.assertIn("ending activity 1050 with events.end_now", self.last_output)
        self.assertIn("refused: cmd failed with exit code 1", self.last_output)
        commands = self.called_commands()
        self.assertNotIn("cmd ota.settings.set", commands)
        self.assertNotIn("ota build", commands)
        self.assertNotIn("ota publish", commands)
        live = json.loads(self.live_file.read_text())
        self.assertEqual(len(live["events"]), 1)
        self.assertEqual(self.read_settings()["recovered_res_path"], str(self.accepted_root))


if __name__ == "__main__":
    unittest.main()
