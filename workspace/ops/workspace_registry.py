"""Load, validate and lock the workspace registry: work/WORKSPACE.json plus one LANE.json per lane.

  workspace_registry.py [--root W] validate   exit 1 with every problem when the registry is invalid
  workspace_registry.py [--root W] lock NAME --who X --timeout S -- <command...>
                                              run the command under tmp/locks/NAME.lock, the shell scripts' entry to it

Pure functions: the root is an argument (default: the parents of this file's directory). Locks are fcntl.flock
files under tmp/locks bearing the holder line.
"""
import argparse
import contextlib
import datetime
import fcntl
import json
import os
import re
import subprocess
import sys
import tempfile
import time
from pathlib import Path

SCHEMA_VERSION = 1
WHO = ('claude-opus', 'colead', 'sol', 'codex', 'deepseek', 'owner')
LANE_KINDS = ('roadmap', 'repair', 'asset', 'audit', 'custom')
LANE_STATUSES = ('active', 'retired')
NAME = re.compile(r'[a-z][a-z0-9-]*')
PREFIX = re.compile(r'[a-z]+')
DIGITS = re.compile(r'\d')
TAG = re.compile(r'(\d+)(?:-([a-z0-9]+(?:-[a-z0-9]+)*))?')
WORKSPACE_FILE = ('work', 'WORKSPACE.json')


class RegistryError(Exception):
    """A registry that cannot be trusted: every problem is in the message."""


class LockTimeout(RegistryError):
    """A lock stayed held past the timeout."""


def default_root():
    return Path(__file__).resolve().parents[1]


def root_of(root=None):
    return Path(root).resolve() if root is not None else default_root()


def workspace_path(root):
    return root.joinpath(*WORKSPACE_FILE)


def lane_path(root, folder):
    return root / folder / 'LANE.json'


def read_json(path):
    try:
        return json.loads(Path(path).read_text())
    except (OSError, ValueError):
        return None


def _atomic_write(path, text):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    descriptor, temporary = tempfile.mkstemp(dir=path.parent, prefix=path.name + '.', suffix='.tmp')
    try:
        with os.fdopen(descriptor, 'w') as handle:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, path)
    except BaseException:
        Path(temporary).unlink(missing_ok=True)
        raise
    return path


def atomic_write_text(path, text):
    return _atomic_write(path, text)


def atomic_write_json(path, data):
    return _atomic_write(path, json.dumps(data, indent=2, ensure_ascii=False) + '\n')


def atomic_symlink(link, target):
    """Point link at target; the old link keeps working until the replacement is complete."""
    link = Path(link)
    link.parent.mkdir(parents=True, exist_ok=True)
    temporary = link.parent / (link.name + '.tmp')
    temporary.unlink(missing_ok=True)
    os.symlink(target, temporary)
    os.replace(temporary, link)
    return link


@contextlib.contextmanager
def lock(name, who, timeout, root=None):
    """Hold tmp/locks/<name>.lock, writing '<who> <pid> <command> <utc>'; the file is cleared on release."""
    if not re.fullmatch(r'[A-Za-z0-9_.-]+', str(who)):
        raise RegistryError(f'lock refused: holder {who!r} must be one token [A-Za-z0-9_.-]+')
    directory = root_of(root) / 'tmp' / 'locks'
    directory.mkdir(parents=True, exist_ok=True)
    path = directory / f'{name}.lock'
    with open(path, 'a+', encoding='utf-8') as handle:
        deadline = time.monotonic() + timeout
        while True:
            try:
                fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    holder = read_holder(path) or 'unknown holder'
                    raise LockTimeout(f'lock {name} timed out after {timeout}s; held by {holder}; '
                                      f'if the holder is dead remove {path}')
                time.sleep(0.05)
        command = ' '.join(sys.argv)
        stamp = datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
        handle.seek(0)
        handle.truncate()
        handle.write(f'{who} {os.getpid()} {command} {stamp}\n')
        handle.flush()
        os.fsync(handle.fileno())
        try:
            yield path
        finally:
            handle.seek(0)
            handle.truncate()
            handle.flush()
            fcntl.flock(handle.fileno(), fcntl.LOCK_UN)


def read_holder(path):
    try:
        return Path(path).read_text().strip() or None
    except OSError:
        return None


class Series:
    def __init__(self, prefix, node, record, keep=5):
        self.prefix = prefix
        self.node = node
        self.record = record
        self.keep = keep

    def as_dict(self):
        return dict(prefix=self.prefix, node=self.node, record=self.record, keep=self.keep)

    def last_checkpoint(self, root):
        return (read_json(root / self.record) or {}).get('checkpoint_id')


