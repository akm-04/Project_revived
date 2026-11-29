"""Merge one lane task into the integration branch, the only supported merge path (section 6, R3-11).

  lane_merge.py <lane> <task> [--dry-run]

Under integration.lock then lane-<lane>.lock: the integration tree must be clean on the integration branch; the leaf
head is recorded; a dry-run contract merge-check passes; the leaf is merged with --no-ff; go vet runs in the
integration tree with the goenv environment; then the absorbing contract merge-check runs on the same leaf and head.
Any failure after the merge commit resets the integration branch to the recorded head and restores the stage registry
snapshot taken before the merge. On success it runs the branch ledger, appends the MERGES.md row, notes the task and
refreshes the worktree index outside the locks. Gates are never run here.
"""
import argparse
import datetime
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
MERGES_HEADER = ('# Merges\n\nRows are written by ops/lane_merge.py. The pre-redesign ledger is\n'
                 'work/i9/stages/I9-11/contract_recovery/MERGE_SEQUENCE.md (read-only history).\n\n'
                 '| utc | task | branch | merged head | merge commit | contract check | vet | ledger |\n'
                 '|---|---|---|---|---|---|---|---|\n')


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


def rollback(tree, integration_head, registry_directory, snapshot):
    result = git(tree, 'reset', '--hard', integration_head)
    if result.returncode != 0:
        raise MergeError(f'git reset --hard {integration_head} failed: {result.stderr.strip()}')
    if snapshot is None or registry_directory is None:
        return
    shutil.rmtree(registry_directory)
    shutil.copytree(snapshot, registry_directory)


def append_merge_row(root, lane, row):
    path = root / lane.folder / 'MERGES.md'
    text = path.read_text() if path.is_file() else MERGES_HEADER
    if not text.endswith('\n'):
        text += '\n'
    workspace_registry.atomic_write_text(path, text + row)


def append_task_note(task_file, note):
    text = task_file.read_text()
    if not text.endswith('\n'):
        text += '\n'
    workspace_registry.atomic_write_text(task_file, text + note)


def merge(root, lane_name, task, dry_run=False, vet=None, merge_check=None):
    root = Path(root).resolve()
    if not TASK_NAME.fullmatch(task):
        raise MergeError(f'task {task!r} is not a plain name [A-Za-z0-9][A-Za-z0-9._-]*')
    leaf = root / 'work/leaves' / lane_name / task
    with workspace_registry.lock('integration', 'lane-merge', 120, root):
        with workspace_registry.lock(f'lane-{lane_name}', 'lane-merge', 600, root):
            registry = workspace_registry.load(root)
            lane = registry.lane(lane_name)
            if lane.status != 'active':
                raise MergeError(f'lane {lane_name!r} is retired; nothing merges from it')
            tree = root / registry.workspace['backend']['integration_tree']
            task_file = task_file_of(root, lane, task)
            status = merge_locked(root, registry, lane, tree, leaf, task, task_file, dry_run,
                                  vet or default_vet(root), merge_check or default_merge_check())
    if status == 0 and not dry_run:
        refresh_index(root)
    return status


