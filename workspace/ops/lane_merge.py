"""Merge one lane task into the integration branch, the only supported merge path (section 6, R3-11).

  lane_merge.py <lane> <task> [--dry-run] [--into-task <task>]

The destination is the integration tree by default, or an existing same-lane task worktree when --into-task names one:
its tasks/<task>.md record, its <lane>/<task> branch and its Git worktree registration must agree, and it must be
clean. Under integration.lock then lane-<lane>.lock: the destination tree must be clean on the destination branch; the
leaf head is recorded; its recorded base must be an ancestor of both sides and its history may not contain merge
commits (workers do not merge other branches into a leaf); a dry-run contract merge-check passes; the leaf is merged with --no-ff; go vet runs in the
destination tree with the goenv environment; then the absorbing contract merge-check runs on the same leaf and head.
Any failure after the merge commit preserves the merge and the registry for manual review: there is no automatic
branch reset, registry restore or abort, and the command reports the captured destination, the observed destination
head/branch/status and the pre-merge snapshot instead of claiming recovery. A failed git merge is likewise left in
progress with the same diagnostics. On success it runs the branch ledger, appends the MERGES.md row, notes the task
and refreshes the worktree index outside the locks. Gates are never run here.
"""
import argparse
import collections
import datetime
import hashlib
import importlib.util
import os
import re
import shlex
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import workspace_registry
import worktree_index

WORKSPACE_LEDGER = 'gxb_workspace_branch_ledger'

TASK_NAME = re.compile(r'[A-Za-z0-9][A-Za-z0-9._-]*')
BASE_COMMIT = re.compile(r'^\s*-\s*base commit:\s*([0-9a-fA-F]{7,40})\s*$', flags=re.MULTILINE)
BRANCH_RECORD = re.compile(r'^\s*-\s*branch:\s*(\S+)\s*$', flags=re.MULTILINE)
MERGES_COLUMNS = ('| utc | task | branch | merged head | merge commit | contract check | vet | ledger | '
                  'destination |\n|---|---|---|---|---|---|---|---|---|\n')
LEGACY_MERGES_COLUMNS = ('| utc | task | branch | merged head | merge commit | contract check | vet | ledger |\n'
                         '|---|---|---|---|---|---|---|---|\n')
MERGES_HEADER = ('# Merges\n\nRows are written by ops/lane_merge.py. The pre-redesign ledger is\n'
                 'work/i9/stages/I9-11/contract_recovery/MERGE_SEQUENCE.md (read-only history).\n\n'
                 + MERGES_COLUMNS)


Destination = collections.namedtuple('Destination', 'tree branch')


class MergeError(Exception):
    """A refused merge: the message says what to fix."""


def default_root():
    return Path(__file__).resolve().parents[1]


def ledger_module():
    """ops/branch_ledger.py under its own module name: importing it as `branch_ledger` would shadow the
    contract_recovery implementation that test_ops_provenance imports."""
    path = Path(__file__).with_name('branch_ledger.py')
    specification = importlib.util.spec_from_file_location(WORKSPACE_LEDGER, path)
    module = importlib.util.module_from_spec(specification)
    specification.loader.exec_module(module)
    return module


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *arguments], capture_output=True, text=True)


def git_value(tree, *arguments):
    result = git(tree, *arguments)
    if result.returncode != 0:
        raise MergeError(f'git {" ".join(arguments)} failed in {tree}: {result.stderr.strip()}')
    return result.stdout.strip()


def timestamp():
    return datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')


def run_process(argv, cwd, environment=None):
    result = subprocess.run(argv, cwd=str(cwd), capture_output=True, text=True, env=environment)
    output = result.stdout + result.stderr
    if output:
        print(output, end='')
    return result.returncode, output


def default_merge_check():
    """The contract merge-check on the leaf: (tree, base, into, dry_run) -> (status, output)."""
    script = Path(__file__).with_name('contract_manifest.py')

    def merge_check(tree, base, into, dry_run):
        argv = [sys.executable, str(script), 'merge-check', '--tree', str(tree), '--base', base, '--into', into]
        if dry_run:
            argv.append('--dry-run')
        return run_process(argv, tree)
    return merge_check


