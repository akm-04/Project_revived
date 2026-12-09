"""Lanes, their leads, the integration tree, workspace settings and every lane's task queue.

  lane.py list
  lane.py new <name> --kind K --prefix P [--prefix P ...] --by WHO
  lane.py retire <name>
  lane.py lead <lane> --as WHO [--drop]
  lane.py phase <PHASE> --inputs DIR [--override REASON] [--by WHO]
  lane.py integration --branch B --tree T
  lane.py workspace set KEY JSON
  lane.py task add <lane> "text" [--from LQ-nn]
  lane.py task take <lane> T0042 --as WHO
  lane.py task note <lane> T0042 "text" [--branch B]
  lane.py task done|drop <lane> T0042 "why"
  lane.py task compact <lane>
  lane.py task list <lane> [--all]

Only lane.py edits QUEUE.md and QUEUE_DONE.md; rows never reorder. Every write command takes the workspace or
lane lock and ends with ops/workspace_sync.py --ensure. Task ids are T0001-style and never reused.
"""
import argparse
import contextlib
import datetime
import json
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path
from typing import NoReturn

sys.path.insert(0, str(Path(__file__).resolve().parent))
import state
import workspace_registry
import workspace_sync

W = Path(__file__).resolve().parents[1]
TASK_ID = re.compile(r'T(\d+)')
TASK_TEMPLATE = 'ops/templates/task.md'
LANE_TEMPLATE = 'ops/templates/lane'
PHASE_TEMPLATE = 'ops/templates/phase'
PHASE = re.compile(r'I\d+(_\d+)?')
PHASE_KINDS = ('phase', 'phase_or_subphase')
PHASE_INPUTS = ('STAGES.json', 'FRONTIER.json')
PHASE_INHERITED_INPUTS = ('CONTRACT_SCOPE.json', 'ROADMAP_RULES.json')
CLOSED_PREFIX = 'CLOSED'
SKELETON_FILES = ('START_HERE.md', 'QUEUE.md', 'QUEUE_DONE.md', 'MERGES.md', 'HANDOFF.md')
QUEUE_HEADER = '| id | status | task | branch | created | notes |'
QUEUE_RULE = '|---|---|---|---|---|---|'
OPEN_STATUSES = ('OPEN', 'IN-PROGRESS')
CLOSED_STATUSES = ('DONE', 'DROPPED')
WORKSPACE_SETTINGS = ('test_cluster', 'budgets', 'protected_roots', 'large_files', 'space')
SPACE_PRUNE_RULES = ('report', 'go-cache', 'stale-files', 'test-clones')
RESERVED_LANE_NAMES = ('ops', 'layout', 'work', 'workspace_tools')
LEGACY_SERIES = {'asset-recovery': ('asset', 'ar'), 'asset-experimental': ('asset', 'x'), 'audit': ('audit', 'a')}


class Refusal(Exception):
    """A one-line refusal: nothing was written."""


def refuse(message) -> NoReturn:
    raise Refusal(message)


def now():
    return datetime.datetime.now(datetime.timezone.utc)


def today():
    return now().strftime('%Y-%m-%d')


def stamp():
    return now().strftime('%Y-%m-%dT%H:%M:%SZ')


def relative(path):
    path = Path(path).resolve()
    return str(path.relative_to(W)) if path.is_relative_to(W.resolve()) else str(path)


def load_registry():
    try:
        return workspace_registry.load(W)
    except workspace_registry.RegistryError as error:
        refuse(str(error))


def holder(arguments):
    return getattr(arguments, 'by', None) or getattr(arguments, 'as_who', None) or 'lane.py'


@contextlib.contextmanager
def held(names, who, timeout=600):
    with contextlib.ExitStack() as stack:
        for name in names:
            stack.enter_context(workspace_registry.lock(name, who, timeout, W))
        yield


def ensure():
    workspace_sync.ensure()


def queue_rows(path):
    """The six cells of every data row, in file order (header and separator skipped)."""
    if not path.is_file():
        return []
    rows = []
    for line in path.read_text().splitlines():
        if not line.startswith('|'):
            continue
        cells = [cell.strip() for cell in line.strip().strip('|').split('|')]
        if len(cells) != 6 or cells[0] == 'id' or set(cells[0]) <= set('-:'):
            continue
        rows.append(cells)
    return rows


def row_line(cells):
    return '| ' + ' | '.join(cells) + ' |'


