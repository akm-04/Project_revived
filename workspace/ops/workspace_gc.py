"""Plan, apply and archive workspace garbage under the registry rules.

  workspace_gc.py plan [--out PATH]          dry run: write tmp/gc-plan-<utc>.json and print the totals
  workspace_gc.py apply PLAN                 delete the rows whose rule still holds and whose tree is unchanged
  workspace_gc.py archive [--out PATH]       dry run: write tmp/archive-plan-<utc>.json (moves, never deletes)
  workspace_gc.py archive apply PLAN         move the planned seal logs and authority workspaces

Deletion rules (spec section 6, R3-21/35): closed tasks' scratch dirs under tmp/<lane>/<task>/; top-level tmp/
directories that no protection, worktree, citation or preserved dependency pins; the Go build cache above its budget;
work/leaves/* and work/backend_* worktrees whose branch is merged into the integration branch and is older than the
worktree expiry. It never deletes the canonical repo, the integration tree, a protected root, checkpoints/, outputs/,
work/authority_p* or the logs of the three newest seals (a seal has outputs/*.complete.json, R3-22).

Archive moves the older seal logs to old/logs/passmap-seal/ and the unnamed, unpinned, non-newest-two authority
workspaces to old/authority-workspaces/, leaving a symlink at the old path. It refuses to move any authority
workspace unless every series' newest checkpoint record reports a passing restore.

Administrative only: nothing here selects authority; the sealed PassMap does.
"""
import argparse
import json
import os
import posixpath
import re
import shutil
import subprocess
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import workspace_registry
import worktree_index

RULE_SCRATCH = 'scratch-task'
RULE_TMP = 'tmp-top-level'
RULE_GO = 'go-cache'
RULE_LEAF = 'merged-leaf'
RULE_SEAL_LOG = 'seal-log'
RULE_AUTHORITY = 'authority-base'
CLOSED_STATUSES = ('DONE', 'DROPPED')
SEAL_LOG_DIRECTORY = 'logs/passmap-seal'
AUTHORITY_ARCHIVE = 'old/authority-workspaces'
SEAL_LOG_ARCHIVE = 'old/logs/passmap-seal'
AUTHORITY_NAME = re.compile(r'authority_p(\d+)')
SEAL_LOG_NAME = re.compile(r'(\d+)')
COMPLETION_NAME = re.compile(r'gxb-backend-pass-(\d+)\.0-passmap\.complete\.json')
TEXT_SUFFIXES = ('.md', '.json', '.txt', '.sh', '.py', '.yaml', '.yml', '.prompt', '.jsonl', '.csv', '.toml')
CITATION_SIZE_LIMIT = 2_000_000
PRUNED_TREE_NAMES = ('leaves',)
PRUNED_TREE_PREFIXES = ('backend', 'authority_p')
PROC_ROOT = Path('/proc')
LOCK_TIMEOUT = 600
PLAN_FORMAT = 'GXB_WORKSPACE_GC_PLAN_V1'
ARCHIVE_FORMAT = 'GXB_WORKSPACE_ARCHIVE_PLAN_V1'
MTIME_TOLERANCE = 0.001


class GarbageCollectionError(Exception):
    """A refusal the caller must see: one sentence, non-zero exit."""


def root_of(value=None):
    return Path(value).resolve() if value else workspace_registry.default_root()


def normalize(text):
    text = str(text).strip().replace('\\', '/')
    if text.startswith('./'):
        text = text[2:]
    normalized = posixpath.normpath(text)
    return normalized


def relative_path(root, path):
    try:
        return Path(path).relative_to(root).as_posix()
    except ValueError:
        return str(path)


def registry_at(root):
    if not (root / 'work/WORKSPACE.json').is_file():
        return None
    return workspace_registry.load(root)


def require_registry(root):
    registry = registry_at(root)
    if registry is None:
        raise GarbageCollectionError(f'workspace_gc refused: {root} has no work/WORKSPACE.json registry')
    return registry


def budgets(registry):
    return registry.workspace.get('budgets') or {}


def layout_document(registry):
    return registry.workspace.get('layout') or {}


def protected_roots(registry):
    return {normalize(value) for value in registry.workspace.get('protected_roots') or []}


def layout_pins(registry):
    """Preserved work dependencies and compatibility links: paths and names a move or delete never touches."""
    document = layout_document(registry)
    pinned = set()
    for key in document.get('preserved_work_dependencies') or {}:
        pinned.add(normalize(key))
        pinned.add(normalize(posixpath.join('work', key)))
    for link in document.get('compatibility_links') or []:
        for field in ('path', 'target'):
            value = normalize(link.get(field, '') or '')
            if not value:
                continue
            pinned.add(value)
            pinned.add(posixpath.basename(value))
    return pinned


def seal_generations(root):
    found = set()
    outputs = root / 'outputs'
    if outputs.is_dir():
        for path in outputs.glob('*.complete.json'):
            match = COMPLETION_NAME.fullmatch(path.name)
            if match:
                found.add(int(match.group(1)))
    return sorted(found)


def newest_seal_generations(root, count=3):
    return set(seal_generations(root)[-count:])


def seal_log_generation_limit(root):
    """Logs older than the three newest seals are archivable; the third-newest generation is the limit."""
    generations = seal_generations(root)
    if len(generations) < 3:
        return None
    return generations[-3]