def default_vet(root):
    """go vet with the goenv environment, the integration tree selected: (tree) -> (status, output)."""
    script = f'. {shlex.quote(str(root / "ops/testing/goenv.sh"))} && go vet -tags "postgres river" ./...'

    def vet(tree):
        environment = dict(os.environ, GXB_BACKEND=str(tree))
        return run_process(['bash', '-c', script], tree, environment)
    return vet


def task_file_of(root, lane, task):
    path = root / lane.folder / 'tasks' / f'{task}.md'
    if not path.is_file():
        raise MergeError(f'task file {path.relative_to(root)!s} is missing; create the leaf with ops/worktree_new.py')
    return path


def task_title(text, task):
    for line in text.splitlines():
        if line.startswith('# '):
            return line[2:].strip()
    return task


def recorded_base(text):
    match = BASE_COMMIT.search(text)
    return match.group(1) if match else None


def stage_registry(root, registry):
    phase_folder = registry.workspace['roadmap']['phase_folder']
    frontier = workspace_registry.read_json(root / phase_folder / 'passmap/inputs/FRONTIER.json') or {}
    stage = frontier.get('stage')
    if not stage:
        return None
    directory = root / phase_folder / 'stages' / stage / 'REGISTRY'
    return directory if directory.is_dir() else None


def snapshot_registry(root, directory):
    stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    destination = root / 'tmp/locks' / f'merge-{stamp}' / 'REGISTRY'
    if destination.exists():
        raise MergeError(f'merge snapshot {destination.relative_to(root)!s} already exists')
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copytree(directory, destination)
    return destination


def recorded_branch(text):
    match = BRANCH_RECORD.search(text)
    return match.group(1) if match else None


def worktree_registration(canonical):
    """{resolved path: branch ref} from git worktree list: only a tree registered there belongs to this repo."""
    listing = git_value(canonical, 'worktree', 'list', '--porcelain')
    entries = {}
    path = branch = None
    for line in listing.splitlines() + ['']:
        if line.startswith('worktree '):
            path = line[len('worktree '):]
        elif line.startswith('branch '):
            branch = line[len('branch '):]
        elif not line.strip() and path is not None:
            entries[Path(path).resolve()] = branch
            path = branch = None
    return entries


def verify_destination(root, registry, destination):
    """The explicit destination is the registered worktree of its own branch, clean and at that branch head."""
    canonical = root / registry.workspace['backend']['canonical_repo']
    registered = worktree_registration(canonical)
    expected = f'refs/heads/{destination.branch}'
    if registered.get(Path(destination.tree).resolve()) != expected:
        raise MergeError(f'destination {destination.tree.relative_to(root)!s} is not a worktree registered in '
                         f'{canonical.relative_to(root)!s} on branch {destination.branch!r}')
    actual_branch = git_value(destination.tree, 'rev-parse', '--abbrev-ref', 'HEAD')
    if actual_branch != destination.branch:
        raise MergeError(f'destination {destination.tree.relative_to(root)!s} is on {actual_branch!r}, '
                         f'not {destination.branch!r}')
    if git_value(destination.tree, 'status', '--porcelain'):
        raise MergeError(f'destination {destination.tree.relative_to(root)!s} is dirty; commit or discard its '
                         f'changes first')
    head = git_value(destination.tree, 'rev-parse', 'HEAD')
    if git_value(canonical, 'rev-parse', f'refs/heads/{destination.branch}') != head:
        raise MergeError(f'destination branch {destination.branch!r} does not point at its worktree head '
                         f'{head[:12]}; the branch moved outside its worktree')
    return head


def destination_of(root, registry, lane, task, into_task):
    if not TASK_NAME.fullmatch(into_task):
        raise MergeError(f'destination task {into_task!r} is not a plain name [A-Za-z0-9][A-Za-z0-9._-]*')
    if into_task == task:
        raise MergeError(f'source and destination are the same task {task!r}; name a different destination')
    branch = f'{lane.name}/{into_task}'
    tree = root / 'work/leaves' / lane.name / into_task
    task_file = root / lane.folder / 'tasks' / f'{into_task}.md'
    if not task_file.is_file():
        raise MergeError(f'destination task file {task_file.relative_to(root)!s} is missing; '
                         f'create the leaf with ops/worktree_new.py')
    recorded = recorded_branch(task_file.read_text())
    if recorded is None:
        raise MergeError(f'destination task file {task_file.relative_to(root)!s} records no branch; '
                         f'create the leaf with ops/worktree_new.py')
    if recorded != branch:
        raise MergeError(f'destination task file {task_file.relative_to(root)!s} records branch {recorded!r}, '
                         f'not {branch!r}')
    if not (tree / '.git').exists():
        raise MergeError(f'destination {tree.relative_to(root)!s} is not a worktree')
    destination = Destination(tree, branch)
    verify_destination(root, registry, destination)
    return destination