def replace_row(path, task_id, cells):
    lines = path.read_text().splitlines()
    for index, line in enumerate(lines):
        parsed = [cell.strip() for cell in line.strip().strip('|').split('|')] if line.startswith('|') else []
        if len(parsed) == 6 and parsed[0] == task_id:
            lines[index] = row_line(cells)
            workspace_registry.atomic_write_text(path, '\n'.join(lines) + '\n')
            return
    refuse(f'task {task_id} is not in {relative(path)}')


def append_row(path, cells):
    append_rows(path, [cells])


def append_rows(path, rows):
    lines = path.read_text().splitlines()
    last = max((index for index, line in enumerate(lines) if line.startswith('|')), default=None)
    if last is None:
        refuse(f'{relative(path)} has no queue table')
    lines[last + 1:last + 1] = [row_line(cells) for cells in rows]
    workspace_registry.atomic_write_text(path, '\n'.join(lines) + '\n')


def find_row(path, task_id):
    for cells in queue_rows(path):
        if cells[0] == task_id:
            return cells
    return None


def require_row(path, task_id):
    cells = find_row(path, task_id)
    if cells is None:
        refuse(f'task {task_id} not found in {relative(path)}')
    return cells


def highest_task(folder):
    highest = 0
    for name in ('QUEUE.md', 'QUEUE_DONE.md'):
        for cells in queue_rows(folder / name):
            match = TASK_ID.fullmatch(cells[0])
            if match:
                highest = max(highest, int(match.group(1)))
    for path in (folder / 'tasks').glob('T*.md'):
        match = TASK_ID.fullmatch(path.stem)
        if match:
            highest = max(highest, int(match.group(1)))
    return highest


def write_lane(lane):
    workspace_registry.atomic_write_json(W / lane.folder / 'LANE.json', lane.as_dict())


def open_tasks(folder):
    return [row for row in queue_rows(folder / 'QUEUE.md') if row[1] in OPEN_STATUSES]


def command_list(arguments):
    registry = load_registry()
    for lane in registry.lanes:
        series = ', '.join(f"{item.prefix} {item.last_checkpoint(W) or 'none'}" for item in lane.series)
        leads = ', '.join(entry.get('who', '?') for entry in lane.leads) or 'none'
        tasks = ', '.join(row[0] for row in open_tasks(W / lane.folder)) or 'none'
        print(f"{lane.name}\t{lane.folder}\t{lane.kind}\t{lane.status}\tseries: {series}\tleads: {leads}\topen: {tasks}")
    return 0


def series_for_new(name, prefixes):
    node = name.upper().replace('-', '_')
    series = []
    for index, prefix in enumerate(prefixes):
        item_node = node if index == 0 else f'{node}_{prefix.upper()}'
        series.append(dict(prefix=prefix, node=item_node, record=f'work/LATEST_{item_node}_CHECKPOINT.json', keep=5))
    return series


def command_new(arguments):
    registry = load_registry()
    name = arguments.name
    if workspace_registry.NAME.fullmatch(name) is None:
        refuse(f'name {name!r} must match [a-z][a-z0-9-]*')
    if name in registry.by_name:
        refuse(f'lane {name!r} already exists')
    if name in RESERVED_LANE_NAMES:
        refuse(f'lane name {name!r} is reserved for the workspace root folder of that name')
    if arguments.by not in workspace_registry.WHO:
        refuse(f'--by must be one of {", ".join(workspace_registry.WHO)}')
    if arguments.kind not in workspace_registry.LANE_KINDS:
        refuse(f'--kind must be one of {", ".join(workspace_registry.LANE_KINDS)}')
    prefixes = list(arguments.prefix)
    for prefix in prefixes:
        if workspace_registry.PREFIX.fullmatch(prefix) is None:
            refuse(f'prefix {prefix!r} must match [a-z]+')
        if prefix in registry.prefixes():
            refuse(f'prefix {prefix!r} is already used by lane {registry.prefixes()[prefix]!r}')
    if len(set(prefixes)) != len(prefixes):
        refuse('--prefix must be distinct')
    folder = f'work/lanes/{name}'
    if (W / folder).exists():
        refuse(f'folder {folder} already exists')
    for filename in SKELETON_FILES:
        if not (W / LANE_TEMPLATE / filename).is_file():
            refuse(f'lanes template {LANE_TEMPLATE}/{filename} is missing')
    series = series_for_new(name, prefixes)
    document = dict(schema_version=workspace_registry.SCHEMA_VERSION, name=name, kind=arguments.kind,
                    status='active', extra_folders=[], series=series, history_nodes=[],
                    leads=[dict(who=arguments.by, since=stamp())], next_task=1)
    with held([f'lane-{name}'], holder(arguments)):
        with held(['workspace'], holder(arguments)):
            for filename in SKELETON_FILES:
                source = W / LANE_TEMPLATE / filename
                if not source.is_file():
                    refuse(f'lanes template {relative(source)} is missing')
                destination = W / folder / filename
                if not destination.exists():
                    workspace_registry.atomic_write_text(destination, source.read_text())
            workspace_registry.atomic_write_text(W / folder / 'tasks/.keep', '')
            workspace_registry.atomic_write_json(W / folder / 'LANE.json', document)
            workspace = workspace_registry.read_json(workspace_registry.workspace_path(W))
            workspace.setdefault('lanes', []).append(dict(name=name, folder=folder, status='active'))
            workspace_registry.atomic_write_json(workspace_registry.workspace_path(W), workspace)
        ensure()
    print(f'created lane {name} at {folder} (series {", ".join(item["prefix"] for item in series)})')
    return 0