def forbidden_prefixes(root, registry):
    backend = registry.workspace['backend']
    prefixes = [normalize(backend['canonical_repo']), normalize(backend['integration_tree'])]
    prefixes.extend(sorted(protected_roots(registry)))
    prefixes.extend(['checkpoints', 'outputs'])
    work = root / 'work'
    if work.is_dir():
        for entry in work.iterdir():
            if AUTHORITY_NAME.fullmatch(entry.name):
                prefixes.append(normalize(relative_path(root, entry)))
    for generation in newest_seal_generations(root):
        prefixes.append(f'{SEAL_LOG_DIRECTORY}/{generation}')
    return [prefix for prefix in prefixes if prefix]


def is_forbidden(relative, prefixes):
    return any(relative == prefix or relative.startswith(prefix + '/') for prefix in prefixes)


def stat_of(path):
    return os.lstat(path)


def _find_newest_mtime(path):
    try:
        completed = subprocess.run(['find', str(path), '-xdev', '-printf', '%T@\n'],
                                   capture_output=True, text=True, timeout=600)
    except (OSError, subprocess.TimeoutExpired):
        return None
    if completed.returncode != 0:
        return None
    newest = None
    for line in completed.stdout.splitlines():
        try:
            value = float(line)
        except ValueError:
            continue
        if newest is None or value > newest:
            newest = value
    return newest


def _walk_newest_mtime(path):
    newest = Path(path).lstat().st_mtime
    for base, _, names in os.walk(path):
        for name in names:
            try:
                value = (Path(base) / name).lstat().st_mtime
            except OSError:
                continue
            if value > newest:
                newest = value
    return newest


def newest_mtime(path):
    if Path(path).is_symlink() or Path(path).is_file():
        return Path(path).lstat().st_mtime
    found = _find_newest_mtime(path)
    return found if found is not None else _walk_newest_mtime(path)


def _du_bytes(path):
    try:
        completed = subprocess.run(['du', '--apparent-size', '-sb', '--', str(path)],
                                   capture_output=True, text=True, timeout=600)
    except (OSError, subprocess.TimeoutExpired):
        return None
    if completed.returncode != 0:
        return None
    field = completed.stdout.split('\t', 1)[0].strip()
    try:
        return int(field)
    except ValueError:
        return None


def _walk_bytes(path):
    total = 0
    for base, _, names in os.walk(path):
        for name in names:
            try:
                total += (Path(base) / name).lstat().st_size
            except OSError:
                continue
    return total


def tree_bytes(path):
    if Path(path).is_symlink() or Path(path).is_file():
        return Path(path).lstat().st_size
    found = _du_bytes(path)
    return found if found is not None else _walk_bytes(path)


def tree_facts(path):
    stat_result = stat_of(path)
    return {'bytes': tree_bytes(path), 'dev': stat_result.st_dev, 'ino': stat_result.st_ino,
            'mtime': newest_mtime(path)}


def row_from_facts(root, path, rule, facts, extra=None):
    row = {'path': relative_path(root, path), 'rule': rule, 'bytes': facts['bytes'],
           'dev': facts['dev'], 'ino': facts['ino'], 'mtime': facts['mtime']}
    row.update(extra or {})
    return row


def process_cwds(proc_root=None):
    """Real paths of every live process working directory (M8); a fake proc root is injectable for tests."""
    cwds = []
    root = Path(proc_root) if proc_root is not None else PROC_ROOT
    try:
        entries = list(root.iterdir())
    except OSError:
        return cwds
    for entry in entries:
        if not entry.name.isdigit():
            continue
        try:
            cwds.append(os.path.realpath(entry / 'cwd'))
        except OSError:
            continue
    return cwds


def cwd_inside(path, cwds):
    target = os.path.realpath(path)
    for cwd in cwds:
        if cwd == target or cwd.startswith(target + os.sep):
            return cwd
    return None


def facts_for_candidates(paths):
    with ThreadPoolExecutor(max_workers=8) as pool:
        return dict(zip(paths, pool.map(tree_facts, paths)))


def markdown_rows(path):
    if not path.is_file():
        return
    try:
        text = path.read_text(errors='replace')
    except OSError:
        return
    for line in text.splitlines():
        if not line.startswith('|'):
            continue
        cells = [cell.strip() for cell in line.strip().strip('|').split('|')]
        if not cells:
            continue
        if set(cells[0]) <= set('-: '):
            continue
        yield cells


def closed_tasks(root, registry):
    statuses = {}
    for lane in registry.lanes:
        for name in ('QUEUE.md', 'QUEUE_DONE.md'):
            for cells in markdown_rows(root / lane.folder / name):
                if len(cells) < 2:
                    continue
                status = cells[1].upper()
                if status in CLOSED_STATUSES:
                    statuses[(lane.name, cells[0])] = status
    return statuses


def _pruned_tree(name):
    return name in PRUNED_TREE_NAMES or any(name.startswith(prefix) for prefix in PRUNED_TREE_PREFIXES)


def citation_documents(root):
    """Every text document under work/ (except the big trees) that can cite a tmp path; closed-phase evidence counts
    (M3)."""
    work = root / 'work'
    if not work.is_dir():
        return []
    documents = []
    for directory, names, files in os.walk(work):
        at_top = Path(directory) == work
        names[:] = [name for name in names if name not in ('.git', '__pycache__', 'node_modules')
                    and not (at_top and _pruned_tree(name))]
        for name in files:
            if not name.endswith(TEXT_SUFFIXES):
                continue
            path = Path(directory) / name
            try:
                if path.is_symlink() or path.stat().st_size > CITATION_SIZE_LIMIT:
                    continue
                documents.append((relative_path(root, path), path.read_bytes()))
            except OSError:
                continue
    return documents


def cited_by(root, relative, documents):
    needles = (relative, str(root / relative), posixpath.basename(relative))
    for label, blob in documents:
        for needle in needles:
            if needle.encode('utf-8') in blob:
                return label
    return None