def file_hashes(directory):
    return {str(path.relative_to(directory)): hashlib.sha256(path.read_bytes()).hexdigest()
            for path in sorted(directory.rglob('*')) if path.is_file()}


def registry_state(directory):
    """Identity plus file hashes: a replaced directory is not the one this merge snapshotted."""
    status = directory.stat()
    return {'identity': (status.st_dev, status.st_ino), 'files': file_hashes(directory)}


def observed_git(tree, *arguments):
    result = git(tree, *arguments)
    return result.stdout.strip() if result.returncode == 0 else '<unavailable>'


def short(value, length=12):
    return value if value == '<unavailable>' else value[:length]


def destination_state(root, registry, destination, expected_head):
    """Problems with the destination being on expected_head, at its branch, clean and with the branch ref there."""
    canonical = root / registry.workspace['backend']['canonical_repo']
    problems = []
    head = git_value(destination.tree, 'rev-parse', 'HEAD')
    if expected_head is not None and head != expected_head:
        problems.append(f'its head is {head[:12]}, not {expected_head[:12]}')
    actual = git_value(destination.tree, 'rev-parse', '--abbrev-ref', 'HEAD')
    if actual != destination.branch:
        problems.append(f'it is on {actual!r}, not {destination.branch!r}')
    if git_value(destination.tree, 'status', '--porcelain'):
        problems.append('it is dirty (uncommitted changes)')
    ref = git_value(canonical, 'rev-parse', f'refs/heads/{destination.branch}')
    if expected_head is not None and ref != expected_head:
        problems.append(f'branch {destination.branch!r} is at {ref[:12]}, not {expected_head[:12]}')
    return problems


def is_ancestor(canonical, ancestor, descendant):
    result = git(canonical, 'merge-base', '--is-ancestor', ancestor, descendant)
    if result.returncode not in (0, 1):
        raise MergeError(f'git merge-base --is-ancestor {ancestor[:12]} {descendant[:12]} failed: '
                         f'{result.stderr.strip()}')
    return result.returncode == 0


def source_merges(canonical, base, leaf_head):
    result = git(canonical, 'rev-list', '--merges', f'{base}..{leaf_head}')
    if result.returncode != 0:
        raise MergeError(f'git rev-list --merges {base[:12]}..{leaf_head[:12]} failed: {result.stderr.strip()}')
    return result.stdout.split()


def require_source_base(canonical, destination, leaf_branch, base_commit, destination_head, leaf_head):
    """The recorded base must belong to both sides and the worker may not have merged other history in."""
    if not is_ancestor(canonical, base_commit, leaf_head):
        raise MergeError(f'source {leaf_branch!r} does not descend from its recorded base {base_commit[:12]}; '
                         f'rebase it onto {base_commit[:12]} or create a fresh leaf')
    if not is_ancestor(canonical, base_commit, destination_head):
        raise MergeError(f'recorded base {base_commit[:12]} of source {leaf_branch!r} is not an ancestor of '
                         f'destination {destination.branch!r} at {destination_head[:12]}; the source is based on '
                         f'unrelated history and must not be merged into it')
    merges = source_merges(canonical, base_commit, leaf_head)
    if merges:
        listed = ', '.join(short(commit) for commit in merges[:5])
        raise MergeError(f'source {leaf_branch!r} contains merge commit(s) {listed} after base {base_commit[:12]}; '
                         f'workers may not merge other branches into their leaf; rebase or create a fresh leaf')


def source_mismatch(canonical, leaf, leaf_branch, leaf_head):
    try:
        head = git_value(leaf, 'rev-parse', 'HEAD')
        actual = git_value(leaf, 'rev-parse', '--abbrev-ref', 'HEAD')
        ref = git_value(canonical, 'rev-parse', f'refs/heads/{leaf_branch}')
    except MergeError as error:
        return [str(error)]
    problems = []
    if head != leaf_head:
        problems.append(f'its head is {head[:12]}, not {leaf_head[:12]}')
    if actual != leaf_branch:
        problems.append(f'it is on {actual!r}, not {leaf_branch!r}')
    if ref != leaf_head:
        problems.append(f'branch {leaf_branch!r} is at {ref[:12]}, not {leaf_head[:12]}')
    return problems