def command_retire(arguments):
    registry = load_registry()
    lane = registry.lane(arguments.name)
    if lane.kind == 'roadmap' or lane.name == registry.workspace['roadmap']['lane']:
        refuse(f'lane {lane.name!r} is the roadmap lane and cannot be retired')
    open_rows = open_tasks(W / lane.folder)
    if open_rows:
        refuse(f'lane {lane.name!r} has open tasks: {", ".join(row[0] for row in open_rows)}')
    try:
        lock = workspace_registry.lock(f'lane-{lane.name}', holder(arguments), 0, W)
        with lock:
            with workspace_registry.lock('workspace', holder(arguments), 600, W):
                lane.status = 'retired'
                write_lane(lane)
                workspace = workspace_registry.read_json(workspace_registry.workspace_path(W))
                for entry in workspace.get('lanes', []):
                    if entry.get('name') == lane.name:
                        entry['status'] = 'retired'
                workspace_registry.atomic_write_json(workspace_registry.workspace_path(W), workspace)
            ensure()
    except workspace_registry.LockTimeout as error:
        refuse(str(error))
    print(f'retired lane {lane.name}')
    return 0


def command_lead(arguments):
    registry = load_registry()
    lane = registry.lane(arguments.lane)
    if arguments.as_who not in workspace_registry.WHO:
        refuse(f'--as must be one of {", ".join(workspace_registry.WHO)}')
    with held([f'lane-{lane.name}'], holder(arguments)):
        if arguments.drop:
            remaining = [entry for entry in lane.leads if entry.get('who') != arguments.as_who]
            if len(remaining) == len(lane.leads):
                refuse(f'{arguments.as_who} is not a lead of lane {lane.name!r}')
            lane.leads = remaining
        elif any(entry.get('who') == arguments.as_who for entry in lane.leads):
            refuse(f'{arguments.as_who} is already a lead of lane {lane.name!r}')
        else:
            lane.leads = [*lane.leads, dict(who=arguments.as_who, since=stamp())]
        write_lane(lane)
        ensure()
    print(('removed ' if arguments.drop else 'added ') + f'lead {arguments.as_who} of lane {lane.name}')
    return 0


def sealed_authority_root():
    """(generation, folder) of the newest finished seal, or a refusal."""
    try:
        generation, _ = state.sealed_authority()
    except SystemExit as error:
        refuse(str(error))
    return generation, state.W / f'work/authority_p{generation}'


def roadmap_nodes(authority):
    nodes = {}
    for path in sorted((authority / 'hot/records/roadmap').glob('*.json')):
        document = workspace_registry.read_json(path) or {}
        for identifier, node in (document.get('nodes') or {}).items():
            if isinstance(node, dict):
                nodes[identifier] = node
    return nodes


def is_closed(node):
    return str((node or {}).get('status') or '').startswith(CLOSED_PREFIX)


def unclosed_dependencies(nodes, record):
    return [name for name in record.get('depends_on') or [] if not is_closed(nodes.get(name))]


