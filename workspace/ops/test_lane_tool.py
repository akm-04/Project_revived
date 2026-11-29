"""Tests for ops/lane.py on a throwaway workspace: every command, its refusals, id reuse and locking.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_lane_tool
"""
import contextlib
import fcntl
import io
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

OPS = Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import lane
import state
import workspace_registry
import workspace_sync
from test_workspace_registry import build_fixture, seed

REAL_LOCK = workspace_registry.lock


class LaneFixture(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        seed(self.root)

    def tearDown(self):
        self.temporary.cleanup()

    def run_lane(self, *arguments, locked=None):
        printed, errors = io.StringIO(), io.StringIO()
        stack = contextlib.ExitStack()
        stack.enter_context(patch.object(state, 'W', self.root))
        stack.enter_context(patch.object(workspace_sync, 'W', self.root))
        stack.enter_context(patch.object(lane, 'W', self.root))
        if locked is not None:
            stack.enter_context(patch.object(workspace_registry, 'lock', locked))
        stack.enter_context(contextlib.redirect_stdout(printed))
        stack.enter_context(contextlib.redirect_stderr(errors))
        with stack:
            status = lane.main(list(arguments))
        return status, printed.getvalue(), errors.getvalue()

    def read(self, relative):
        return json.loads((self.root / relative).read_text())

    def queue(self, lane_name='main'):
        return (self.root / 'work/lanes' / lane_name / 'QUEUE.md').read_text()


class ListTests(LaneFixture):
    def test_list_names_every_lane_with_series_and_open_tasks(self):
        status, output, _ = self.run_lane('list')
        self.assertEqual(status, 0)
        for name in ('main', 'repair', 'asset', 'audit'):
            self.assertIn(name, output)
        self.assertIn('ar', output)
        self.assertIn('x', output)
        self.assertIn('open:', output)


class NewTests(LaneFixture):
    def test_new_creates_the_folder_and_registers_the_lane(self):
        status, output, errors = self.run_lane('new', 'lab', '--kind', 'custom', '--prefix', 'lb', '--by', 'claude-opus')
        self.assertEqual(status, 0, errors)
        self.assertIn('created lane lab', output)
        folder = self.root / 'work/lanes/lab'
        for name in ('START_HERE.md', 'QUEUE.md', 'QUEUE_DONE.md', 'MERGES.md', 'HANDOFF.md'):
            self.assertTrue((folder / name).is_file(), name)
        document = self.read('work/lanes/lab/LANE.json')
        self.assertEqual(document['name'], 'lab')
        self.assertEqual(document['series'], [dict(prefix='lb', node='LAB', record='work/LATEST_LAB_CHECKPOINT.json', keep=5)])
        self.assertEqual(document['leads'][0]['who'], 'claude-opus')
        workspace = self.read('work/WORKSPACE.json')
        self.assertIn(dict(name='lab', folder='work/lanes/lab', status='active'), workspace['lanes'])
        self.assertIn('lab', (self.root / 'work/LANES.md').read_text())

    def test_new_with_several_prefixes_gets_distinct_nodes(self):
        status, _, errors = self.run_lane('new', 'twin', '--kind', 'custom', '--prefix', 'tw', '--prefix', 'tn', '--by', 'sol')
        self.assertEqual(status, 0, errors)
        series = self.read('work/lanes/twin/LANE.json')['series']
        self.assertEqual([item['prefix'] for item in series], ['tw', 'tn'])
        self.assertEqual([item['node'] for item in series], ['TWIN', 'TWIN_TN'])
        self.assertEqual(len({item['record'] for item in series}), 2)

    def test_new_refuses_a_taken_name_prefix_or_bad_by(self):
        for arguments in (['new', 'main', '--kind', 'custom', '--prefix', 'zz', '--by', 'sol'],
                          ['new', 'other', '--kind', 'custom', '--prefix', 'r', '--by', 'sol'],
                          ['new', 'other', '--kind', 'custom', '--prefix', 'zz', '--by', 'claude-code']):
            status, _, errors = self.run_lane(*arguments)
            self.assertEqual(status, 1, arguments)
            self.assertTrue(errors.startswith('lane.py: '), arguments)

    def test_new_refuses_a_name_reserved_for_a_workspace_root(self):
        for name in ('ops', 'layout', 'work'):
            status, _, errors = self.run_lane('new', name, '--kind', 'custom', '--prefix', 'zz', '--by', 'claude-opus')
            self.assertEqual(status, 1, name)
            self.assertIn('reserved', errors)

    def test_new_refuses_an_existing_folder(self):
        (self.root / 'work/lanes/lab').mkdir(parents=True)
        status, _, errors = self.run_lane('new', 'lab', '--kind', 'custom', '--prefix', 'lb', '--by', 'claude-opus')
        self.assertEqual(status, 1)
        self.assertIn('already exists', errors)


class RetireTests(LaneFixture):
    def test_retire_marks_the_lane_and_workspace_entry(self):
        status, _, errors = self.run_lane('retire', 'repair')
        self.assertEqual(status, 0, errors)
        self.assertEqual(self.read('work/lanes/repair/LANE.json')['status'], 'retired')
        entry = next(item for item in self.read('work/WORKSPACE.json')['lanes'] if item['name'] == 'repair')
        self.assertEqual(entry['status'], 'retired')

    def test_retire_refuses_the_roadmap_lane_and_open_tasks(self):
        status, _, errors = self.run_lane('retire', 'main')
        self.assertEqual(status, 1)
        self.assertIn('roadmap', errors)
        self.assertEqual(self.run_lane('task', 'add', 'repair', 'keep me')[0], 0)
        status, _, errors = self.run_lane('retire', 'repair')
        self.assertEqual(status, 1)
        self.assertIn('open tasks', errors)

    def test_retire_refuses_a_held_lane_lock(self):
        path = self.root / 'tmp/locks/lane-repair.lock'
        with open(path, 'a+') as handle:
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            status, _, errors = self.run_lane('retire', 'repair')
        self.assertEqual(status, 1)
        self.assertIn('timed out', errors)


class LeadTests(LaneFixture):
    def test_lead_add_and_drop(self):
        status, _, errors = self.run_lane('lead', 'repair', '--as', 'sol')
        self.assertEqual(status, 0, errors)
        self.assertIn('sol', [entry['who'] for entry in self.read('work/lanes/repair/LANE.json')['leads']])
        status, _, errors = self.run_lane('lead', 'repair', '--as', 'sol', '--drop')
        self.assertEqual(status, 0, errors)
        self.assertNotIn('sol', [entry['who'] for entry in self.read('work/lanes/repair/LANE.json')['leads']])

    def test_lead_refuses_an_unknown_who_or_a_missing_lead(self):
        self.assertEqual(self.run_lane('lead', 'repair', '--as', 'claude-code')[0], 1)
        status, _, errors = self.run_lane('lead', 'repair', '--as', 'sol', '--drop')
        self.assertEqual(status, 1)
        self.assertIn('not a lead', errors)


class PhaseTests(LaneFixture):
    def test_phase_refuses_a_stage_name(self):
        status, _, errors = self.run_lane('phase', 'I12A_CONTROL_CORE', '--inputs', 'tmp/none')
        self.assertEqual(status, 1)
        self.assertIn('a stage name is not a phase', errors)

    def test_phase_refuses_an_unknown_phase(self):
        status, _, errors = self.run_lane('phase', 'I13', '--inputs', 'tmp/none')
        self.assertEqual(status, 1)
        self.assertIn('not a roadmap phase record', errors)

    def prepare_phase(self):
        def write_json(path, data):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(json.dumps(data, indent=2) + '\n')

        roadmap = self.root / 'work/authority_p802/hot/records/roadmap'
        write_json(roadmap / 'I11.json', {'nodes': {'I11': {'kind': 'phase_or_subphase', 'status': 'CLOSED',
                                                           'depends_on': []}}})
        write_json(roadmap / 'I12.json', {'nodes': {
            'I12': {'kind': 'phase_or_subphase', 'status': 'PLANNED', 'depends_on': ['I11']},
            'I12A_CONTROL_CORE': {'kind': 'implementation_or_acceptance_subphase', 'status': 'ACTIVE',
                                  'depends_on': [], 'parent': 'I12'}}})
        (self.root / 'ops/templates/phase').mkdir(parents=True)
        (self.root / 'ops/templates/phase/START_HERE.md').write_text('# <PHASE>\n')
        inherited = self.root / 'work/i11/passmap/inputs'
        write_json(inherited / 'CONTRACT_SCOPE.json', {'bindings': {}})
        write_json(inherited / 'ROADMAP_RULES.json', {'dependency_edges': []})
        inputs = self.root / 'tmp/i12_inputs'
        write_json(inputs / 'STAGES.json', {'I12A_CONTROL_CORE': {'status': 'ACTIVE', 'depends_on': []}})
        write_json(inputs / 'FRONTIER.json', {'node': 'I12A_CONTROL_CORE', 'stage': 'I12A_CONTROL_CORE',
                                              'step': 'I12A_1', 'next_action': 'fixture'})
        return inputs

    def test_phase_uses_the_lane_document_read_inside_the_lock(self):
        inputs = self.prepare_phase()
        real_lock = workspace_registry.lock

        @contextlib.contextmanager
        def changing(name, who, timeout, root=None):
            if name == 'workspace':
                path = self.root / 'work/lanes/main/LANE.json'
                document = json.loads(path.read_text())
                if 'I7C-5A' not in document['history_nodes']:
                    document['history_nodes'].append('I7C-5A')
                    path.write_text(json.dumps(document, indent=2) + '\n')
            with real_lock(name, who, timeout, root):
                yield

        with patch.object(lane, 'open_stage_registry', lambda stage: None), \
                patch.object(workspace_registry, 'lock', changing):
            status, _, errors = self.run_lane('phase', 'I12', '--inputs', str(inputs))
        self.assertEqual(status, 0, errors)
        self.assertIn('I7C-5A', self.read('work/lanes/main/LANE.json')['history_nodes'])
        self.assertIn('I11', self.read('work/lanes/main/LANE.json')['history_nodes'])


class IntegrationTests(LaneFixture):
    def test_integration_relinks_and_updates_the_registry(self):
        registry = self.root / 'work/i11/stages/S1/REGISTRY'
        registry.mkdir(parents=True)
        (registry / 'registry.json').write_text(json.dumps({'contracts': {}, 'revision': 0}) + '\n')
        status, output, errors = self.run_lane('integration', '--branch', 'i11a', '--tree', 'work/backend_i11a')
        self.assertEqual(status, 0, errors)
        self.assertIn('relinked', output)
        workspace = self.read('work/WORKSPACE.json')
        self.assertEqual(workspace['backend']['integration_tree'], 'work/backend_i11a')
        self.assertEqual(workspace['backend']['integration_branch'], 'i11a')
        self.assertEqual((self.root / 'work/backend').readlink(), Path('backend_i11a'))
        recorded = json.loads((registry / 'registry.json').read_text())
        self.assertEqual(recorded['integration'], str((self.root / 'work/backend_i11a').resolve()))

    def test_integration_refuses_a_wrong_branch_or_a_foreign_tree(self):
        status, _, errors = self.run_lane('integration', '--branch', 'nope', '--tree', 'work/backend_i11a')
        self.assertEqual(status, 1)
        self.assertIn('is on branch', errors)
        foreign = self.root / 'tmp/foreign'
        foreign.mkdir(parents=True)
        subprocess.run(['git', '-C', str(foreign), 'init', '-q', '-b', 'i11a'], check=True)
        status, _, errors = self.run_lane('integration', '--branch', 'i11a', '--tree', str(foreign))
        self.assertEqual(status, 1)
        self.assertIn('not a worktree of', errors)

    def test_integration_refuses_the_canonical_checkout(self):
        status, _, errors = self.run_lane('integration', '--branch', 'i8-go1273',
                                          '--tree', 'work/backend_i7c4_full/backend')
        self.assertEqual(status, 1)
        self.assertIn('canonical checkout', errors)

    def test_integration_rolls_back_a_failed_stage_registry_rewrite(self):
        registry = self.root / 'work/i11/stages/S1/REGISTRY'
        registry.mkdir(parents=True)
        (registry / 'registry.json').write_text('{"contracts": {}, "revision": 0}\n')
        workspace_path = self.root / 'work/WORKSPACE.json'
        workspace = json.loads(workspace_path.read_text())
        workspace['backend']['integration_tree'] = 'work/backend_stale'
        workspace_path.write_text(json.dumps(workspace, indent=2) + '\n')

        def partial(phase_folder, tree):
            (registry / 'registry.json').write_text('{"changed": true}\n')
            raise lane.Refusal('rewrite boom')

        with patch.object(lane, 'rewrite_stage_registries', side_effect=partial):
            status, _, errors = self.run_lane('integration', '--branch', 'i11a', '--tree', 'work/backend_i11a')
        self.assertEqual(status, 1)
        self.assertIn('rewrite boom', errors)
        self.assertEqual(self.read('work/WORKSPACE.json')['backend']['integration_tree'], 'work/backend_stale')
        self.assertEqual((registry / 'registry.json').read_text(), '{"contracts": {}, "revision": 0}\n')
        self.assertFalse((self.root / 'work/backend').is_symlink())

    def test_rewrite_refuses_when_the_contract_tool_is_missing(self):
        registry = self.root / 'work/i11/stages/S1/REGISTRY'
        registry.mkdir(parents=True)
        (registry / 'registry.json').write_text('{}\n')
        with patch.object(lane, 'W', self.root), patch.dict(sys.modules, {'contract_registry': None}):
            with self.assertRaises(lane.Refusal) as raised:
                lane.rewrite_stage_registries('work/i11', self.root / 'work/backend_i11a')
        self.assertIn('unavailable', str(raised.exception))
        self.assertEqual((registry / 'registry.json').read_text(), '{}\n')

    def test_integration_keeps_a_concurrent_workspace_change(self):
        real_lock = workspace_registry.lock

        @contextlib.contextmanager
        def changing(name, who, timeout, root=None):
            if name == 'workspace':
                path = self.root / 'work/WORKSPACE.json'
                workspace = json.loads(path.read_text())
                workspace['test_cluster']['port'] = 55999
                path.write_text(json.dumps(workspace, indent=2) + '\n')
            with real_lock(name, who, timeout, root):
                yield

        with patch.object(workspace_registry, 'lock', changing):
            status, _, errors = self.run_lane('integration', '--branch', 'i11a', '--tree', 'work/backend_i11a')
        self.assertEqual(status, 0, errors)
        self.assertEqual(self.read('work/WORKSPACE.json')['test_cluster']['port'], 55999)

    def test_integration_refuses_a_non_worktree(self):
        plain = self.root / 'tmp/plain'
        plain.mkdir(parents=True)
        status, _, errors = self.run_lane('integration', '--branch', 'i11a', '--tree', str(plain))
        self.assertEqual(status, 1)
        self.assertIn('not a git worktree', errors)


class WorkspaceSetTests(LaneFixture):
    def test_workspace_set_test_cluster_regenerates_the_paths(self):
        status, _, errors = self.run_lane('workspace', 'set', 'test_cluster', '{"dir": "tmp/test-databases/dev", "port": 55854}')
        self.assertEqual(status, 0, errors)
        self.assertEqual(self.read('work/WORKSPACE.json')['test_cluster'], {'dir': 'tmp/test-databases/dev', 'port': 55854})
        paths = (self.root / 'ops/workspace_paths.sh').read_text()
        self.assertIn('55854', paths)

    def test_workspace_set_refuses_an_unknown_key_or_bad_json(self):
        self.assertEqual(self.run_lane('workspace', 'set', 'roadmap', '{}')[0], 1)
        self.assertEqual(self.run_lane('workspace', 'set', 'budgets', '[1]')[0], 1)
        self.assertEqual(self.run_lane('workspace', 'set', 'test_cluster', 'not-json')[0], 1)


class TaskTests(LaneFixture):
    def test_task_ids_are_sequential_and_never_reused(self):
        status, first, errors = self.run_lane('task', 'add', 'main', 'first')
        self.assertEqual(status, 0, errors)
        second = self.run_lane('task', 'add', 'main', 'second')[1].strip().splitlines()[-1]
        self.assertEqual((first.strip().splitlines()[-1], second), ('T0001', 'T0002'))
        self.run_lane('task', 'take', 'main', 'T0001', '--as', 'claude-opus')
        self.run_lane('task', 'done', 'main', 'T0001', 'finished')
        self.run_lane('task', 'compact', 'main')
        self.assertNotIn('T0001', self.queue('main'))
        self.assertIn('T0001', (self.root / 'work/lanes/main/QUEUE_DONE.md').read_text())
        third = self.run_lane('task', 'add', 'main', 'third')[1].strip().splitlines()[-1]
        self.assertEqual(third, 'T0003')
        self.assertEqual(self.read('work/lanes/main/LANE.json')['next_task'], 4)

    def test_task_table_shape_from_and_status_transitions(self):
        status, _, errors = self.run_lane('task', 'add', 'repair', 'fix it', '--from', 'LQ-12')
        self.assertEqual(status, 0, errors)
        row = '| T0001 | OPEN | fix it | - |'
        self.assertIn(row, self.queue('repair'))
        self.assertIn('from LQ-12', self.queue('repair'))
        self.assertEqual(self.run_lane('task', 'take', 'repair', 'T0001', '--as', 'claude-opus')[0], 0)
        self.assertIn('| T0001 | IN-PROGRESS | fix it |', self.queue('repair'))
        self.assertEqual(self.run_lane('task', 'drop', 'repair', 'T0001', 'not needed')[0], 0)
        self.assertIn('| T0001 | DROPPED | fix it |', self.queue('repair'))
        self.assertIn('not needed', self.queue('repair'))

    def test_task_rows_never_reorder(self):
        for text in ('one', 'two', 'three'):
            self.run_lane('task', 'add', 'repair', text)
        self.run_lane('task', 'take', 'repair', 'T0002', '--as', 'claude-opus')
        lines = [line for line in self.queue('repair').splitlines() if line.startswith('| T')]
        self.assertEqual([line.split('|')[1].strip() for line in lines], ['T0001', 'T0002', 'T0003'])

    def test_task_done_drop_and_from_reject_a_table_cell_break(self):
        self.run_lane('task', 'add', 'repair', 'broken cells')
        for why in ('a|b', 'a\nb'):
            status, _, errors = self.run_lane('task', 'done', 'repair', 'T0001', why)
            self.assertEqual(status, 1, why)
            self.assertTrue(errors.startswith('lane.py: '), why)
        status, _, errors = self.run_lane('task', 'add', 'repair', 'second', '--from', 'LQ-1|x')
        self.assertEqual(status, 1)
        self.assertTrue(errors.startswith('lane.py: '))

    def test_compact_writes_the_done_rows_before_rewriting_the_queue(self):
        self.run_lane('task', 'add', 'main', 'one')
        self.run_lane('task', 'add', 'main', 'two')
        for task in ('T0001', 'T0002'):
            self.run_lane('task', 'take', 'main', task, '--as', 'claude-opus')
            self.run_lane('task', 'done', 'main', task, 'closed')
        real_write = workspace_registry.atomic_write_text

        def failing(path, text):
            if path.name == 'QUEUE.md':
                raise RuntimeError('queue write failed')
            return real_write(path, text)

        with patch.object(workspace_registry, 'atomic_write_text', failing):
            with self.assertRaises(RuntimeError):
                self.run_lane('task', 'compact', 'main')
        done = (self.root / 'work/lanes/main/QUEUE_DONE.md').read_text()
        self.assertIn('T0001', done)
        self.assertIn('T0002', done)

    def test_task_refusals(self):
        self.assertEqual(self.run_lane('task', 'add', 'repair', 'a|b')[0], 1)
        self.assertEqual(self.run_lane('task', 'take', 'repair', 'T9999', '--as', 'claude-opus')[0], 1)
        self.assertEqual(self.run_lane('task', 'take', 'repair', 'T0001', '--as', 'claude-code')[0], 1)
        self.run_lane('task', 'add', 'repair', 'a')
        self.run_lane('task', 'done', 'repair', 'T0001', 'done')
        self.assertEqual(self.run_lane('task', 'done', 'repair', 'T0001', 'again')[0], 1)

    def test_done_marks_done_and_drop_marks_dropped(self):
        self.run_lane('task', 'add', 'repair', 'finish me')
        self.run_lane('task', 'add', 'repair', 'drop me')
        self.run_lane('task', 'done', 'repair', 'T0001', 'finished')
        self.run_lane('task', 'drop', 'repair', 'T0002', 'not needed')
        self.assertIn('| T0001 | DONE |', self.queue('repair'))
        self.assertIn('| T0002 | DROPPED |', self.queue('repair'))

    def test_task_note_and_branch_head(self):
        self.run_lane('task', 'add', 'repair', 'note me')
        head = subprocess.run(['git', '-C', str(self.facts['canonical']), 'rev-parse', 'i11a'],
                              capture_output=True, text=True, check=True).stdout.strip()
        status, _, errors = self.run_lane('task', 'note', 'repair', 'T0001', 'worked on it', '--branch', 'i11a')
        self.assertEqual(status, 0, errors)
        note = (self.root / 'work/lanes/repair/tasks/T0001.md').read_text()
        self.assertIn('worked on it', note)
        self.assertIn(f'branch i11a @ {head}', note)
        self.assertEqual(self.run_lane('task', 'note', 'repair', 'T0001', 'x', '--branch', 'missing')[0], 1)

    def test_task_list_hides_closed_rows_until_all(self):
        self.run_lane('task', 'add', 'repair', 'open one')
        self.run_lane('task', 'add', 'repair', 'closed one')
        self.run_lane('task', 'done', 'repair', 'T0002', 'done')
        status, output, _ = self.run_lane('task', 'list', 'repair')
        self.assertEqual(status, 0)
        self.assertIn('T0001', output)
        self.assertNotIn('T0002', output)
        status, output, _ = self.run_lane('task', 'list', 'repair', '--all')
        self.assertIn('T0002', output)

    def test_task_compact_with_nothing_to_move(self):
        status, output, _ = self.run_lane('task', 'compact', 'main')
        self.assertEqual(status, 0)
        self.assertIn('nothing to compact', output)


class LockTests(LaneFixture):
    def test_each_write_command_takes_its_lock_and_runs_ensure(self):
        seen = []

        @contextlib.contextmanager
        def recording(name, who, timeout, root=None):
            seen.append(name)
            with REAL_LOCK(name, who, timeout, root):
                yield

        status, _, errors = self.run_lane('task', 'add', 'main', 'locked', locked=recording)
        self.assertEqual(status, 0, errors)
        self.assertIn('lane-main', seen)
        self.assertIn('workspace', seen)
        seen.clear()
        status, _, errors = self.run_lane('workspace', 'set', 'budgets', '{"tmp_gb": 1}', locked=recording)
        self.assertEqual(status, 0, errors)
        self.assertEqual(seen[0], 'workspace')
        seen.clear()
        status, _, errors = self.run_lane('integration', '--branch', 'i11a', '--tree', 'work/backend_i11a', locked=recording)
        self.assertEqual(status, 0, errors)
        self.assertEqual(seen[0], 'integration')


if __name__ == '__main__':
    unittest.main()