def worktree_entries(root, registry):
    canonical = root / registry.workspace['backend']['canonical_repo']
    if not canonical.exists():
        return []
    return worktree_index.list_worktrees(canonical)


def scratch_rows(root, registry, now):
    expiry_days = float(budgets(registry).get('scratch_expiry_days', 7))
    forbidden = forbidden_prefixes(root, registry)
    statuses = closed_tasks(root, registry)
    selected = []
    for (lane_name, task), status in sorted(statuses.items()):
        path = root / 'tmp' / lane_name / task
        if path.is_symlink() or not path.is_dir():
            continue
        relative = normalize(relative_path(root, path))
        if posixpath.dirname(relative) != posixpath.join('tmp', lane_name):
            continue
        if is_forbidden(relative, forbidden):
            continue
        if now - newest_mtime(path) <= expiry_days * 86400:
            continue
        selected.append((path, status))
    facts = facts_for_candidates([path for path, _ in selected])
    return [row_from_facts(root, path, RULE_SCRATCH, facts[path], {'task_status': status})
            for path, status in selected]


def tmp_rows(root, registry, now):
    temporary = root / 'tmp'
    if not temporary.is_dir():
        return []
    lane_names = {lane.name for lane in registry.lanes}
    protected = protected_roots(registry)
    pins = layout_pins(registry)
    forbidden = forbidden_prefixes(root, registry)
    worktree_paths = [normalize(relative_path(root, entry['path'])) for entry in worktree_entries(root, registry)]
    documents = citation_documents(root)
    selected = []
    for entry in sorted(temporary.iterdir()):
        if entry.is_symlink() or not entry.is_dir():
            continue
        if entry.name in lane_names:
            continue
        relative = normalize(relative_path(root, entry))
        if any(relative == pin or relative.startswith(pin + '/') for pin in protected):
            continue
        if any(relative == pin or relative.startswith(pin + '/') for pin in pins):
            continue
        if is_forbidden(relative, forbidden):
            continue
        if any(worktree == relative or worktree.startswith(relative + '/') for worktree in worktree_paths):
            continue
        if cited_by(root, relative, documents):
            continue
        selected.append(entry)
    facts = facts_for_candidates(selected)
    expiry_seconds = float(budgets(registry).get('scratch_expiry_days', 7)) * 86400
    expired = [path for path in selected if now - facts[path]['mtime'] > expiry_seconds]
    return [row_from_facts(root, path, RULE_TMP, facts[path]) for path in expired]


def go_cache_path(root, registry):
    historical = (layout_document(registry).get('historical_paths') or {}).get('go_build_cache')
    candidates = []
    parsed = parse_goenv_cache(root)
    if parsed is not None:
        candidates.append(parsed)
    if historical:
        candidates.append(root / historical)
    candidates.append(root / 'tmp/cache/tools_r4/go-build')
    for candidate in candidates:
        if candidate.is_dir():
            return candidate
    return None


def parse_goenv_cache(root):
    path = root / 'ops/testing/goenv.sh'
    try:
        text = path.read_text()
    except OSError:
        return None
    match = re.search(r'GOCACHE=\$W/([^\s]+)', text)
    return root / match.group(1) if match else None


def go_rows(root, registry):
    budget_gigabytes = budgets(registry).get('go_cache_gb')
    cache = go_cache_path(root, registry)
    if budget_gigabytes is None or cache is None:
        return []
    budget_bytes = int(budget_gigabytes) * 1000 ** 3
    if tree_bytes(cache) <= budget_bytes:
        return []
    facts = tree_facts(cache)
    return [row_from_facts(root, cache, RULE_GO, facts, {'budget': budget_bytes})]


def git_output(canonical, *arguments):
    try:
        completed = subprocess.run(['git', '-C', str(canonical), *arguments], capture_output=True, text=True)
    except OSError:
        return None
    return completed.stdout if completed.returncode == 0 else None


def commit_epoch(canonical, head):
    output = git_output(canonical, 'log', '-1', '--format=%ct', head)
    if output is None:
        return None
    try:
        return int(output.strip())
    except ValueError:
        return None


def merged_into(canonical, head, branch):
    output = git_output(canonical, 'rev-list', branch)
    if output is None:
        return False
    return head in set(output.split())


def leaf_path(relative):
    parts = relative.split('/')
    if len(parts) >= 3 and parts[0] == 'work' and parts[1] == 'leaves':
        return True
    return len(parts) == 2 and parts[0] == 'work' and parts[1].startswith('backend_')


def leaf_rows(root, registry, now):
    expiry_days = float(budgets(registry).get('worktree_expiry_days', 14))
    backend = registry.workspace['backend']
    canonical = root / backend['canonical_repo']
    forbidden = forbidden_prefixes(root, registry)
    pins = layout_pins(registry)
    selected = []
    for entry in worktree_entries(root, registry):
        path = Path(entry['path'])
        if not path.is_dir():
            continue
        relative = normalize(relative_path(root, path))
        if not leaf_path(relative):
            continue
        if is_forbidden(relative, forbidden):
            continue
        if any(relative == pin or relative.startswith(pin + '/') for pin in pins):
            continue
        branch = entry.get('branch')
        head = entry.get('head')
        # A detached leaf is lossless to remove once its head is in the integration branch, like a branched one.
        if not head:
            continue
        epoch = commit_epoch(canonical, head)
        if epoch is None or now - epoch <= expiry_days * 86400:
            continue
        if worktree_index.dirty_files(path) != 0:
            continue
        if not merged_into(canonical, head, backend['integration_branch']):
            continue
        selected.append((path, branch, head))
    facts = facts_for_candidates([path for path, _, _ in selected])
    return [row_from_facts(root, path, RULE_LEAF, facts[path], {'branch': branch, 'head': head})
            for path, branch, head in selected]