def stage_input_problems(stages, frontier):
    if not isinstance(stages, dict) or not stages:
        return ['STAGES.json must be a non-empty object of stage records']
    problems = []
    for name, record in stages.items():
        if not isinstance(record, dict):
            problems.append(f'STAGES.json stage {name!r} must be an object')
            continue
        if not isinstance(record.get('status'), str) or not record['status']:
            problems.append(f'STAGES.json stage {name!r} needs a status')
        depends_on = record.get('depends_on', [])
        if not isinstance(depends_on, list) or not all(isinstance(item, str) for item in depends_on):
            problems.append(f'STAGES.json stage {name!r} depends_on must be a list of node ids')
    if not isinstance(frontier, dict):
        return problems + ['FRONTIER.json must be an object']
    if not isinstance(frontier.get('stage'), str) or not frontier['stage']:
        return problems + ['FRONTIER.json needs a stage']
    if frontier['stage'] not in stages:
        problems.append(f'FRONTIER.json stage {frontier["stage"]!r} is not in STAGES.json')
    return problems


def roadmap_input_problems(stages, phase, nodes):
    problems = []
    for name, record in stages.items():
        node = nodes.get(name)
        if node is None:
            problems.append(f'stage {name!r} is not a node in the sealed roadmap')
            continue
        belongs = name == phase or name.startswith(phase) or node.get('parent') == phase
        if not belongs:
            problems.append(f'stage {name!r} does not belong to phase {phase}')
        declared = sorted(record.get('depends_on') or [])
        sealed = sorted(node.get('depends_on') or [])
        if declared != sealed:
            problems.append(f'stage {name!r} depends_on {declared} differs from the sealed roadmap {sealed}')
    return problems


def phase_leader(lane, requested):
    if requested is not None:
        if requested not in workspace_registry.WHO:
            refuse(f'--by must be one of {", ".join(workspace_registry.WHO)}')
        return requested
    leads = [entry.get('who') for entry in lane.leads]
    if len(leads) == 1:
        return leads[0]
    refuse(f'--by is required: the roadmap lane {lane.name!r} has {len(leads)} leads')


def copy_into(destination, source):
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(source, destination)


def seed_phase_folder(phase, folder, inputs_directory, frontier, inherited_inputs):
    destination = W / folder
    destination.mkdir(parents=True)
    template = W / PHASE_TEMPLATE / 'START_HERE.md'
    workspace_registry.atomic_write_text(destination / 'START_HERE.md', template.read_text().replace('<PHASE>', phase))
    workspace_registry.atomic_write_text(destination / 'research/.keep', '')
    inputs = destination / 'passmap/inputs'
    inputs.mkdir(parents=True)
    for name in PHASE_INPUTS:
        copy_into(inputs / name, Path(inputs_directory) / name)
    workspace_registry.atomic_write_json(inputs / 'CONTRACTS.json', {'contracts': []})
    for name in PHASE_INHERITED_INPUTS:
        copy_into(inputs / name, inherited_inputs / name)
    workspace_registry.atomic_write_text(destination / 'DECISIONS.md', f'# {phase} decisions\n')
    (destination / 'stages' / frontier['stage'] / 'contracts').mkdir(parents=True)


def open_stage_registry(stage):
    tool = W / 'ops/contract_registry.py'
    if not tool.is_file():
        refuse(f'{relative(tool)} is missing')
    result = subprocess.run([sys.executable, '-B', str(tool), 'open', stage], cwd=str(W),
                            capture_output=True, text=True)
    if result.returncode != 0:
        refuse(f'contract_registry open {stage} failed: {(result.stderr or result.stdout).strip()}')
    print(result.stdout.strip())