class Lane:
    def __init__(self, name, kind, status, folder, extra_folders, series, history_nodes, leads, next_task):
        self.name = name
        self.kind = kind
        self.status = status
        self.folder = folder
        self.extra_folders = extra_folders
        self.series = series
        self.history_nodes = history_nodes
        self.leads = leads
        self.next_task = next_task

    def folders(self):
        return [self.folder, *self.extra_folders]

    def as_dict(self):
        return dict(schema_version=SCHEMA_VERSION, name=self.name, kind=self.kind, status=self.status,
                    extra_folders=self.extra_folders, series=[item.as_dict() for item in self.series],
                    history_nodes=self.history_nodes, leads=self.leads, next_task=self.next_task)


class Registry:
    def __init__(self, root, workspace, lanes):
        self.root = root
        self.workspace = workspace
        self.lanes = lanes
        self.by_name = {lane.name: lane for lane in lanes}

    def lane(self, name):
        try:
            return self.by_name[name]
        except KeyError:
            raise RegistryError(f'unknown lane {name!r}; lanes: {", ".join(sorted(self.by_name))}') from None

    def all_series(self):
        for lane in self.lanes:
            for series in lane.series:
                yield lane, series

    def resolve_tag(self, tag):
        """(lane, series) of the longest registered prefix that starts tag; a tag letter run that is not a
        registered prefix is refused."""
        matches = [(series.prefix, lane, series) for lane, series in self.all_series()
                   if tag.startswith(series.prefix) and DIGITS.match(tag[len(series.prefix):] or '')]
        if not matches:
            raise RegistryError(f'tag {tag!r} does not start with a registered prefix '
                                f'({", ".join(sorted({series.prefix for _, series in self.all_series()}))})')
        prefix, lane, series = max(matches, key=lambda item: len(item[0]))
        if not TAG.fullmatch(tag[len(prefix):]):
            raise RegistryError(f'tag {tag!r} after prefix {prefix!r} is not <digits>[-slug]')
        return lane, series

    def lane_map(self):
        """Legacy ops/state.py LANES shape {lane or alias: (node, folder)}, including the folder aliases
        asset-recovery and asset-experimental (R3-28)."""
        found = {}
        for lane in self.lanes:
            if lane.series:
                found[lane.name] = (lane.series[0].node, lane.folder)
            for folder in lane.folders():
                name = Path(folder).name
                alias = name.replace('_', '-')
                if alias == lane.name or alias in found:
                    continue
                node = lane.series[0].node if folder == lane.folder and lane.series else name.upper()
                found[alias] = (node, folder)
        return found

    def prefixes(self):
        return {series.prefix: lane.name for lane, series in self.all_series()}

    def lane_folders(self):
        return {lane.name: lane.folder for lane in self.lanes}


def _require(condition, problems, message):
    if not condition:
        problems.append(message)
    return condition


def _validate_workspace(workspace, problems):
    if workspace.get('schema_version') != SCHEMA_VERSION:
        problems.append(f'WORKSPACE.json: schema_version must be {SCHEMA_VERSION}')
    backend = workspace.get('backend') or {}
    for key in ('canonical_repo', 'integration_branch', 'integration_tree', 'link'):
        _require(isinstance(backend.get(key), str) and backend.get(key), problems, f'WORKSPACE.json backend.{key} is required')
    _require(isinstance(backend.get('historical_integration_refs', []), list), problems,
             'WORKSPACE.json backend.historical_integration_refs must be a list')
    roadmap = workspace.get('roadmap') or {}
    _require(NAME.fullmatch(str(roadmap.get('lane', ''))) is not None, problems, 'WORKSPACE.json roadmap.lane is not a lane name')
    _require(re.fullmatch(r'I\d+(_\d+)?', str(roadmap.get('phase', ''))) is not None, problems,
             'WORKSPACE.json roadmap.phase must match ^I\\d+(_\\d+)?$')
    _require(isinstance(roadmap.get('phase_folder'), str) and roadmap.get('phase_folder'), problems,
             'WORKSPACE.json roadmap.phase_folder is required')
    cluster = workspace.get('test_cluster') or {}
    _require(isinstance(cluster.get('dir'), str) and cluster.get('dir'), problems, 'WORKSPACE.json test_cluster.dir is required')
    _require(isinstance(cluster.get('port'), int), problems, 'WORKSPACE.json test_cluster.port must be an integer')
    _require(isinstance(workspace.get('budgets', {}), dict), problems, 'WORKSPACE.json budgets must be an object')
    _require(isinstance(workspace.get('protected_roots', []), list), problems, 'WORKSPACE.json protected_roots must be a list')
    _require(isinstance(workspace.get('large_files', []), list), problems, 'WORKSPACE.json large_files must be a list')
    _require(isinstance(workspace.get('layout', {}), dict), problems, 'WORKSPACE.json layout must be an object')
    entries = workspace.get('lanes', [])
    _require(all(isinstance(entry, dict) for entry in entries), problems, 'WORKSPACE.json lanes entries must be objects')
    for key in ('name', 'folder', 'status'):
        _require(all(isinstance(entry.get(key), str) for entry in entries if isinstance(entry, dict)),
                 problems, f'WORKSPACE.json lanes entries need {key}')