def plan_document(root, registry, now):
    rows = scratch_rows(root, registry, now) + tmp_rows(root, registry, now) + go_rows(root, registry) \
        + leaf_rows(root, registry, now)
    rows.sort(key=lambda row: (-(row['bytes'] or 0), row['rule'], row['path']))
    return {'format': PLAN_FORMAT, 'generated_at': utc_stamp(), 'root': str(root), 'rows': rows,
            'total': {'rows': len(rows), 'bytes': sum(row['bytes'] or 0 for row in rows)}}


def utc_stamp():
    return datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')


def plan_file_stamp():
    return datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')


def write_document(path, document):
    workspace_registry.atomic_write_json(path, document)


def print_totals(label, document, path):
    rules = {}
    for row in document['rows']:
        rules[row['rule']] = rules.get(row['rule'], 0) + 1
    detail = ', '.join(f'{rule} {count}' for rule, count in sorted(rules.items())) or 'nothing'
    print(f'{label}: {document["total"]["rows"]} row(s), {document["total"]["bytes"]} bytes ({detail})')
    print(f'wrote {path}')


def command_plan(root, output):
    registry = require_registry(root)
    document = plan_document(root, registry, time.time())
    destination = Path(output) if output else root / 'tmp' / f'gc-plan-{plan_file_stamp()}.json'
    write_document(destination, document)
    print_totals('planned', document, destination)
    return 0


def row_facts_match(path, row):
    facts = tree_facts(path)
    if facts['dev'] != row['dev'] or facts['ino'] != row['ino']:
        return False, facts
    if abs(facts['mtime'] - float(row['mtime'])) > MTIME_TOLERANCE:
        return False, facts
    return True, facts


def recheck_scratch(root, registry, path, relative, now):
    expiry_days = float(budgets(registry).get('scratch_expiry_days', 7))
    parts = relative.split('/')
    if len(parts) != 3 or parts[0] != 'tmp':
        return 'not a tmp/<lane>/<task> path'
    if is_forbidden(relative, forbidden_prefixes(root, registry)):
        return 'path is forbidden or protected'
    match = closed_tasks(root, registry).get((parts[1], parts[2]))
    if match is None:
        return 'task is no longer DONE or DROPPED'
    if now - newest_mtime(path) <= expiry_days * 86400:
        return 'scratch is newer than the expiry'
    return None


def recheck_tmp(root, registry, path, relative, now):
    if now - newest_mtime(path) <= float(budgets(registry).get('scratch_expiry_days', 7)) * 86400:
        return 'touched within scratch_expiry_days'
    lane_names = {lane.name for lane in registry.lanes}
    if posixpath.dirname(relative) != 'tmp':
        return 'not a top-level tmp directory'
    if relative.split('/')[1] in lane_names:
        return 'lane scratch parent'
    if is_forbidden(relative, forbidden_prefixes(root, registry)):
        return 'forbidden path'
    if any(relative == pin or relative.startswith(pin + '/') for pin in protected_roots(registry)):
        return 'protected root'
    if any(relative == pin or relative.startswith(pin + '/') for pin in layout_pins(registry)):
        return 'pinned by the layout'
    worktree_paths = [normalize(relative_path(root, entry['path'])) for entry in worktree_entries(root, registry)]
    if any(worktree == relative or worktree.startswith(relative + '/') for worktree in worktree_paths):
        return 'registered worktree'
    citation = cited_by(root, relative, citation_documents(root))
    if citation:
        return f'referenced by {citation}'
    return None


def recheck_leaf(root, registry, path, relative, row):
    backend = registry.workspace['backend']
    canonical = root / backend['canonical_repo']
    expiry_days = float(budgets(registry).get('worktree_expiry_days', 14))
    if is_forbidden(relative, forbidden_prefixes(root, registry)):
        return 'forbidden path'
    entry = next((item for item in worktree_entries(root, registry)
                  if normalize(relative_path(root, Path(item['path']))) == relative), None)
    if entry is None:
        return 'not a registered worktree'
    if entry.get('branch') != row.get('branch') or entry.get('head') != row.get('head'):
        return 'branch head changed'
    epoch = commit_epoch(canonical, entry['head'])
    if epoch is None or time.time() - epoch <= expiry_days * 86400:
        return 'branch tip is newer than the expiry'
    if worktree_index.dirty_files(path) != 0:
        return 'worktree is dirty'
    if not merged_into(canonical, entry['head'], backend['integration_branch']):
        return 'branch is not merged into the integration branch'
    return None


def clean_go_cache(root, cache):
    goenv = root / 'ops/testing/goenv.sh'
    if goenv.is_file():
        command = ['bash', '-c', f'. "{goenv}" >/dev/null 2>&1; go clean -cache']
        environment = None
    else:
        command = [shutil.which('go') or 'go', 'clean', '-cache']
        environment = dict(os.environ, GOCACHE=str(cache))
    completed = subprocess.run(command, capture_output=True, text=True, env=environment)
    return completed.returncode == 0, (completed.stderr or completed.stdout).strip()


