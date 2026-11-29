"""Seed the workspace registry from today's facts, without overwriting anything.

  workspace_seed.py [--root W]            dry run (default): print every file it would write with a short preview
  workspace_seed.py --root W --apply      write the missing files, one atomic replace each
  workspace_seed.py --root W --dry-run    same as the default

Missing ops/templates are written first, then missing lane folders and skeleton files are created from those
templates, then work/WORKSPACE.json and each <lane folder>/LANE.json are written (R2-28). Only proposals are
written for queues (QUEUE.seed.md); never a QUEUE row (R3-27). Applying twice changes nothing (R3-20).
"""
import argparse
import copy
import json
import re
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import workspace_registry

TEMPLATES = 'ops/templates'
LANE_TEMPLATE = 'ops/templates/lane'
TASK_TEMPLATE = 'ops/templates/task.md'
TEMPLATE_FILES = ('START_HERE.md', 'QUEUE.md', 'QUEUE_DONE.md', 'MERGES.md', 'HANDOFF.md', 'tasks/.keep')
SKELETON_FILES = TEMPLATE_FILES
LEAD_SINCE = '2026-11-28T00:00:00Z'
DEFAULT_CLUSTER = {'dir': 'tmp/test-databases/dev', 'port': 55853}
DYNAMIC_PATH_KEYS = ('sealed_passmap', 'authority_work_base', 'working_backend', 'current_handoff', 'test_runtime')
TEMPLATE_CONTENT = {
    'START_HERE.md': '# Lane start here\n\nWrite this lane\'s brief here. The generated header block is maintained by '
                     'ops/workspace_sync.py --write; never edit it by hand.\n',
    'QUEUE.md': '# Queue\n\nOnly ops/lane.py edits this table; rows never reorder. Status: OPEN, IN-PROGRESS, DONE, DROPPED.\n\n'
                '| id | status | task | branch | created | notes |\n|---|---|---|---|---|---|\n',
    'QUEUE_DONE.md': '# Done and dropped tasks\n\nMoved here by `ops/lane.py task compact <lane>`; never deleted.\n\n'
                     '| id | status | task | branch | created | notes |\n|---|---|---|---|---|---|\n',
    'MERGES.md': '# Merges\n\nRows are written by ops/lane_merge.py. The pre-redesign ledger is\n'
                 'work/i9/stages/I9-11/contract_recovery/MERGE_SEQUENCE.md (read-only history).\n\n'
                 '| utc | task | branch | merged head | merge commit | contract check | vet | ledger |\n'
                 '|---|---|---|---|---|---|---|---|\n',
    'HANDOFF.md': '# Handoff\n\nOne `## <who>` section per active lead. A checkpoint with `--handoff <file>` replaces only '
                  'that lead\'s section.\n',
    'tasks/.keep': '',
}
LANE_TEMPLATE_CONTENT = dict(TEMPLATE_CONTENT, **{
    'LANE.json': json.dumps(dict(schema_version=1, name='<name>', kind='custom', status='active',
                                 extra_folders=[], series=[], history_nodes=[], leads=[], next_task=1), indent=2) + '\n'})
TASK_TEMPLATE_CONTENT = '# <task>\n\n- brief:\n- worker:\n- branch:\n- report:\n- verdict:\n'


def root_of(root):
    return Path(root).resolve() if root else workspace_registry.default_root()


def layout_at(root):
    return workspace_registry.read_json(root / 'WORKSPACE_LAYOUT.json') or {}


def template_text(root, name):
    path = root / LANE_TEMPLATE / name
    return path.read_text() if path.is_file() else TEMPLATE_CONTENT[name]


def phase_facts(layout):
    current = layout.get('current') or {}
    phase = (current.get('phase_workspace') or {}).get('phase') or 'I11'
    folder = (current.get('phase_workspace') or {}).get('path') or 'work/i11'
    record = (current.get('checkpoint') or {}).get('record') or f'work/LATEST_{phase}_CHECKPOINT.json'
    return phase, folder, record


def lane_records(layout):
    lanes = (layout.get('current') or {}).get('lanes') or {}
    return {name: entry.get('record') for name, entry in lanes.items() if entry.get('record')}