def _validate_lanes(root, workspace, lane_documents, problems, check_paths):
    names = set()
    prefixes = {}
    for name, document in lane_documents.items():
        if document is None:
            problems.append(f'LANE.json missing for lane {name!r}')
            continue
        if document.get('schema_version') != SCHEMA_VERSION:
            problems.append(f'{name}/LANE.json: schema_version must be {SCHEMA_VERSION}')
        if not NAME.fullmatch(str(document.get('name', ''))):
            problems.append(f'{name}/LANE.json: name is not [a-z][a-z0-9-]*')
        if document.get('name') != name:
            problems.append(f'{name}/LANE.json: name {document.get("name")!r} does not match its lane')
        if document.get('kind') not in LANE_KINDS:
            problems.append(f'{name}/LANE.json: kind must be one of {", ".join(LANE_KINDS)}')
        if document.get('status') not in LANE_STATUSES:
            problems.append(f'{name}/LANE.json: status must be one of {", ".join(LANE_STATUSES)}')
        extra = document.get('extra_folders', [])
        if not isinstance(extra, list):
            problems.append(f'{name}/LANE.json: extra_folders must be a list')
        for entry in document.get('leads', []):
            if entry.get('who') not in WHO:
                problems.append(f'{name}/LANE.json: lead {entry.get("who")!r} is not one of {", ".join(WHO)}')
        series = document.get('series') or []
        if not isinstance(series, list) or not series:
            problems.append(f'{name}/LANE.json: at least one series is required')
        for item in series:
            prefix = item.get('prefix', '')
            if not PREFIX.fullmatch(str(prefix)):
                problems.append(f'{name}/LANE.json: series prefix {prefix!r} is not [a-z]+')
                continue
            if prefix in prefixes:
                problems.append(f'prefix {prefix!r} is used by both {prefixes[prefix]!r} and {name!r}')
            prefixes[prefix] = name
            if not isinstance(item.get('node'), str) or not item.get('node'):
                problems.append(f'{name}/LANE.json: series {prefix!r} needs node')
            if not isinstance(item.get('record'), str) or not item.get('record'):
                problems.append(f'{name}/LANE.json: series {prefix!r} needs record')
            if not isinstance(item.get('keep', 5), int):
                problems.append(f'{name}/LANE.json: series {prefix!r} keep must be an integer')
        if not isinstance(document.get('history_nodes', []), list):
            problems.append(f'{name}/LANE.json: history_nodes must be a list')
        if not isinstance(document.get('next_task', 1), int):
            problems.append(f'{name}/LANE.json: next_task must be an integer')
        names.add(name)
        if check_paths and document.get('status') == 'active':
            for folder in [document.get('folder') or workspace.get('lanes_index', {}).get(name), *extra]:
                if not folder:
                    problems.append(f'{name}/LANE.json: no folder')
                    continue
                if not (root / folder).is_dir():
                    problems.append(f'active lane {name!r} folder {folder!r} does not exist')
    for entry in workspace.get('lanes', []):
        if entry.get('name') not in lane_documents:
            problems.append(f'WORKSPACE.json lists lane {entry.get("name")!r} without LANE.json')
        elif workspace.get('lanes_index') and entry.get('folder') != workspace['lanes_index'].get(entry.get('name')):
            problems.append(f'WORKSPACE.json lane {entry.get("name")!r} folder disagrees with lanes_index')
    if not check_paths:
        return
    backend = workspace.get('backend') or {}
    canonical = root / backend['canonical_repo'] if backend.get('canonical_repo') else None
    tree = root / backend['integration_tree'] if backend.get('integration_tree') else None
    if canonical and tree and canonical.is_dir() and tree.is_dir():
        if not (tree / '.git').exists():
            problems.append(f'integration_tree {backend["integration_tree"]!r} is not a worktree of canonical_repo')
        else:
            result = subprocess.run(['git', '-C', str(tree), 'rev-parse', '--abbrev-ref', 'HEAD'],
                                    capture_output=True, text=True)
            if result.returncode != 0 or result.stdout.strip() != backend.get('integration_branch'):
                problems.append(f'integration_tree {backend["integration_tree"]!r} is not on branch '
                                f'{backend.get("integration_branch")!r}')