def command_phase(arguments):
    phase = arguments.phase
    if PHASE.fullmatch(phase) is None:
        refuse(f'phase {phase!r} must match ^I\\d+(_\\d+)?$; a stage name is not a phase')
    registry = load_registry()
    roadmap_lane = registry.lane(registry.workspace['roadmap']['lane'])
    _, authority = sealed_authority_root()
    nodes = roadmap_nodes(authority)
    record = nodes.get(phase)
    if record is None or record.get('kind') not in PHASE_KINDS:
        refuse(f'{phase} is not a roadmap phase record in the sealed authority')
    unclosed = unclosed_dependencies(nodes, record)
    if unclosed and arguments.override is None:
        refuse(f'{phase} depends on {", ".join(unclosed)}, which the sealed authority does not show as CLOSED; '
               'pass --override "<reason>" to switch anyway')
    inputs_directory = Path(arguments.inputs)
    inputs_directory = inputs_directory if inputs_directory.is_absolute() else W / inputs_directory
    stages = workspace_registry.read_json(inputs_directory / 'STAGES.json')
    frontier = workspace_registry.read_json(inputs_directory / 'FRONTIER.json')
    problems = stage_input_problems(stages, frontier)
    if not problems:
        problems = roadmap_input_problems(stages, phase, nodes)
    if problems:
        refuse(f'{arguments.inputs} is not a valid phase input: ' + '; '.join(problems))
    inherited_inputs = W / registry.workspace['roadmap']['phase_folder'] / 'passmap/inputs'
    missing = [name for name in PHASE_INHERITED_INPUTS if not (inherited_inputs / name).is_file()]
    if missing:
        refuse(f'{relative(inherited_inputs)} is missing {", ".join(missing)}')
    if not (W / PHASE_TEMPLATE / 'START_HERE.md').is_file():
        refuse(f'phase template {PHASE_TEMPLATE}/START_HERE.md is missing')
    folder = f'work/{phase.lower()}'
    who = phase_leader(roadmap_lane, arguments.by)
    if unclosed:
        print(f'OVERRIDE {phase}: {", ".join(unclosed)} not CLOSED ({arguments.override}); '
              'the lead must log this in work/RULINGS.md')
    failure = False
    snapshot = None
    try:
        with held(['integration'], who, 120):
            with held([f'lane-{roadmap_lane.name}'], who):
                try:
                    with held(['workspace'], who):
                        if (W / folder).exists():
                            refuse(f'folder {folder} already exists')
                        registry = load_registry()
                        roadmap_lane = registry.lane(registry.workspace['roadmap']['lane'])
                        workspace_path = workspace_registry.workspace_path(W)
                        lane_path = W / roadmap_lane.folder / 'LANE.json'
                        snapshot = (workspace_path, workspace_path.read_text(), lane_path, lane_path.read_text())
                        seed_phase_folder(phase, folder, inputs_directory, frontier, inherited_inputs)
                        registry.workspace['roadmap']['phase'] = phase
                        registry.workspace['roadmap']['phase_folder'] = folder
                        workspace_registry.atomic_write_json(workspace_path, registry.workspace)
                        old_node = roadmap_lane.series[0].node
                        roadmap_lane.series[0].node = phase
                        roadmap_lane.series[0].record = f'work/LATEST_{phase}_CHECKPOINT.json'
                        if old_node not in roadmap_lane.history_nodes:
                            roadmap_lane.history_nodes.append(old_node)
                        write_lane(roadmap_lane)
                        open_stage_registry(frontier['stage'])
                    ensure()
                except BaseException:
                    if snapshot is not None:
                        workspace_path, workspace_before, lane_path, lane_before = snapshot
                        shutil.rmtree(W / folder, ignore_errors=True)
                        workspace_registry.atomic_write_text(workspace_path, workspace_before)
                        workspace_registry.atomic_write_text(lane_path, lane_before)
                        failure = True
                    raise
    finally:
        if failure:
            with contextlib.suppress(Exception):
                ensure()
    print(f'phase {phase} at {folder}; stage {frontier["stage"]}; inputs copied and the stage registry opened')
    return 0


def worktree_branch(tree):
    result = subprocess.run(['git', '-C', str(tree), 'rev-parse', '--abbrev-ref', 'HEAD'],
                            capture_output=True, text=True)
    return result.stdout.strip() if result.returncode == 0 else None


def canonical_worktrees(canonical):
    result = subprocess.run(['git', '-C', str(canonical), 'worktree', 'list', '--porcelain'],
                            capture_output=True, text=True)
    if result.returncode != 0:
        return set()
    return {line[len('worktree '):] for line in result.stdout.splitlines() if line.startswith('worktree ')}


def rewrite_stage_registries(phase_folder, tree):
    """Record the integration worktree in every stage registry through contract_registry.set_integration (1.1)."""
    registries = sorted((W / phase_folder / 'stages').glob('*/REGISTRY/registry.json'))
    if not registries:
        return []
    try:
        import contract_registry
        set_integration = contract_registry.set_integration
    except (ImportError, AttributeError) as error:
        refuse(f'stage registry integration rewrite is unavailable: {error}')
    for path in registries:
        set_integration(path.parent, tree)
    return registries


def snapshot_stage_registries(phase_folder):
    snapshot = {}
    for path in (W / phase_folder / 'stages').glob('*/REGISTRY/registry.json'):
        for name in ('registry.json', 'history.jsonl'):
            side = path.parent / name
            snapshot[side] = side.read_text() if side.is_file() else None
    return snapshot


def restore_stage_registries(snapshot):
    for path, before in snapshot.items():
        if before is None:
            path.unlink(missing_ok=True)
        else:
            workspace_registry.atomic_write_text(path, before)