def test_cluster(layout):
    value = (layout.get('paths') or {}).get('test_runtime') or ''
    match = re.match(r'(\S+) \(.*?port (\d+)', value)
    if not match:
        return dict(DEFAULT_CLUSTER)
    return {'dir': match.group(1), 'port': int(match.group(2))}


def lane_specs(layout):
    phase, _, phase_record = phase_facts(layout)
    records = lane_records(layout)
    leads = [{'who': 'claude-opus', 'since': LEAD_SINCE}]
    return [
        dict(name='main', folder='work/lanes/main', kind='roadmap', status='active',
             series=[dict(prefix='r', node=phase, record=phase_record, keep=5)],
             history_nodes=['I7C-*', 'I8', 'I8_5', 'I9'], leads=leads),
        dict(name='repair', folder='work/lanes/repair', kind='repair', status='active',
             series=[dict(prefix='rp', node='REPAIR', record='work/LATEST_REPAIR_CHECKPOINT.json', keep=5)],
             leads=leads),
        dict(name='asset', folder='work/asset_recovery', kind='asset', status='active',
             extra_folders=['work/asset_experimental'],
             series=[dict(prefix='ar', node='ASSET_RECOVERY',
                          record=records.get('asset-recovery', 'work/LATEST_ASSET_RECOVERY_CHECKPOINT.json'), keep=5),
                     dict(prefix='x', node='ASSET_EXPERIMENTAL',
                          record=records.get('asset-experimental', 'work/LATEST_ASSET_EXPERIMENTAL_CHECKPOINT.json'), keep=5)],
             leads=leads),
        dict(name='audit', folder='work/audit', kind='audit', status='active',
             series=[dict(prefix='a', node='AUDIT', record=records.get('audit', 'work/LATEST_AUDIT_CHECKPOINT.json'), keep=5)],
             leads=[{'who': 'sol', 'since': LEAD_SINCE}]),
    ]


def workspace_document(layout, specs):
    backend = {
        'canonical_repo': 'work/backend_i7c4_full/backend',
        'integration_branch': 'i11a',
        'integration_tree': 'work/backend_i11a',
        'link': 'work/backend',
        'historical_integration_refs': ['repair-final', 'i9-11', 'i9-12', 'i8-go1273'],
    }
    phase, folder, _ = phase_facts(layout)
    static = copy.deepcopy(layout)
    static.pop('current', None)
    paths = static.get('paths')
    if isinstance(paths, dict):
        for key in DYNAMIC_PATH_KEYS:
            paths.pop(key, None)
    return {'schema_version': workspace_registry.SCHEMA_VERSION, 'backend': backend,
            'roadmap': {'lane': 'main', 'phase': phase, 'phase_folder': folder},
            'test_cluster': test_cluster(layout),
            'budgets': {'tmp_gb': 150, 'logs_gb': 20, 'go_cache_gb': 15, 'worktree_expiry_days': 3, 'scratch_expiry_days': 7},
            'protected_roots': ['tmp/tools_r4_accept', 'tmp/virtualclient', 'tmp/android', 'tmp/test-databases', 'tmp/locks',
                                'tmp/fleet_locks', 'tmp/worker_clusters', 'tmp/cache', 'tmp/checkpoints',
                                'tmp/harness_deploy.lock', 'tmp/preflight.lock', 'tmp/asset_inventory', 'tmp/user_export'],
            'large_files': ['*.csv', '*.jsonl'],
            'lanes': [{'name': spec['name'], 'folder': spec['folder'], 'status': spec['status']} for spec in specs],
            'layout': static}


def proposal_main(root):
    source = root / 'work/LEAD_QUEUE.md'
    if not source.is_file():
        return None
    rows = []
    for line in source.read_text().splitlines():
        if not line.startswith('| LQ-'):
            continue
        cells = [cell.strip() for cell in line.strip().strip('|').split('|')]
        if len(cells) < 5 or cells[3].upper().startswith(('DONE', 'WONTFIX')):
            continue
        rows.append(line)
    return ('# Queue proposals (main lane)\n\nThe lead accepts a row with `ops/lane.py task add main "<text>"`. '
            'Only proposals; never a QUEUE row (R3-27).\n\n| id | source | item | status | evidence |\n|---|---|---|---|---|\n'
            + '\n'.join(rows) + '\n')