def apply_row(root, registry, row, now):
    relative = normalize(row['path'])
    path = root / relative
    if not os.path.lexists(path):
        return 'SKIPPED', 'path is gone'
    if row['rule'] == RULE_GO:
        cache = root / relative
        if not cache.is_dir():
            return 'SKIPPED', 'go cache directory is gone'
        if tree_bytes(cache) <= int(row['budget']):
            return 'SKIPPED', 'go cache is now within its budget'
        cleaned, detail = clean_go_cache(root, cache)
        if cleaned:
            return 'DELETED', 'go clean -cache'
        return 'FAILED', f'go clean failed: {detail}'
    if path.is_symlink() or not path.is_dir():
        return 'SKIPPED', 'not a directory'
    unchanged, facts = row_facts_match(path, row)
    if not unchanged:
        return 'SKIPPED', 'tree changed since the plan'
    if row['rule'] == RULE_SCRATCH:
        reason = recheck_scratch(root, registry, path, relative, now)
    elif row['rule'] == RULE_TMP:
        reason = recheck_tmp(root, registry, path, relative, now)
    elif row['rule'] == RULE_LEAF:
        reason = recheck_leaf(root, registry, path, relative, row)
    else:
        reason = f'unknown rule {row["rule"]!r}'
    if reason:
        return 'SKIPPED', reason
    cwd = cwd_inside(path, process_cwds())
    if cwd:
        return 'SKIPPED', f'a process working directory is inside ({cwd})'
    if row['rule'] == RULE_LEAF:
        canonical = root / registry.workspace['backend']['canonical_repo']
        completed = subprocess.run(['git', '-C', str(canonical), 'worktree', 'remove', str(path)],
                                   capture_output=True, text=True)
        if completed.returncode != 0:
            return 'FAILED', completed.stderr.strip()
        return 'DELETED', 'git worktree remove'
    shutil.rmtree(path)
    return 'DELETED', f'{facts["bytes"]} bytes'


def load_document(path, expected_format):
    document = workspace_registry.read_json(path)
    if document is None:
        raise GarbageCollectionError(f'workspace_gc refused: cannot read plan {path}')
    if document.get('format') != expected_format:
        raise GarbageCollectionError(f'workspace_gc refused: {path} is not a {expected_format} plan')
    return document


def command_apply(root, plan_path):
    with workspace_registry.lock('workspace', 'workspace-gc', LOCK_TIMEOUT, root):
        registry = require_registry(root)
        document = load_document(plan_path, PLAN_FORMAT)
        now = time.time()
        removed = skipped = failed = 0
        for row in document.get('rows') or []:
            status, detail = apply_row(root, registry, row, now)
            if status == 'DELETED':
                removed += 1
            elif status == 'SKIPPED':
                skipped += 1
            else:
                failed += 1
            print(f'{status} {row.get("path")}: {detail}')
        print(f'apply: {removed} removed, {skipped} skipped, {failed} failed')
        return 1 if failed else 0


def retained_base_generations(root, registry):
    """Generations named as a base by a retained checkpoint record or manifest."""
    found = set()

    def visit(key, value):
        if isinstance(value, dict):
            for item_key, item in value.items():
                visit(item_key, item)
            return
        if isinstance(value, list):
            for item in value:
                visit(key, item)
            return
        if isinstance(value, str):
            for match in AUTHORITY_NAME.finditer(value):
                found.add(int(match.group(1)))
            if key == 'base_pass':
                match = re.fullmatch(r'(\d+)\.0', value)
                if match:
                    found.add(int(match.group(1)))
            return
        if isinstance(value, int) and key == 'base_generation':
            found.add(value)

    paths = sorted((root / 'work').glob('LATEST_*_CHECKPOINT.json'))
    folders = {root / registry.workspace['roadmap']['phase_folder']}
    for lane in registry.lanes:
        folders.update(root / folder for folder in lane.folders())
    for folder in sorted(folders):
        if folder.is_dir():
            paths.extend(sorted(folder.glob('CHECKPOINT_BINDING*.json')))
    checkpoints = root / 'checkpoints'
    if checkpoints.is_dir():
        paths.extend(sorted(checkpoints.rglob('*.manifest.json')))
        # Retained checkpoints name their base in verification files and CHECKPOINT records; those bases never move (M2).
        paths.extend(sorted(checkpoints.rglob('*.verification.json')))
        paths.extend(sorted(checkpoints.rglob('*CHECKPOINT*.json')))
    for path in paths:
        visit(None, workspace_registry.read_json(path) or {})
    return found


def restore_problems(root, registry):
    problems = []
    for _, series in registry.all_series():
        record = workspace_registry.read_json(root / series.record)
        if record is None:
            problems.append(f'{series.node}: checkpoint record {series.record} is missing')
            continue
        status = (record.get('restore') or {}).get('status')
        if not isinstance(status, str) or not status.startswith('PASS'):
            problems.append(f'{series.node}: record {series.record} has restore status {status!r}')
    return problems


def seal_log_rows(root):
    limit = seal_log_generation_limit(root)
    if limit is None:
        return []
    directory = root / SEAL_LOG_DIRECTORY
    if not directory.is_dir():
        return []
    selected = []
    for entry in sorted(directory.iterdir()):
        if entry.is_symlink() or not entry.is_dir():
            continue
        match = SEAL_LOG_NAME.fullmatch(entry.name)
        if not match or int(match.group(1)) >= limit:
            continue
        selected.append(entry)
    facts = facts_for_candidates(selected)
    return [row_from_facts(root, path, RULE_SEAL_LOG, facts[path],
                           {'destination': f'{SEAL_LOG_ARCHIVE}/{path.name}'}) for path in selected]


def authority_rows(root, registry):
    work = root / 'work'
    if not work.is_dir():
        return []
    entries = sorted((int(match.group(1)), path) for path in work.iterdir()
                     if (match := AUTHORITY_NAME.fullmatch(path.name)))
    newest_two = {generation for generation, _ in entries[-2:]}
    pins = layout_pins(registry)
    named = retained_base_generations(root, registry)
    selected = []
    for generation, path in entries:
        if path.is_symlink() or not path.is_dir():
            continue
        if generation in newest_two or generation in named:
            continue
        if path.name in pins or normalize(relative_path(root, path)) in pins:
            continue
        selected.append(path)
    facts = facts_for_candidates(selected)
    return [row_from_facts(root, path, RULE_AUTHORITY, facts[path],
                           {'destination': f'{AUTHORITY_ARCHIVE}/{path.name}'}) for path in selected]


