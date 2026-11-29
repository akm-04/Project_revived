"""Create a worker worktree for one lane task (R2-26, section 6).

  worktree_new.py <lane> <task> [--base <ref>]

Under lane-<lane>.lock it runs `git -C <canonical> worktree add -b <lane>/<task> work/leaves/<lane>/<task> <base>`
(base defaults to the integration branch) and creates the lane's tasks/<task>.md from ops/templates/task.md, recording
the branch and the base commit. It refuses an unknown or retired lane, an existing branch and an existing path.
"""
import argparse
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import workspace_registry
import worktree_index

TASK_NAME = re.compile(r'[A-Za-z0-9][A-Za-z0-9._-]*')
TASK_TEMPLATE = Path('ops/templates/task.md')
TASK_TEMPLATE_TEXT = '# <task>\n\n- brief:\n- worker:\n- branch:\n- report:\n- verdict:\n'


class WorktreeError(Exception):
    """A refused worktree creation: the message says what to fix."""


def default_root():
    return Path(__file__).resolve().parents[1]


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *arguments], capture_output=True, text=True)


def git_value(tree, *arguments):
    result = git(tree, *arguments)
    if result.returncode != 0:
        raise WorktreeError(f'git {" ".join(arguments)} failed in {tree}: {result.stderr.strip()}')
    return result.stdout.strip()


def branch_exists(canonical, branch):
    return git(canonical, 'rev-parse', '--verify', '--quiet', f'refs/heads/{branch}').returncode == 0


def render_task(root, task):
    template = root / TASK_TEMPLATE
    text = template.read_text() if template.is_file() else TASK_TEMPLATE_TEXT
    return text.replace('# <task>', f'# {task}', 1)


def record_branch(text, branch, base_commit):
    branch_line = f'- branch: {branch}'
    if re.search(r'^- branch:.*$', text, flags=re.MULTILINE):
        text = re.sub(r'^- branch:.*$', lambda _: branch_line, text, count=1, flags=re.MULTILINE)
    else:
        text = text.rstrip('\n') + '\n' + branch_line + '\n'
    base_line = f'- base commit: {base_commit}'
    if re.search(r'^- base commit:.*$', text, flags=re.MULTILINE):
        return re.sub(r'^- base commit:.*$', lambda _: base_line, text, count=1, flags=re.MULTILINE)
    return re.sub(r'^- branch:.*$', lambda match: match.group(0) + '\n' + base_line, text, count=1, flags=re.MULTILINE)


def create(root, lane_name, task, base=None):
    root = Path(root).resolve()
    if not TASK_NAME.fullmatch(task):
        raise WorktreeError(f'task {task!r} is not a plain name [A-Za-z0-9][A-Za-z0-9._-]*')
    with workspace_registry.lock(f'lane-{lane_name}', 'worktree-new', 600, root):
        registry = workspace_registry.load(root)
        lane = registry.lane(lane_name)
        if lane.status != 'active':
            raise WorktreeError(f'lane {lane_name!r} is retired; no worktree is created for it')
        backend = registry.workspace['backend']
        canonical = root / backend['canonical_repo']
        branch = f'{lane_name}/{task}'
        base_commit = git_value(canonical, 'rev-parse', '--verify', f'{base or backend["integration_branch"]}^{{commit}}')
        leaf = root / 'work/leaves' / lane_name / task
        task_file = root / lane.folder / 'tasks' / f'{task}.md'
        if branch_exists(canonical, branch):
            raise WorktreeError(f'branch {branch!r} already exists; choose another task name')
        if leaf.exists():
            raise WorktreeError(f'path {leaf.relative_to(root)!s} already exists')
        leaf.parent.mkdir(parents=True, exist_ok=True)
        result = git(canonical, 'worktree', 'add', '-b', branch, str(leaf), base_commit)
        if result.returncode != 0:
            raise WorktreeError(f'git worktree add failed: {result.stderr.strip()}')
        if task_file.is_file():
            text = record_branch(task_file.read_text(), branch, base_commit)
        else:
            task_file.parent.mkdir(parents=True, exist_ok=True)
            text = record_branch(render_task(root, task), branch, base_commit)
        workspace_registry.atomic_write_text(task_file, text)
    refresh_index(root)
    print(f'created {leaf.relative_to(root)} on {branch} from {base_commit[:12]}')
    return 0


def refresh_index(root):
    try:
        document = worktree_index.scan(root, with_sizes=False)
        worktree_index.write(root, document)
    except Exception as error:  # the index is administrative; a failure never undoes the worktree
        print(f'warning: worktree index not refreshed: {error}', file=sys.stderr)


def main(argv=None):
    parser = argparse.ArgumentParser(description='Create a lane task worktree and its task file.')
    parser.add_argument('lane')
    parser.add_argument('task')
    parser.add_argument('--base', help='base ref (default: the integration branch)')
    arguments = parser.parse_args(argv)
    try:
        return create(default_root(), arguments.lane, arguments.task, arguments.base)
    except (WorktreeError, workspace_registry.RegistryError) as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