def restore_link(link, before):
    if before is None:
        link.unlink(missing_ok=True)
        return
    workspace_registry.atomic_symlink(link, before)


def command_integration(arguments):
    registry = load_registry()
    canonical = (W / registry.workspace['backend']['canonical_repo']).resolve()
    if not canonical.is_dir():
        refuse(f'canonical repository {relative(canonical)} is missing')
    tree = Path(arguments.tree)
    tree = (tree if tree.is_absolute() else W / tree).resolve()
    if tree == canonical:
        refuse(f'{relative(tree)} is the canonical checkout; the integration tree is a worktree of it')
    if not (tree / '.git').exists():
        refuse(f'{tree} is not a git worktree')
    registered = {Path(item).resolve() for item in canonical_worktrees(canonical)}
    if tree not in registered:
        refuse(f'{tree} is not a worktree of {relative(canonical)}')
    sealed_branch = state.facts()['sealed_backend']['branch']
    if arguments.branch == sealed_branch:
        refuse(f'branch {arguments.branch!r} is the sealed branch; the integration branch carries new work')
    actual = worktree_branch(tree)
    if actual != arguments.branch:
        refuse(f'{tree} is on branch {actual!r}, not {arguments.branch!r}')
    with held(['integration'], holder(arguments), 120):
        with held(['workspace'], holder(arguments)):
            registry = load_registry()
            if worktree_branch(tree) != arguments.branch:
                refuse(f'{tree} is no longer on branch {arguments.branch!r}')
            backend = registry.workspace['backend']
            phase_folder = registry.workspace['roadmap']['phase_folder']
            workspace_path = workspace_registry.workspace_path(W)
            workspace_before = workspace_path.read_text()
            link = W / backend['link']
            link_before = os.readlink(link) if link.is_symlink() else None
            registries_before = snapshot_stage_registries(phase_folder)
            try:
                rewrite_stage_registries(phase_folder, tree)
                backend['integration_branch'] = arguments.branch
                backend['integration_tree'] = relative(tree)
                workspace_registry.atomic_write_json(workspace_path, registry.workspace)
                workspace_registry.atomic_symlink(link, os.path.relpath(tree, link.parent))
            except BaseException:
                workspace_registry.atomic_write_text(workspace_path, workspace_before)
                restore_link(link, link_before)
                restore_stage_registries(registries_before)
                raise
        ensure()
    print(f'integration {relative(tree)} on {arguments.branch}; {backend["link"]} relinked')
    return 0


def validate_setting(key, value):
    if key == 'test_cluster':
        if not isinstance(value, dict) or not isinstance(value.get('dir'), str) or not isinstance(value.get('port'), int):
            refuse('test_cluster must be {"dir": string, "port": integer}')
        return
    if key == 'budgets':
        if not isinstance(value, dict):
            refuse('budgets must be a JSON object')
        return
    if key in ('protected_roots', 'large_files'):
        if not isinstance(value, list):
            refuse(f'{key} must be a JSON array')
        return
    if key == 'space':
        roots = value.get('roots') if isinstance(value, dict) else None
        if not isinstance(roots, list) or not isinstance(value.get('scan', []), list):
            refuse('space must be {"roots": [...], "scan": [...]} (workspace_gc.py watch)')
        for entry in roots:
            if not isinstance(entry, dict) or not isinstance(entry.get('path'), str) \
                    or entry.get('prune', 'report') not in SPACE_PRUNE_RULES:
                refuse(f'space root needs a path and a prune rule in {", ".join(SPACE_PRUNE_RULES)}: {entry!r}')
        return
    refuse(f'workspace set key must be one of {", ".join(WORKSPACE_SETTINGS)}')


def command_workspace_set(arguments):
    key = arguments.key
    if key not in WORKSPACE_SETTINGS:
        refuse(f'workspace set key must be one of {", ".join(WORKSPACE_SETTINGS)}')
    try:
        value = json.loads(arguments.json)
    except ValueError as error:
        refuse(f'workspace set value is not JSON: {error}')
    validate_setting(key, value)
    with held(['workspace'], holder(arguments)):
        registry = load_registry()
        registry.workspace[key] = value
        workspace_registry.atomic_write_json(workspace_registry.workspace_path(W), registry.workspace)
    ensure()
    print(f'workspace {key} set')
    return 0


def task_folder(arguments):
    registry = load_registry()
    return registry.lane(arguments.lane)