def proposal_repair(root):
    source = root / 'work/REPAIR_LANE_SEQUENCE.md'
    if not source.is_file():
        return None
    rows = []
    for line in source.read_text().splitlines():
        match = re.match(r'\s*(\d+)\.\s+(OPEN|WAIT)\s+(.+)', line)
        if match:
            rows.append(f'| {match.group(1)} | {match.group(2)} | {match.group(3).strip()} |')
    return ('# Queue proposals (repair lane)\n\nThe lead accepts a row with `ops/lane.py task add repair "<text>"`. '
            'Only proposals; never a QUEUE row (R3-27).\n\n| source | status | item |\n|---|---|---|\n' + '\n'.join(rows) + '\n')


def plans(root):
    """{Path: text} in write order: templates, lane skeletons, registry, queue proposals."""
    planned = {}

    def add_missing(path, text):
        if not path.exists():
            planned[path] = text

    for name, text in sorted(LANE_TEMPLATE_CONTENT.items()):
        add_missing(root / LANE_TEMPLATE / name, text)
    add_missing(root / TASK_TEMPLATE, TASK_TEMPLATE_CONTENT)
    layout = layout_at(root)
    specs = lane_specs(layout)
    workspace = workspace_document(layout, specs)
    documents = workspace_registry.lane_documents_for(specs)
    workspace_registry.validate_registry(root, workspace, documents, check_paths=False)
    for spec in specs:
        for folder in [spec['folder'], *spec.get('extra_folders', [])]:
            for name in SKELETON_FILES:
                add_missing(root / folder / name, template_text(root, name))
    add_missing(root / 'work/WORKSPACE.json', json.dumps(workspace, indent=2, ensure_ascii=False) + '\n')
    for spec in specs:
        add_missing(root / spec['folder'] / 'LANE.json',
                    json.dumps(documents[spec['name']], indent=2, ensure_ascii=False) + '\n')
    main_proposal, repair_proposal = proposal_main(root), proposal_repair(root)
    if main_proposal is not None:
        add_missing(root / 'work/lanes/main/QUEUE.seed.md', main_proposal)
    if repair_proposal is not None:
        add_missing(root / 'work/lanes/repair/QUEUE.seed.md', repair_proposal)
    return planned


def preview(text):
    lines = text.strip().splitlines() or ['']
    shown = ' / '.join(line.strip() for line in lines[:2])[:160]
    return shown


def main(argv=None):
    parser = argparse.ArgumentParser(description='Seed work/WORKSPACE.json and LANE.json from today\'s facts (dry run by default).')
    parser.add_argument('--root', help='workspace root (default: parents of this file)')
    parser.add_argument('--apply', action='store_true', help='write the planned files')
    parser.add_argument('--dry-run', action='store_true', help='print the plan only (default)')
    arguments = parser.parse_args(argv)
    root = root_of(arguments.root)
    if not (root / 'WORKSPACE_LAYOUT.json').is_file() and not (root / 'work/WORKSPACE.json').is_file():
        print(f'workspace_seed refused: {root} is not a workspace root (no WORKSPACE_LAYOUT.json)', file=sys.stderr)
        return 2
    try:
        planned = plans(root)
    except workspace_registry.RegistryError as error:
        print(str(error), file=sys.stderr)
        return 1
    verb = 'WROTE' if arguments.apply else 'WOULD WRITE'
    for path, text in planned.items():
        if arguments.apply:
            workspace_registry.atomic_write_text(path, text)
        print(f'{verb} {path.relative_to(root)} :: {preview(text)}')
    if not planned:
        print('nothing to do: the workspace registry is already seeded')
    print(f'{"applied" if arguments.apply else "dry run"}: {len(planned)} file(s)')
    return 0


if __name__ == '__main__':
    sys.exit(main())