def validate_registry(root, workspace, lane_documents, check_paths=True):
    problems = []
    _validate_workspace(workspace, problems)
    if not isinstance(workspace.get('lanes'), list):
        problems.append('WORKSPACE.json lanes must be a list')
    _validate_lanes(root, workspace, lane_documents, problems, check_paths)
    if problems:
        raise RegistryError('invalid workspace registry at ' + str(root) + ':\n  ' + '\n  '.join(problems))
    return True


def _lane_document(root, folder, name):
    loaded = read_json(lane_path(root, folder))
    if loaded is None:
        return None
    loaded.setdefault('name', name)
    loaded.setdefault('folder', folder)
    return loaded


def load(root=None, check_paths=True):
    root = root_of(root)
    workspace = read_json(workspace_path(root))
    if workspace is None:
        raise RegistryError(f'no readable {workspace_path(root)}')
    documents = {}
    for entry in workspace.get('lanes', []):
        name = entry.get('name')
        folder = entry.get('folder') or workspace.get('lanes_index', {}).get(name)
        documents[name] = _lane_document(root, folder, name) if folder else None
    validate_registry(root, workspace, documents, check_paths=check_paths)
    lanes = []
    for name, document in documents.items():
        series = [Series(item['prefix'], item['node'], item['record'], item.get('keep', 5))
                  for item in document.get('series', [])]
        folder = document.get('folder') or next(entry.get('folder') for entry in workspace['lanes'] if entry.get('name') == name)
        lanes.append(Lane(name, document.get('kind'), document.get('status'), folder,
                          list(document.get('extra_folders', [])), series,
                          list(document.get('history_nodes', [])), list(document.get('leads', [])),
                          document.get('next_task', 1)))
    return Registry(root, workspace, lanes)


def lane_documents_for(lane_specs):
    """LANE.json documents for the seeder, before they exist on disk."""
    documents = {}
    for spec in lane_specs:
        documents[spec['name']] = dict(schema_version=SCHEMA_VERSION, name=spec['name'], kind=spec['kind'],
                                       status=spec.get('status', 'active'),
                                       extra_folders=list(spec.get('extra_folders', [])),
                                       series=[dict(series) for series in spec['series']],
                                       history_nodes=list(spec.get('history_nodes', [])),
                                       leads=list(spec.get('leads', [])), next_task=spec.get('next_task', 1))
    return documents


def run_under_lock(root, name, who, timeout, command):
    """Run command while holding tmp/locks/<name>.lock; the child's exit status, or 1 when the lock times out."""
    if not command:
        print('lock refused: no command to run', file=sys.stderr)
        return 2
    try:
        with lock(name, who, timeout, root):
            return subprocess.call(command)
    except LockTimeout as error:
        print(str(error), file=sys.stderr)
        return 1


def main(argv=None):
    parser = argparse.ArgumentParser(description='Validate work/WORKSPACE.json and every lane LANE.json, or run a '
                                                 'command under a workspace lock.')
    parser.add_argument('--root', help='workspace root (default: parents of this file)')
    commands = parser.add_subparsers(dest='command')
    commands.add_parser('validate', help='exit 1 with every problem when the registry is invalid')
    lock_parser = commands.add_parser('lock', help='run a command while holding a workspace lock')
    lock_parser.add_argument('lock_name', help='lock name, e.g. integration, workspace, lane-main')
    lock_parser.add_argument('--who', required=True, help='holder token written into the lock file')
    lock_parser.add_argument('--timeout', type=float, default=120, help='seconds to wait for the lock (default 120)')
    lock_parser.add_argument('run_command', nargs='*', help='command and arguments, after --')
    arguments = parser.parse_args(argv)
    root = root_of(arguments.root)
    if arguments.command == 'lock':
        return run_under_lock(root, arguments.lock_name, arguments.who, arguments.timeout, arguments.run_command)
    try:
        registry = load(root)
    except RegistryError as error:
        print(str(error), file=sys.stderr)
        return 1
    print(f'registry OK: {len(registry.lanes)} lanes, {len(list(registry.all_series()))} series at {root}')
    return 0


if __name__ == '__main__':
    sys.exit(main())
