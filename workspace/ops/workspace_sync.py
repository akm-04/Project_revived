"""Workspace status, drift checks and the doctor.

  workspace_sync.py status     facts plus volatile facts (integration head, live stage, sealed backend)
  workspace_sync.py --ensure   write only the generated targets whose bytes differ (under workspace.lock)
  workspace_sync.py --write    regenerate every generated target (same as state.py --write)
  workspace_sync.py --check    exit 1 when a generated target is stale
  workspace_sync.py --doctor   FAIL/WARN list: drift, registry, link, lane skeletons, locks, budgets, clusters

Thin CLI over ops/state.py, which stays the single writer (R3-8). No generated file is edited by hand.
"""
import argparse
import fnmatch
import os
import re
import shutil
import subprocess
import sys
import time
from concurrent.futures import ThreadPoolExecutor, TimeoutError as FuturesTimeoutError, as_completed
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import state
import workspace_gc
import workspace_registry

W = state.W
SKELETON_FILES = ('START_HERE.md', 'QUEUE.md', 'QUEUE_DONE.md', 'MERGES.md', 'HANDOFF.md')
DEAD_PATH = re.compile(r'(?<![\w/])((?:work|tmp|ops|inputs|outputs|checkpoints)/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*)')
TRAILING_PATH_PUNCTUATION = '.,;:)!?\'"`'
PATH_PATTERN_MARKERS = '{*|'
PRUNED_DIRECTORY_NAMES = frozenset({'.git', 'node_modules', '__pycache__', 'test-databases', 'cache'})
LARGE_FILE_BYTES = 1000 ** 2
LARGE_SCAN_ENTRY_CAP = 200000
LARGE_SCAN_SECONDS = 10
DIRECTORY_MEASURE_SECONDS = 20
DISK_REPORT_STALE_SECONDS = 3600
DIRECTORY_ENTRY_SECONDS = 10
DIRECTORY_MEASURE_WORKERS = 8


def registry_or_report(fails):
    try:
        return state.current_registry(W)
    except workspace_registry.RegistryError as error:
        fails.append(str(error))
        return None


def changed_targets(f):
    written = []
    for path, text in state.targets(f).items():
        if not path.is_file() or path.read_text() != text:
            workspace_registry.atomic_write_text(path, text)
            written.append(path)
    for directory, sources in state.wanted_links(f).items():
        current = sorted(item.name for item in state.managed_links(directory) if not item.is_symlink())
        if current != sorted(source.name for source in sources) or any((directory / source.name).is_symlink() for source in sources):
            directory.mkdir(parents=True, exist_ok=True)
            for item in state.managed_links(directory):
                item.unlink()
            for source in sources:
                destination = directory / source.name
                destination.unlink(missing_ok=True)
                os.link(source, destination)
            written.append(directory)
    for link, target in state.link_targets().items():
        if not link.is_symlink() or os.readlink(link) != target:
            workspace_registry.atomic_symlink(link, target)
            written.append(link)
    return written


def ensure():
    registry = state.current_registry(W)
    if registry is None:
        written = changed_targets(state.facts())
    else:
        with workspace_registry.lock('workspace', 'workspace-sync', 600, W):
            written = changed_targets(state.facts())
    for path in written:
        print(f'WROTE {state.rel(path) if path.is_relative_to(W) else path}')
    if not written:
        print('clean: every generated target is current')
    return 0


def check():
    f = state.facts()
    problems = state.stale(f)
    if problems:
        print('STALE: ' + ', '.join(problems))
        return 1
    print('clean: every generated target is current')
    return 0