def archive_document(root, registry, now):
    rows = seal_log_rows(root) + authority_rows(root, registry)
    rows.sort(key=lambda row: (row['rule'], row['path']))
    problems = restore_problems(root, registry)
    return {'format': ARCHIVE_FORMAT, 'generated_at': utc_stamp(), 'root': str(root), 'rows': rows,
            'total': {'rows': len(rows), 'bytes': sum(row['bytes'] or 0 for row in rows)},
            'restore_evidence': {'ok': not problems, 'problems': problems}}


def command_archive_plan(root, output):
    registry = require_registry(root)
    document = archive_document(root, registry, time.time())
    destination = Path(output) if output else root / 'tmp' / f'archive-plan-{plan_file_stamp()}.json'
    write_document(destination, document)
    print_totals('archive planned', document, destination)
    evidence = document['restore_evidence']
    if not evidence['ok']:
        print('WARN archive apply will refuse: ' + '; '.join(evidence['problems']))
    return 0


def archive_recheck(root, registry, row):
    relative = normalize(row['path'])
    path = root / relative
    if not os.path.lexists(path):
        return 'path is gone'
    if path.is_symlink() or not path.is_dir():
        return 'not a directory'
    unchanged, _ = row_facts_match(path, row)
    if not unchanged:
        return 'tree changed since the plan'
    if row['rule'] == RULE_SEAL_LOG:
        limit = seal_log_generation_limit(root)
        if limit is None or int(SEAL_LOG_NAME.fullmatch(path.name).group(1)) >= limit:
            return 'no longer older than the three newest seals'
        return None
    if row['rule'] == RULE_AUTHORITY:
        entries = sorted((int(match.group(1)), entry) for entry in (root / 'work').iterdir()
                         if (match := AUTHORITY_NAME.fullmatch(entry.name)))
        if int(AUTHORITY_NAME.fullmatch(path.name).group(1)) in {generation for generation, _ in entries[-2:]}:
            return 'now one of the newest two authority workspaces'
        if path.name in layout_pins(registry) or normalize(relative) in layout_pins(registry):
            return 'pinned by the layout'
        if int(AUTHORITY_NAME.fullmatch(path.name).group(1)) in retained_base_generations(root, registry):
            return 'now named as a base by a retained record'
        return None
    return f'unknown rule {row["rule"]!r}'


def archive_destination(row):
    """The validated destination a row may move to: old/authority-workspaces/<name> or old/logs/passmap-seal/<name> (L11)."""
    archive_root = {RULE_AUTHORITY: AUTHORITY_ARCHIVE, RULE_SEAL_LOG: SEAL_LOG_ARCHIVE}.get(row['rule'])
    if archive_root is None:
        return None, f'unknown rule {row["rule"]!r}'
    name = posixpath.basename(normalize(row['path']))
    expected = f'{archive_root}/{name}'
    destination = normalize(row.get('destination', '') or '')
    if destination != expected:
        return None, f'destination {row.get("destination")!r} is not {expected}'
    return destination, None


def command_archive_apply(root, plan_path):
    with workspace_registry.lock('workspace', 'workspace-gc', LOCK_TIMEOUT, root):
        registry = require_registry(root)
        document = load_document(plan_path, ARCHIVE_FORMAT)
        rows = document.get('rows') or []
        invalid = []
        for row in rows:
            _, reason = archive_destination(row)
            if reason:
                invalid.append((row['path'], reason))
        if invalid:
            print('REFUSED: a plan row moves outside its archive destination')
            for path, reason in invalid:
                print(f'  {path}: {reason}')
            return 1
        authority = [row for row in rows if row['rule'] == RULE_AUTHORITY]
        if authority:
            problems = restore_problems(root, registry)
            if problems:
                print('REFUSED: every series must have a passing restore before an authority workspace moves')
                for problem in problems:
                    print(f'  {problem}')
                return 1
        moved = skipped = linked = failed = 0
        for row in rows:
            relative = normalize(row['path'])
            path = root / relative
            destination_text, _ = archive_destination(row)
            destination = root / destination_text
            if row['rule'] == RULE_AUTHORITY and not os.path.lexists(path) and destination.is_dir():
                workspace_registry.atomic_symlink(path, os.path.relpath(destination, path.parent))
                linked += 1
                print(f'LINKED {relative} -> {destination_text}')
                continue
            reason = archive_recheck(root, registry, row)
            if reason:
                skipped += 1
                print(f'SKIPPED {relative}: {reason}')
                continue
            if os.path.lexists(destination):
                skipped += 1
                print(f'SKIPPED {relative}: destination {destination_text} exists')
                continue
            try:
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.move(str(path), str(destination))
            except OSError as error:
                failed += 1
                print(f'FAILED {relative}: {error}')
                continue
            if row['rule'] == RULE_AUTHORITY:
                workspace_registry.atomic_symlink(path, os.path.relpath(destination, path.parent))
            moved += 1
            print(f'MOVED {relative} -> {destination_text}')
        print(f'archive apply: {moved} moved, {linked} linked, {skipped} skipped, {failed} failed')
        return 1 if failed else 0