def one_cell(value, name):
    if '|' in value:
        refuse(f'{name} may not contain "|"')
    if '\n' in value:
        refuse(f'{name} must be one line')


def command_task_add(arguments):
    lane = task_folder(arguments)
    one_cell(arguments.text, 'task text')
    if arguments.source_id is not None:
        one_cell(arguments.source_id, '--from')
    folder = W / lane.folder
    with held([f'lane-{lane.name}'], holder(arguments)):
        number = max(lane.next_task, highest_task(folder) + 1)
        task_id = f'T{number:04d}'
        notes = f'from {arguments.source_id}' if arguments.source_id else '-'
        append_row(folder / 'QUEUE.md', [task_id, 'OPEN', arguments.text, '-', today(), notes])
        lane.next_task = number + 1
        write_lane(lane)
        ensure()
    print(task_id)
    return 0


def command_task_take(arguments):
    lane = task_folder(arguments)
    if arguments.as_who not in workspace_registry.WHO:
        refuse(f'--as must be one of {", ".join(workspace_registry.WHO)}')
    folder = W / lane.folder
    with held([f'lane-{lane.name}'], holder(arguments)):
        cells = require_row(folder / 'QUEUE.md', arguments.task)
        if cells[1] in CLOSED_STATUSES:
            refuse(f'task {arguments.task} is already {cells[1]}')
        cells[1] = 'IN-PROGRESS'
        replace_row(folder / 'QUEUE.md', arguments.task, cells)
        ensure()
    print(f'{arguments.task} IN-PROGRESS for {arguments.as_who}')
    return 0


def branch_head(branch):
    registry = load_registry()
    canonical = W / registry.workspace['backend']['canonical_repo']
    result = subprocess.run(['git', '-C', str(canonical), 'rev-parse', branch], capture_output=True, text=True)
    if result.returncode != 0:
        refuse(f'branch {branch!r} does not resolve in {relative(canonical)}')
    return result.stdout.strip()


def command_task_note(arguments):
    lane = task_folder(arguments)
    folder = W / lane.folder
    with held([f'lane-{lane.name}'], holder(arguments)):
        require_row(folder / 'QUEUE.md', arguments.task)
        note = f'- {today()}: {arguments.text}'
        if arguments.branch:
            note += f' (branch {arguments.branch} @ {branch_head(arguments.branch)})'
        path = folder / 'tasks' / f'{arguments.task}.md'
        path.parent.mkdir(parents=True, exist_ok=True)
        if not path.is_file():
            workspace_registry.atomic_write_text(path, f'# {arguments.task}\n\n- brief:\n- worker:\n- branch:\n- report:\n- verdict:\n')
        workspace_registry.atomic_write_text(path, path.read_text().rstrip('\n') + '\n' + note + '\n')
        ensure()
    print(f'noted {arguments.task}')
    return 0


def command_task_close(arguments):
    lane = task_folder(arguments)
    one_cell(arguments.why, 'the reason')
    folder = W / lane.folder
    status = 'DONE' if arguments.task_command == 'done' else 'DROPPED'
    with held([f'lane-{lane.name}'], holder(arguments)):
        cells = require_row(folder / 'QUEUE.md', arguments.task)
        if cells[1] in CLOSED_STATUSES:
            refuse(f'task {arguments.task} is already {cells[1]}')
        cells[1] = status
        cells[5] = arguments.why if cells[5] in ('', '-') else f'{cells[5]}; {arguments.why}'
        replace_row(folder / 'QUEUE.md', arguments.task, cells)
        ensure()
    print(f'{arguments.task} {status}')
    return 0


def command_task_compact(arguments):
    lane = task_folder(arguments)
    folder = W / lane.folder
    queue, done = folder / 'QUEUE.md', folder / 'QUEUE_DONE.md'
    with held([f'lane-{lane.name}'], holder(arguments)):
        if not queue.is_file() or not done.is_file():
            refuse(f'lane {lane.name!r} has no QUEUE.md/QUEUE_DONE.md')
        moving = [row for row in queue_rows(queue) if row[1] in CLOSED_STATUSES]
        if not moving:
            print('nothing to compact')
            ensure()
            return 0
        moving_ids = {row[0] for row in moving}
        kept = [line for line in queue.read_text().splitlines()
                if not (line.startswith('|') and line.strip().strip('|').split('|')[0].strip() in moving_ids)]
        append_rows(done, moving)
        workspace_registry.atomic_write_text(queue, '\n'.join(kept) + '\n')
        ensure()
    print(f'moved {len(moving)} task(s) to QUEUE_DONE.md')
    return 0