def status():
    f = state.facts()
    print(state.summary(f))
    live = f['live_stage'] or {}
    sealed = f['sealed_backend'] or {}
    print(f"Volatile: live stage {live.get('stage')}/{live.get('step')}; sealed backend {str(sealed.get('head'))[:7]} "
          f"on {sealed.get('branch')}; workspace mode {'registry' if state.current_registry(W) else 'fallback'}.")
    registry = state.current_registry(W)
    if registry is not None:
        tree = W / registry.workspace['backend']['integration_tree']
        try:
            print(f"Integration: {state.rel(tree)} {state.git_in(tree, 'rev-parse', '--abbrev-ref', 'HEAD')} "
                  f"{state.git_in(tree, 'rev-parse', 'HEAD')[:7]}"
                  f"{' (DIRTY)' if state.git_in(tree, 'status', '--porcelain') else ''}.")
        except Exception as error:  # a broken tree is a doctor finding, not a status crash
            print(f'Integration: {state.rel(tree)} unreadable ({error}).')
    document = _disk_report()
    print(workspace_gc.space_summary(document) if document else 'disk: no watch report yet (ops/workspace_gc.py watch)')
    return 0


def _disk_report():
    path = W / workspace_gc.SPACE_REPORT
    return workspace_registry.read_json(path) if path.is_file() else None


def _du_bytes(path, deadline):
    """Apparent bytes under path, or None when du fails or the shared deadline cut it."""
    seconds = min(DIRECTORY_ENTRY_SECONDS, deadline - time.monotonic())
    if seconds <= 0:
        return None
    try:
        result = subprocess.run(['du', '-sb', str(path)], capture_output=True, text=True, timeout=seconds)
    except (OSError, subprocess.TimeoutExpired):
        return None
    if result.returncode != 0:
        return None
    head = result.stdout.split('\t', 1)[0]
    return int(head) if head.isdigit() else None


def _measured_bytes(directory, deadline):
    """(apparent bytes, complete): du per top-level entry in parallel; a slow entry is dropped, not waited for."""
    entries = sorted(directory.iterdir())
    total, complete = 0, True
    with ThreadPoolExecutor(max_workers=DIRECTORY_MEASURE_WORKERS) as pool:
        futures = [pool.submit(_du_bytes, entry, deadline) for entry in entries]
        try:
            for future in as_completed(futures, timeout=max(0.0, deadline - time.monotonic())):
                size = future.result()
                if size is None:
                    complete = False
                    continue
                total += size
        except FuturesTimeoutError:
            complete = False
    return total, complete


def _pid_alive(pid):
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    return True


def _lock_failures():
    fails = []
    for path in sorted((W / 'tmp/locks').glob('*.lock')) if (W / 'tmp/locks').is_dir() else []:
        holder = workspace_registry.read_holder(path)
        if not holder:
            continue
        parts = holder.split()
        if len(parts) < 2 or not parts[1].isdigit():
            continue
        if not _pid_alive(int(parts[1])):
            fails.append(f'stale lock {path.name}: holder {holder}; release with rm {state.rel(path)}')
    return fails


def _ops_mirror_findings():
    mirror = W / 'inputs/ops_mirror'
    if not mirror.is_dir():
        return []
    def files(root):
        found = {}
        for base, directories, names in os.walk(root):
            directories[:] = [name for name in directories if name != '__pycache__' and not name.endswith('.pre_')]
            for name in names:
                if name.endswith('.pyc') or name.endswith('.pre_'):
                    continue
                path = Path(base) / name
                found[str(path.relative_to(root))] = path
        return found
    current, sealed = files(W / 'ops'), files(mirror)
    differing = sorted(name for name in set(current) | set(sealed)
                       if name not in current or name not in sealed or current[name].read_bytes() != sealed[name].read_bytes())
    if differing:
        return [f'inputs/ops_mirror differs from ops/ in {len(differing)} file(s), refreshed at the next seal; '
                f'e.g. {", ".join(differing[:5])}']
    return []


def _skeleton_failures(registry):
    fails = []
    for lane in registry.lanes:
        if lane.status != 'active':
            continue
        for folder in lane.folders():
            directory = W / folder
            missing = [name for name in SKELETON_FILES if not (directory / name).is_file()]
            if not (directory / 'tasks').is_dir():
                missing.append('tasks/')
            if missing:
                fails.append(f"active lane {lane.name!r} folder {folder!r} is missing {', '.join(missing)}")
    return fails