SPACE_REPORT = 'tmp/disk/report.json'
SPACE_HISTORY = 'tmp/disk/history.jsonl'
SPACE_FORMAT = 'GXB_DISK_REPORT_V1'
PRUNE_REPORT = 'report'
PRUNE_GO = 'go-cache'
PRUNE_STALE = 'stale-files'
PRUNE_CLONES = 'test-clones'
GIGABYTE = 1000 ** 3
STALE_GRACE_SECONDS = 600
SCAN_TIMEOUT_SECONDS = 3600
DEFAULT_FULL_SCAN_HOURS = 3
DEFAULT_UNKNOWN_GB = 5
SUMMARY_UNKNOWN_SHOWN = 3


def space_settings(registry):
    return registry.workspace.get('space') or {}


def space_path(root, text):
    expanded = Path(os.path.expanduser(text))
    return expanded if expanded.is_absolute() else Path(os.path.normpath(root / text))


def depth_sizes(directory, depth):
    """{path: apparent bytes} for every directory under directory down to depth (one du walk, one filesystem)."""
    try:
        completed = subprocess.run(['du', '-xb', '--apparent-size', f'--max-depth={depth}', '--', str(directory)],
                                   capture_output=True, text=True, timeout=SCAN_TIMEOUT_SECONDS)
    except (OSError, subprocess.TimeoutExpired):
        return {}
    sizes = {}
    for line in completed.stdout.splitlines():
        field, _, name = line.partition('\t')
        if field.isdigit() and name:
            sizes[Path(name)] = int(field)
    return sizes


def inside(path, parent):
    return path == parent or parent in path.parents


def unexplained_directories(sizes, known, threshold, containers=()):
    """Deepest scanned directories holding more than threshold bytes that no registered root explains (bottom-up).

    A container root (tmp/, work/) is budgeted as a whole but still scanned: its own loose bytes are never flagged,
    while a large unregistered directory inside it is."""
    outermost = [root for root in known if not any(other != root and inside(root, other) for other in known)]
    containers = set(containers)
    children = {}
    for path in sizes:
        children.setdefault(path.parent, []).append(path)
    unexplained, flagged = {}, []
    for path in sorted(sizes, key=lambda item: len(item.parts), reverse=True):
        if any(inside(path, root) for root in outermost):
            continue
        listed = children.get(path, [])
        own = sizes[path] - sum(sizes[child] for child in listed)
        own -= sum(root_bytes(root, sizes) for root in outermost
                   if path in root.parents and not any(inside(root, child) for child in listed))
        total = own + sum(unexplained.get(child, 0) for child in listed)
        if path in containers:
            total = 0
        if total > threshold:
            flagged.append({'path': str(path), 'bytes': total})
            total = 0
        unexplained[path] = max(total, 0)
    return sorted(flagged, key=lambda row: -row['bytes'])


def root_bytes(root, sizes):
    if root in sizes:
        return sizes[root]
    return tree_bytes(root) if root.exists() else 0


def prune_stale_files(path, age_seconds, max_file_bytes, now):
    removed = freed = 0
    for base, _, names in os.walk(path):
        for name in names:
            candidate = Path(base) / name
            try:
                facts = candidate.lstat()
            except OSError:
                continue
            idle = now - facts.st_mtime
            if idle < STALE_GRACE_SECONDS:
                continue
            if idle > age_seconds or (max_file_bytes and facts.st_size > max_file_bytes):
                candidate.unlink(missing_ok=True)
                removed += 1
                freed += facts.st_size
    return f'removed {removed} file(s), {freed} bytes' if removed else None


def prune_root(root, entry, path, measured, now):
    kind = entry.get('prune', PRUNE_REPORT)
    budget = entry.get('budget_gb')
    if kind == PRUNE_STALE:
        return prune_stale_files(path, float(entry.get('age_hours', 24)) * 3600,
                                 float(entry.get('max_file_gb', 0)) * GIGABYTE, now)
    if kind == PRUNE_CLONES:
        completed = subprocess.run(['bash', str(root / 'ops/testing/prune_test_clones.sh')],
                                   capture_output=True, text=True, timeout=1800)
        detail = (completed.stdout or completed.stderr).strip()
        return None if detail.endswith('dropped 0') else detail
    if kind == PRUNE_GO and budget is not None and measured is not None and measured > budget * GIGABYTE:
        cleaned, detail = clean_go_cache(root, path)
        return 'go clean -cache' if cleaned else f'go clean failed: {detail}'
    return None


def pressure_actions(root, registry, now):
    """Below the warning level the ordinary plan rules (expired scratch, unpinned tmp, merged leaves) apply at once."""
    actions = []
    with workspace_registry.lock('workspace', 'workspace-gc', LOCK_TIMEOUT, root):
        for row in plan_document(root, registry, now)['rows']:
            status, detail = apply_row(root, registry, row, now)
            if status != 'SKIPPED':
                actions.append(f'{status} {row["path"]}: {detail}')
    return actions


def full_scan_due(previous, settings, free, warn_bytes, now):
    if previous is None or free < warn_bytes:
        return True
    hours = float(settings.get('full_scan_hours', DEFAULT_FULL_SCAN_HOURS))
    return now - previous.get('full_scan_epoch', 0) > hours * 3600