def command_task_list(arguments):
    registry = load_registry()
    lane = registry.lane(arguments.lane)
    folder = W / lane.folder
    rows = queue_rows(folder / 'QUEUE.md')
    if not arguments.all:
        rows = [row for row in rows if row[1] in OPEN_STATUSES]
    for cells in rows:
        print(row_line(cells))
    if arguments.all:
        for cells in queue_rows(folder / 'QUEUE_DONE.md'):
            print(row_line(cells))
    return 0


def build_parser():
    parser = argparse.ArgumentParser(description='Lanes, leads, integration, workspace settings and task queues.')
    commands = parser.add_subparsers(dest='command', required=True)
    commands.add_parser('list', help='lanes, series, leads, last checkpoints, open tasks')
    creating = commands.add_parser('new', help='create a lane from the template')
    creating.add_argument('name')
    creating.add_argument('--kind', required=True, choices=workspace_registry.LANE_KINDS)
    creating.add_argument('--prefix', action='append', required=True)
    creating.add_argument('--by', help='the first lead (one of ' + ', '.join(workspace_registry.WHO) + ')')
    retiring = commands.add_parser('retire', help='retire a non-roadmap lane with no open tasks')
    retiring.add_argument('name')
    leading = commands.add_parser('lead', help='add or drop a lead')
    leading.add_argument('lane')
    leading.add_argument('--as', dest='as_who', required=True)
    leading.add_argument('--drop', action='store_true')
    phasing = commands.add_parser('phase', help='switch the roadmap phase from lead-authored inputs')
    phasing.add_argument('phase')
    phasing.add_argument('--inputs', required=True, help='directory holding the lead-authored STAGES.json and FRONTIER.json')
    phasing.add_argument('--override', help='switch although a dependency is not CLOSED; the reason is logged in RULINGS.md')
    phasing.add_argument('--by', help='the lead doing the switch (one of ' + ', '.join(workspace_registry.WHO) + ')')
    integrating = commands.add_parser('integration', help='adopt an existing integration worktree')
    integrating.add_argument('--branch', required=True)
    integrating.add_argument('--tree', required=True)
    setting = commands.add_parser('workspace', help='edit WORKSPACE.json settings')
    setting_commands = setting.add_subparsers(dest='workspace_command', required=True)
    setter = setting_commands.add_parser('set')
    setter.add_argument('key')
    setter.add_argument('json')
    tasks = commands.add_parser('task', help='the lane task queue')
    task_commands = tasks.add_subparsers(dest='task_command', required=True)
    adding = task_commands.add_parser('add')
    adding.add_argument('lane')
    adding.add_argument('text')
    adding.add_argument('--from', dest='source_id')
    taking = task_commands.add_parser('take')
    taking.add_argument('lane')
    taking.add_argument('task')
    taking.add_argument('--as', dest='as_who', required=True)
    noting = task_commands.add_parser('note')
    noting.add_argument('lane')
    noting.add_argument('task')
    noting.add_argument('text')
    noting.add_argument('--branch')
    closing = task_commands.add_parser('done')
    closing.add_argument('lane')
    closing.add_argument('task')
    closing.add_argument('why')
    dropping = task_commands.add_parser('drop')
    dropping.add_argument('lane')
    dropping.add_argument('task')
    dropping.add_argument('why')
    compacting = task_commands.add_parser('compact')
    compacting.add_argument('lane')
    listing = task_commands.add_parser('list')
    listing.add_argument('lane')
    listing.add_argument('--all', action='store_true')
    return parser


HANDLERS = {
    'list': command_list,
    'new': command_new,
    'retire': command_retire,
    'lead': command_lead,
    'phase': command_phase,
    'integration': command_integration,
}


def run(arguments):
    if arguments.command == 'workspace':
        return command_workspace_set(arguments)
    if arguments.command == 'task':
        return {
            'add': command_task_add,
            'take': command_task_take,
            'note': command_task_note,
            'done': command_task_close,
            'drop': command_task_close,
            'compact': command_task_compact,
            'list': command_task_list,
        }[arguments.task_command](arguments)
    return HANDLERS[arguments.command](arguments)


def main(argv=None):
    arguments = build_parser().parse_args(argv)
    try:
        return run(arguments)
    except Refusal as error:
        print(f'lane.py: {error}', file=sys.stderr)
        return 1
    except workspace_registry.RegistryError as error:
        print(f'lane.py: {error}', file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