def _integration_failure(registry):
    tree = W / registry.workspace['backend']['integration_tree']
    branch = registry.workspace['backend']['integration_branch']
    try:
        actual = state.git_in(tree, 'rev-parse', '--abbrev-ref', 'HEAD')
    except Exception:
        return [f'integration tree {state.rel(tree)} is not a readable worktree']
    if actual != branch:
        return [f'integration tree {state.rel(tree)} is on {actual!r}, not {branch!r}']
    return []


def _budget_findings(registry):
    budgets = registry.workspace.get('budgets', {})
    warns, infos = [], []
    for name, key in (('tmp', 'tmp_gb'), ('logs', 'logs_gb')):
        limit = budgets.get(key)
        directory = W / name
        if not limit or not directory.is_dir():
            continue
        deadline = time.monotonic() + DIRECTORY_MEASURE_SECONDS
        measured, complete = _measured_bytes(directory, deadline)
        if measured > limit * 1000 ** 3:
            qualifier = '' if complete else 'at least '
            warns.append(f'{name}/ uses {qualifier}{measured / 1000 ** 3:.1f} GB, over the {limit} GB budget')
        elif not complete:
            infos.append(f'{name}/ size check incomplete: a subtree did not finish within '
                         f'{DIRECTORY_ENTRY_SECONDS} s; at least {measured / 1000 ** 3:.1f} GB used')
    free_warn = budgets.get('free_disk_warn_gb')
    free_gigabytes = shutil.disk_usage(W).free / 1000 ** 3
    if free_warn and free_gigabytes < free_warn:
        warns.append(f'only {free_gigabytes:.0f} GB free on the workspace disk, below the {free_warn} GB warning level')
    warns.extend(_disk_watch_findings())
    return warns, infos


def _disk_watch_findings():
    document = _disk_report()
    if document is None:
        return ['no disk watch report: the gxb-disk-watch timer has not run (see ops/systemd/gxb-disk-watch.timer)']
    findings = []
    stamp = time.mktime(time.strptime(document['generated_at'], '%Y-%m-%dT%H:%M:%SZ')) - time.timezone
    if time.time() - stamp > DISK_REPORT_STALE_SECONDS:
        findings.append(f"disk watch report is from {document['generated_at']}: is the gxb-disk-watch timer running?")
    findings.extend(f"{row['path']} uses {row['bytes'] / 1000 ** 3:.1f} GB, over its {row['budget_gb']} GB space budget"
                    for row in document.get('roots', []) if row.get('over_budget'))
    findings.extend(f"{row['path']} holds {row['bytes'] / 1000 ** 3:.1f} GB that no space root registers"
                    for row in document.get('unknown', []))
    return findings


def _worktree_roots(registry):
    canonical = W / registry.workspace['backend']['canonical_repo']
    try:
        result = subprocess.run(['git', '-C', str(canonical), 'worktree', 'list', '--porcelain'],
                                capture_output=True, text=True, timeout=DIRECTORY_ENTRY_SECONDS)
    except (OSError, subprocess.TimeoutExpired):
        return set()
    if result.returncode != 0:
        return set()
    roots = set()
    for line in result.stdout.splitlines():
        if line.startswith('worktree '):
            roots.add(Path(line[len('worktree '):]).resolve())
    return roots


def _scan_large_files(folder, patterns, worktrees, deadline):
    warns, scanned = [], 0
    for base, directories, names in os.walk(folder):
        if time.monotonic() > deadline or scanned >= LARGE_SCAN_ENTRY_CAP:
            return warns, scanned, True
        directories[:] = [name for name in directories
                          if name not in PRUNED_DIRECTORY_NAMES
                          and (not worktrees or (Path(base) / name).resolve() not in worktrees)]
        scanned += len(names)
        for name in names:
            path = Path(base) / name
            try:
                size = path.lstat().st_size
            except OSError:
                continue
            if size > LARGE_FILE_BYTES and not any(fnmatch.fnmatch(name, pattern) for pattern in patterns):
                warns.append(f'large file in a lane folder: {state.rel(path)} ({size // 1000 ** 2} MB)')
    return warns, scanned, False