def merge_locked(root, registry, lane, tree, leaf, task, task_file, dry_run, vet, merge_check):
    backend = registry.workspace['backend']
    integration_branch = backend['integration_branch']
    leaf_branch = f'{lane.name}/{task}'
    if not (tree / '.git').exists():
        raise MergeError(f'integration tree {tree.relative_to(root)!s} is not a worktree')
    actual_branch = git_value(tree, 'rev-parse', '--abbrev-ref', 'HEAD')
    if actual_branch != integration_branch:
        raise MergeError(f'integration tree is on {actual_branch!r}, not {integration_branch!r}')
    if git_value(tree, 'status', '--porcelain'):
        raise MergeError('integration tree is dirty; commit or discard its changes first')
    integration_head = git_value(tree, 'rev-parse', 'HEAD')

    if not (leaf / '.git').exists():
        raise MergeError(f'leaf {leaf.relative_to(root)!s} is not a worktree')
    if git_value(leaf, 'rev-parse', '--abbrev-ref', 'HEAD') != leaf_branch:
        raise MergeError(f'leaf {leaf.relative_to(root)!s} is not on branch {leaf_branch!r}')
    leaf_head = git_value(leaf, 'rev-parse', 'HEAD')
    canonical = root / backend['canonical_repo']
    if git_value(canonical, 'rev-parse', f'refs/heads/{leaf_branch}') != leaf_head:
        raise MergeError(f'branch {leaf_branch!r} does not point at the leaf head {leaf_head[:12]}')

    task_text = task_file.read_text()
    base = recorded_base(task_text)
    if base is None:
        base = git_value(canonical, 'merge-base', integration_branch, leaf_head)
        print(f'note: no base commit recorded in {task_file.relative_to(root)!s}; using merge-base {base[:12]}')
    base_commit = git_value(canonical, 'rev-parse', '--verify', f'{base}^{{commit}}')

    status, _ = merge_check(leaf, base_commit, integration_head, True)
    if status != 0:
        return 1
    if dry_run:
        print(f'dry run: {leaf_branch} at {leaf_head[:12]} would merge into {integration_branch} at {integration_head[:12]}')
        return 0
    if git_value(canonical, 'rev-parse', f'refs/heads/{leaf_branch}') != leaf_head:
        raise MergeError(f'leaf branch {leaf_branch!r} moved during the check; rerun the merge')

    registry_directory = stage_registry(root, registry)
    if registry_directory is None:
        raise MergeError('no stage contract REGISTRY found for the phase FRONTIER; open the stage registry first')
    snapshot = snapshot_registry(root, registry_directory)

    message = f'Merge {leaf_branch}: {task_title(task_text, task)}'
    result = git(tree, 'merge', '--no-ff', '-m', message, leaf_head)
    if result.returncode != 0:
        git(tree, 'merge', '--abort')
        raise MergeError(f'git merge failed: {(result.stdout + result.stderr).strip()}')
    merge_commit = git_value(tree, 'rev-parse', 'HEAD')

    try:
        vet_status, vet_output = vet(tree)
    except Exception as error:  # a crashing checker is a failed check, never an unverified merge
        vet_status, vet_output = 1, str(error)
    if vet_status != 0:
        rollback(tree, integration_head, registry_directory, snapshot)
        print(vet_output, file=sys.stderr)
        print('merge rolled back: go vet failed', file=sys.stderr)
        return 1

    try:
        absorb_status, absorb_output = merge_check(leaf, base_commit, integration_head, False)
    except Exception as error:  # a crashing merge-check is a failed check
        absorb_status, absorb_output = 1, str(error)
    if absorb_status != 0:
        rollback(tree, integration_head, registry_directory, snapshot)
        print(absorb_output, file=sys.stderr)
        print('merge rolled back: the absorbing contract merge-check failed', file=sys.stderr)
        return 1

    try:
        ledger = 'PASS' if ledger_module().run(root) == 0 else 'FAIL'
    except Exception as error:  # the merge stands; the ledger row records that it failed
        print(f'branch ledger failed: {error}', file=sys.stderr)
        ledger = 'FAIL'
    utc = timestamp()
    append_merge_row(root, lane, f'| {utc} | {task} | {leaf_branch} | {leaf_head} | {merge_commit} | PASS | PASS | {ledger} |\n')
    append_task_note(task_file, f'- {utc} merged {merge_commit} into {integration_branch} '
                                f'(integration was at {integration_head[:12]})\n')
    print(f'merged {leaf_branch} {leaf_head[:12]} into {integration_branch} as {merge_commit[:12]}')
    return 0 if ledger == 'PASS' else 1


def refresh_index(root):
    try:
        document = worktree_index.scan(root, with_sizes=False)
        worktree_index.write(root, document)
    except Exception as error:  # administrative; never undoes a finished merge
        print(f'warning: worktree index not refreshed: {error}', file=sys.stderr)


def main(argv=None):
    parser = argparse.ArgumentParser(description='Merge one lane task into the integration branch.')
    parser.add_argument('lane')
    parser.add_argument('task')
    parser.add_argument('--dry-run', action='store_true', help='run the checks and stop before merging')
    arguments = parser.parse_args(argv)
    try:
        return merge(default_root(), arguments.lane, arguments.task, arguments.dry_run)
    except (MergeError, workspace_registry.RegistryError) as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