def registry_note(registry_directory, pre_merge_state):
    try:
        state = registry_state(registry_directory)
    except OSError as error:
        return f'the contract registry {registry_directory.name} is unreadable ({error})'
    if state == pre_merge_state:
        return 'the contract registry is unchanged since the pre-merge snapshot'
    return 'the contract registry changed since the pre-merge snapshot'


def report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot, check,
                     detail=None):
    """Say exactly what failed and what was observed; never claim a branch or registry was restored."""
    tree = destination.tree
    head = observed_git(tree, 'rev-parse', 'HEAD')
    branch = observed_git(tree, 'rev-parse', '--abbrev-ref', 'HEAD')
    status = observed_git(tree, 'status', '--porcelain')
    hygiene = 'clean' if status == '' else 'dirty (see git status)'
    prefix = check if detail is None else f'{check} ({detail})'
    print(f'merge NOT rolled back: {prefix}. {short(merge_commit)} stays on {destination.branch}; destination '
          f'{tree.relative_to(root)!s} is at {short(head)} on {branch} and {hygiene}; '
          f'{registry_note(registry_directory, pre_merge_state)}; pre-merge snapshot '
          f'{snapshot.relative_to(root)!s}. Resolve manually before reusing the task.', file=sys.stderr)


def merge_failed_message(root, tree, destination_head, registry_directory, pre_merge_state, snapshot, output):
    head = observed_git(tree, 'rev-parse', 'HEAD')
    branch = observed_git(tree, 'rev-parse', '--abbrev-ref', 'HEAD')
    status = observed_git(tree, 'status', '--porcelain')
    merge_head = observed_git(tree, 'rev-parse', '-q', '--verify', 'MERGE_HEAD')
    hygiene = 'clean' if status == '' else 'dirty (a merge may be in progress)'
    progress = 'present' if merge_head != '<unavailable>' else 'absent'
    return (f'git merge failed: {output}. No abort or cleanup was attempted: destination '
            f'{tree.relative_to(root)!s} is at {short(head)} on {branch}, working tree {hygiene}, MERGE_HEAD '
            f'{progress}, captured destination {destination_head[:12]}; '
            f'{registry_note(registry_directory, pre_merge_state)}; pre-merge snapshot '
            f'{snapshot.relative_to(root)!s}. Resolve the merge manually; the branch and index were not restored.')


def append_merge_row(root, lane, row):
    path = root / lane.folder / 'MERGES.md'
    text = path.read_text() if path.is_file() else MERGES_HEADER
    text = text.replace(LEGACY_MERGES_COLUMNS, MERGES_COLUMNS)
    if not text.endswith('\n'):
        text += '\n'
    workspace_registry.atomic_write_text(path, text + row)


def append_task_note(task_file, note):
    text = task_file.read_text()
    if not text.endswith('\n'):
        text += '\n'
    workspace_registry.atomic_write_text(task_file, text + note)


def merge(root, lane_name, task, dry_run=False, vet=None, merge_check=None, into_task=None):
    root = Path(root).resolve()
    if not TASK_NAME.fullmatch(task):
        raise MergeError(f'task {task!r} is not a plain name [A-Za-z0-9][A-Za-z0-9._-]*')
    if into_task is not None and not TASK_NAME.fullmatch(into_task):
        raise MergeError(f'destination task {into_task!r} is not a plain name [A-Za-z0-9][A-Za-z0-9._-]*')
    if into_task is not None and into_task == task:
        raise MergeError(f'source and destination are the same task {task!r}; name a different destination')
    leaf = root / 'work/leaves' / lane_name / task
    with workspace_registry.lock('integration', 'lane-merge', 120, root):
        with workspace_registry.lock(f'lane-{lane_name}', 'lane-merge', 600, root):
            registry = workspace_registry.load(root)
            lane = registry.lane(lane_name)
            if lane.status != 'active':
                raise MergeError(f'lane {lane_name!r} is retired; nothing merges from it')
            destination = None
            if into_task is not None:
                destination = destination_of(root, registry, lane, task, into_task)
            task_file = task_file_of(root, lane, task)
            status = merge_locked(root, registry, lane, destination, leaf, task, task_file, dry_run,
                                  vet or default_vet(root), merge_check or default_merge_check())
    if status == 0 and not dry_run:
        refresh_index(root)
    return status