def _large_file_findings(registry):
    patterns = registry.workspace.get('large_files', [])
    worktrees = _worktree_roots(registry)
    deadline = time.monotonic() + LARGE_SCAN_SECONDS
    warns, infos, scanned, truncated = [], [], 0, False
    for lane in registry.lanes:
        if truncated or lane.status != 'active':
            continue
        for folder in lane.folders():
            folder_warns, folder_scanned, truncated = _scan_large_files(W / folder, patterns, worktrees, deadline)
            warns.extend(folder_warns)
            scanned += folder_scanned
            if truncated:
                break
    if truncated:
        infos.append(f'large-file scan stopped after {scanned} entries '
                     f'(cap {LARGE_SCAN_ENTRY_CAP} entries / {LARGE_SCAN_SECONDS} s); later folders were not checked')
    return warns, infos


def _queue_in_progress(directory):
    path = directory / 'QUEUE.md'
    if not path.is_file():
        return []
    found = []
    for line in path.read_text().splitlines():
        if not line.startswith('|'):
            continue
        cells = [cell.strip() for cell in line.strip().strip('|').split('|')]
        if len(cells) < 2 or cells[1] != 'IN-PROGRESS':
            continue
        found.append(cells[0])
    return found


def _task_warnings(registry):
    import time
    warns, now = [], time.time()
    for lane in registry.lanes:
        if lane.status != 'active':
            continue
        directory = W / lane.folder
        active = _queue_in_progress(directory)
        if not active:
            continue
        for task in active:
            note = directory / 'tasks' / f'{task}.md'
            age = (now - note.stat().st_mtime) if note.is_file() else None
            if age is None or age > 72 * 3600:
                warns.append(f'{lane.name} task {task} is IN-PROGRESS with no note for 72 h')
        records = [W / series.record for series in lane.series if (W / series.record).is_file()]
        newest = max((record.stat().st_mtime for record in records), default=None)
        if newest is None:
            warns.append(f'{lane.name} has IN-PROGRESS work and no checkpoint record')
        elif now - newest > 48 * 3600:
            warns.append(f'{lane.name} has IN-PROGRESS work and no checkpoint for 48 h')
    return warns


def _git_output(tree, *arguments):
    result = subprocess.run(['git', '-C', str(tree), *arguments], capture_output=True, text=True)
    return result.stdout.split() if result.returncode == 0 else None


def _merged_leaf_warnings(registry):
    backend = registry.workspace['backend']
    canonical = W / backend['canonical_repo']
    integration = backend['integration_branch']
    expiry_days = float(registry.workspace.get('budgets', {}).get('worktree_expiry_days', 14))
    warns = []
    for leaf in sorted((W / 'work/leaves').glob('*/*')):
        if not (leaf / '.git').exists():
            continue
        head = _git_output(leaf, 'rev-parse', 'HEAD')
        if not head or head[0] not in (_git_output(canonical, 'rev-list', integration) or []):
            continue
        epoch = _git_output(canonical, 'show', '-s', '--format=%ct', head[0])
        if not epoch or time.time() - int(epoch[0]) <= expiry_days * 86400:
            continue
        warns.append(f'merged leaf {state.rel(leaf)} is older than {expiry_days:g} days; remove it with workspace_gc')
    return warns


def _cluster_findings(registry):
    clusters = W / 'tmp/test-databases'
    if not clusters.is_dir():
        return [], []
    registered = (W / registry.workspace['test_cluster']['dir']).resolve()
    expected = registered.name
    harness = (W / 'test_harness/runtime')
    warns, infos = [], []
    for directory in sorted(clusters.iterdir()):
        if not directory.is_dir() or directory.name == expected:
            continue
        resolved = directory.resolve()
        if resolved == registered:
            infos.append(f'{state.rel(directory)} is a compatibility symlink to {state.rel(registered)}; '
                         f'repair task T0001 removes it')
            continue
        if harness.is_dir() and resolved.is_relative_to(harness.resolve()):
            continue
        warns.append(f'postgres cluster outside the registered test cluster: {state.rel(directory)}')
    return warns, infos