def command_watch(root, prune, force_full):
    registry = require_registry(root)
    settings = space_settings(registry)
    limits = budgets(registry)
    now = time.time()
    report_path = root / SPACE_REPORT
    previous = workspace_registry.read_json(report_path) if report_path.is_file() else None
    free = shutil.disk_usage(root).free
    warn_bytes = float(limits.get('free_disk_warn_gb', 0)) * GIGABYTE
    entries = settings.get('roots') or []
    roots = [(entry, space_path(root, entry['path'])) for entry in entries]
    full = force_full or full_scan_due(previous, settings, free, warn_bytes, now)
    sizes = {}
    if full:
        for scan in settings.get('scan') or []:
            sizes.update(depth_sizes(space_path(root, scan['path']), int(scan.get('depth', 1))))
    actions, rows = [], []
    for entry, path in roots:
        measured = sizes.get(path)
        if measured is None and path.exists() and (full or entry.get('prune', PRUNE_REPORT) != PRUNE_REPORT):
            measured = tree_bytes(path)
        if measured is None and previous:
            measured = next((row['bytes'] for row in previous.get('roots', []) if row['path'] == entry['path']), None)
        action = prune_root(root, entry, path, measured, now) if prune and path.exists() else None
        if action:
            actions.append(f'{entry["path"]}: {action}')
            measured = tree_bytes(path)
        budget = entry.get('budget_gb')
        rows.append({'path': entry['path'], 'bytes': measured, 'budget_gb': budget,
                     'prune': entry.get('prune', PRUNE_REPORT),
                     'over_budget': bool(budget is not None and measured and measured > budget * GIGABYTE)})
    if prune and free < warn_bytes:
        actions.extend(pressure_actions(root, registry, now))
        free = shutil.disk_usage(root).free
    if full:
        threshold = float(settings.get('unknown_gb', DEFAULT_UNKNOWN_GB)) * GIGABYTE
        known = [path for entry, path in roots if not entry.get('container')]
        containers = [path for entry, path in roots if entry.get('container')]
        unknown = unexplained_directories(sizes, known, threshold, containers)
    else:
        unknown = (previous or {}).get('unknown', [])
    document = {'format': SPACE_FORMAT, 'generated_at': utc_stamp(), 'free_bytes': free,
                'warn_gb': limits.get('free_disk_warn_gb'), 'floor_gb': limits.get('free_disk_floor_gb'),
                'full_scan_epoch': now if full else (previous or {}).get('full_scan_epoch', 0),
                'roots': rows, 'unknown': unknown, 'actions': actions}
    report_path.parent.mkdir(parents=True, exist_ok=True)
    write_document(report_path, document)
    history = {'at': document['generated_at'], 'free_bytes': free, 'actions': actions}
    if full:
        history['roots'] = {row['path']: row['bytes'] for row in rows}
        history['unknown'] = unknown
    with open(root / SPACE_HISTORY, 'a') as handle:
        handle.write(json.dumps(history) + '\n')
    print(space_summary(document))
    for action in actions:
        print(f'pruned {action}')
    return 0


def space_summary(document, now=None):
    """One status line: free space, roots over budget, unexplained directories, report age."""
    over = [row['path'] for row in document.get('roots', []) if row.get('over_budget')]
    unknown = [f"{row['path']} ({row['bytes'] / GIGABYTE:.0f} GB)" for row in document.get('unknown', [])]
    stamp = datetime.strptime(document['generated_at'], '%Y-%m-%dT%H:%M:%SZ').replace(tzinfo=timezone.utc)
    age_minutes = ((now or time.time()) - stamp.timestamp()) / 60
    parts = [f"disk: {document['free_bytes'] / GIGABYTE:.0f} GB free"]
    warn = document.get('warn_gb')
    if warn and document['free_bytes'] < warn * GIGABYTE:
        parts.append(f'BELOW the {warn} GB warning level')
    parts.append(f"over budget: {', '.join(over)}" if over else 'no root over budget')
    shown = ', '.join(unknown[:SUMMARY_UNKNOWN_SHOWN]) + (f' and {len(unknown) - SUMMARY_UNKNOWN_SHOWN} more'
                                                         if len(unknown) > SUMMARY_UNKNOWN_SHOWN else '')
    parts.append(f'unregistered: {shown}' if unknown else 'nothing unregistered')
    parts.append(f'report {age_minutes:.0f} min old')
    return '; '.join(parts)


def main(argv=None):
    parser = argparse.ArgumentParser(description='Plan, apply and archive workspace garbage under the registry rules.')
    parser.add_argument('--root', help='workspace root (default: parents of this file)')
    commands = parser.add_subparsers(dest='command')
    plan_parser = commands.add_parser('plan', help='write a delete plan (dry run)')
    plan_parser.add_argument('--out', help='plan file (default: tmp/gc-plan-<utc>.json)')
    apply_parser = commands.add_parser('apply', help='apply a delete plan')
    apply_parser.add_argument('plan')
    archive_parser = commands.add_parser('archive', help='plan or apply the archive moves')
    archive_parser.add_argument('action', nargs='?', default='plan', choices=['plan', 'apply'])
    archive_parser.add_argument('plan_file', nargs='?')
    archive_parser.add_argument('--out', help='archive plan file (default: tmp/archive-plan-<utc>.json)')
    watch_parser = commands.add_parser('watch', help='measure the registered space roots, flag unregistered usage')
    watch_parser.add_argument('--prune', action='store_true', help='apply each root prune rule (the timer passes it)')
    watch_parser.add_argument('--full', action='store_true', help='force the full home scan now')
    arguments = parser.parse_args(argv)
    if arguments.command is None:
        parser.print_help()
        return 2
    root = root_of(arguments.root)
    try:
        if arguments.command == 'plan':
            return command_plan(root, arguments.out)
        if arguments.command == 'apply':
            return command_apply(root, arguments.plan)
        if arguments.command == 'watch':
            return command_watch(root, arguments.prune, arguments.full)
        if arguments.action == 'apply':
            if not arguments.plan_file:
                raise GarbageCollectionError('workspace_gc refused: archive apply needs a plan file')
            return command_archive_apply(root, arguments.plan_file)
        return command_archive_plan(root, arguments.out)
    except (GarbageCollectionError, workspace_registry.RegistryError, workspace_registry.LockTimeout) as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