def merge_locked(root, registry, lane, destination, leaf, task, task_file, dry_run, vet, merge_check):
    backend = registry.workspace['backend']
    canonical = root / backend['canonical_repo']
    leaf_branch = f'{lane.name}/{task}'
    explicit = destination is not None
    if not explicit:
        destination = Destination(root / backend['integration_tree'], backend['integration_branch'])
    tree = destination.tree
    if not (tree / '.git').exists():
        raise MergeError(f'destination {tree.relative_to(root)!s} is not a worktree')
    if explicit:
        destination_head = verify_destination(root, registry, destination)
    else:
        problems = destination_state(root, registry, destination, None)
        if problems:
            raise MergeError(f'destination {destination.branch!r} is not ready: {"; ".join(problems)}')
        destination_head = git_value(tree, 'rev-parse', 'HEAD')

    if not (leaf / '.git').exists():
        raise MergeError(f'leaf {leaf.relative_to(root)!s} is not a worktree')
    if git_value(leaf, 'rev-parse', '--abbrev-ref', 'HEAD') != leaf_branch:
        raise MergeError(f'leaf {leaf.relative_to(root)!s} is not on branch {leaf_branch!r}')
    if git_value(leaf, 'status', '--porcelain'):
        raise MergeError(f'source {leaf.relative_to(root)!s} is dirty; commit or discard its changes before merging')
    leaf_head = git_value(leaf, 'rev-parse', 'HEAD')
    if git_value(canonical, 'rev-parse', f'refs/heads/{leaf_branch}') != leaf_head:
        raise MergeError(f'branch {leaf_branch!r} does not point at the leaf head {leaf_head[:12]}')

    task_text = task_file.read_text()
    base = recorded_base(task_text)
    if base is None:
        base = git_value(canonical, 'merge-base', destination_head, leaf_head)
        print(f'note: no base commit recorded in {task_file.relative_to(root)!s}; using merge-base {base[:12]}')
    base_commit = git_value(canonical, 'rev-parse', '--verify', f'{base}^{{commit}}')
    require_source_base(canonical, destination, leaf_branch, base_commit, destination_head, leaf_head)

    status, _ = merge_check(leaf, base_commit, destination_head, True)
    if status != 0:
        return 1
    if dry_run:
        print(f'dry run: {leaf_branch} at {leaf_head[:12]} would merge into {destination.branch} '
              f'at {destination_head[:12]}')
        return 0

    registry_directory = stage_registry(root, registry)
    if registry_directory is None:
        raise MergeError('no stage contract REGISTRY found for the phase FRONTIER; open the stage registry first')
    try:
        pre_merge_state = registry_state(registry_directory)
    except OSError as error:
        raise MergeError(f'cannot read contract registry {registry_directory.relative_to(root)!s}: {error}; '
                         f'nothing merged') from None
    try:
        snapshot = snapshot_registry(root, registry_directory)
    except OSError as error:
        raise MergeError(f'cannot copy the contract registry snapshot of '
                         f'{registry_directory.relative_to(root)!s}: {error}; nothing merged') from None
    try:
        copy_state = registry_state(snapshot)
        live_state = registry_state(registry_directory)
    except OSError as error:
        raise MergeError(f'cannot verify the contract registry snapshot {snapshot.relative_to(root)!s}: {error}; '
                         f'nothing merged') from None
    if copy_state['files'] != pre_merge_state['files']:
        raise MergeError(f'the contract registry changed while its merge snapshot was copied: snapshot '
                         f'{snapshot.relative_to(root)!s} does not match the captured state; nothing merged')
    if live_state != pre_merge_state:
        raise MergeError(f'the contract registry changed while its merge snapshot was copied: live state no longer '
                         f'matches the captured state (pre-merge snapshot {snapshot.relative_to(root)!s}); '
                         f'nothing merged')

    problems = source_mismatch(canonical, leaf, leaf_branch, leaf_head)
    if problems:
        raise MergeError(f'source {leaf_branch!r} moved during the checks ({"; ".join(problems)}); rerun the merge')
    problems = destination_state(root, registry, destination, destination_head)
    if problems:
        raise MergeError(f'destination {destination.branch!r} moved during the checks ({"; ".join(problems)}); '
                         f'rerun the merge')

    message = f'Merge {leaf_branch}: {task_title(task_text, task)}'
    result = git(tree, 'merge', '--no-ff', '-m', message, leaf_head)
    if result.returncode != 0:
        raise MergeError(merge_failed_message(root, tree, destination_head, registry_directory, pre_merge_state,
                                              snapshot, (result.stdout + result.stderr).strip()))
    merge_commit = git_value(tree, 'rev-parse', 'HEAD')
    if merge_commit != destination_head:
        first_parent = git_value(tree, 'rev-parse', 'HEAD^1')
        if first_parent != destination_head:
            report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                             'the merge landed on a different destination',
                             f'first parent {first_parent[:12]}, captured {destination_head[:12]}')
            return 1
    if not is_ancestor(canonical, leaf_head, merge_commit):
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the merge commit does not contain the captured source commit',
                         f'merged commit {leaf_head[:12]}')
        return 1

    try:
        vet_status, vet_output = vet(tree)
    except Exception as error:  # a crashing checker is a failed check, never an unverified merge
        vet_status, vet_output = 1, str(error)
    if vet_status != 0:
        print(vet_output, file=sys.stderr)
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'go vet failed')
        return 1

    problems = source_mismatch(canonical, leaf, leaf_branch, leaf_head)
    if problems:
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the source moved after the merge', '; '.join(problems))
        return 1
    problems = destination_state(root, registry, destination, merge_commit)
    if problems:
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the destination moved after the merge', '; '.join(problems))
        return 1

    try:
        absorb_status, absorb_output = merge_check(leaf, base_commit, destination_head, False)
    except Exception as error:  # a crashing merge-check is a failed check
        absorb_status, absorb_output = 1, str(error)
    if absorb_status != 0:
        print(absorb_output, file=sys.stderr)
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the absorbing contract merge-check failed')
        return 1

    problems = source_mismatch(canonical, leaf, leaf_branch, leaf_head)
    if problems:
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the source moved during absorption', '; '.join(problems))
        return 1
    problems = destination_state(root, registry, destination, merge_commit)
    if problems:
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the destination moved during absorption', '; '.join(problems))
        return 1

    try:
        ledger = 'PASS' if ledger_module().run(root) == 0 else 'FAIL'
    except Exception as error:  # the merge stands; the ledger row records that it failed
        print(f'branch ledger failed: {error}', file=sys.stderr)
        ledger = 'FAIL'
    problems = destination_state(root, registry, destination, merge_commit)
    if problems:
        report_preserved(root, destination, merge_commit, registry_directory, pre_merge_state, snapshot,
                         'the destination moved before recording success', '; '.join(problems))
        return 1
    utc = timestamp()
    append_merge_row(root, lane, f'| {utc} | {task} | {leaf_branch} | {leaf_head} | {merge_commit} | PASS | PASS | '
                                 f'{ledger} | {destination.branch} |\n')
    append_task_note(task_file, f'- {utc} merged {merge_commit} into {destination.branch} '
                                f'(was at {destination_head[:12]})\n')
    print(f'merged {leaf_branch} {leaf_head[:12]} into {destination.branch} as {merge_commit[:12]}')
    return 0 if ledger == 'PASS' else 1


def refresh_index(root):
    try:
        document = worktree_index.scan(root, with_sizes=False)
        worktree_index.write(root, document)
    except Exception as error:  # administrative; never undoes a finished merge
        print(f'warning: worktree index not refreshed: {error}', file=sys.stderr)


def main(argv=None):
    parser = argparse.ArgumentParser(description='Merge one lane task into the integration branch, or with '
                                                 '--into-task into another task worktree of the same lane.')
    parser.add_argument('lane')
    parser.add_argument('task')
    parser.add_argument('--dry-run', action='store_true', help='run the checks and stop before merging')
    parser.add_argument('--into-task', help='merge into this existing task worktree of the same lane instead of '
                                            'the integration branch')
    arguments = parser.parse_args(argv)
    try:
        return merge(default_root(), arguments.lane, arguments.task, arguments.dry_run,
                     into_task=arguments.into_task)
    except (MergeError, workspace_registry.RegistryError) as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