def _dead_path_problem(token, following_character):
    """The path a warning should name, or None when the token is an existing path or a placeholder."""
    cleaned = token.rstrip(TRAILING_PATH_PUNCTUATION)
    if not cleaned or following_character == '<':
        return None
    if following_character in PATH_PATTERN_MARKERS:
        pattern = cleaned + '*'
        return None if any(W.glob(pattern)) else pattern
    return None if (W / cleaned).exists() else cleaned


def _dead_path_warnings(registry):
    warns = []
    files = [W / 'RULES.md', W / 'work/RULINGS.md', *sorted((W / 'ops').glob('*.md'))]
    for lane in registry.lanes:
        files.extend(sorted((W / lane.folder).glob('*.md')))
    phase = registry.workspace['roadmap']['phase_folder']
    files.extend(sorted((W / phase).glob('*.md')))
    for path in files:
        if not path.is_file():
            continue
        try:
            text = path.read_text()
        except OSError:
            continue
        seen = set()
        for match in DEAD_PATH.finditer(text):
            token = match.group(1)
            if any(marker in token for marker in ('<', '>', '*', 'NN', 'PHASE', 'NODE')):
                continue
            problem = _dead_path_problem(token, text[match.end():match.end() + 1])
            if problem is None or problem in seen:
                continue
            seen.add(problem)
            warns.append(f'{state.rel(path)} names a missing path: {problem}')
    return warns


def doctor():
    fails, warns, infos = [], [], []
    registry = registry_or_report(fails)
    f = None
    try:
        f = state.facts()
    except SystemExit as error:
        fails.append(str(error))
    if f is not None:
        fails.extend(state.stale(f))
    if registry is None:
        warns.append('workspace registry not seeded (work/WORKSPACE.json absent); running in fallback mode')
    else:
        fails.extend(_integration_failure(registry))
        fails.extend(_skeleton_failures(registry))
        budget_warns, budget_infos = _budget_findings(registry)
        large_file_warns, large_file_infos = _large_file_findings(registry)
        cluster_warns, cluster_infos = _cluster_findings(registry)
        warns.extend(budget_warns)
        warns.extend(large_file_warns)
        warns.extend(_task_warnings(registry))
        warns.extend(_merged_leaf_warnings(registry))
        warns.extend(cluster_warns)
        warns.extend(_dead_path_warnings(registry))
        infos.extend(budget_infos)
        infos.extend(large_file_infos)
        infos.extend(cluster_infos)
    fails.extend(_lock_failures())
    infos.extend(_ops_mirror_findings())
    for problem in fails:
        print(f'FAIL: {problem}')
    for problem in warns:
        print(f'WARN: {problem}')
    for problem in infos:
        print(f'INFO: {problem}')
    print(f'doctor: {len(fails)} failure(s), {len(warns)} warning(s), {len(infos)} info')
    return 1 if fails else 0


def refresh_contract_index():
    """Keeps tmp/fleet_contracts current for sessions that never run a queue task (OpenCode, the auditor)."""
    try:
        import contract_index
        contract_index.write()
    except Exception as error:  # the index is a convenience copy; a failure must not block a checkpoint
        print(f'WARN contract index not refreshed: {error}', file=sys.stderr)


def main(argv=None):
    parser = argparse.ArgumentParser(description='Workspace status, generated-target sync and doctor.')
    group = parser.add_mutually_exclusive_group()
    group.add_argument('--ensure', action='store_true', help='write only changed generated targets')
    group.add_argument('--write', action='store_true', help='regenerate every generated target')
    group.add_argument('--check', action='store_true', help='exit 1 when a generated target is stale')
    group.add_argument('--doctor', action='store_true', help='FAIL/WARN list')
    group.add_argument('--status', action='store_true', help='print facts and volatile facts (default)')
    arguments = parser.parse_args(argv)
    if arguments.ensure:
        return ensure()
    if arguments.write:
        f = state.facts()
        registry = state.current_registry(W)
        if registry is None:
            state.write(f)
        else:
            with workspace_registry.lock('workspace', 'workspace-sync', 600, W):
                state.write(f, acquire_lock=False)
        refresh_contract_index()
        return 0
    if arguments.check:
        return check()
    if arguments.doctor:
        return doctor()
    return status()


if __name__ == '__main__':
    sys.exit(main())
