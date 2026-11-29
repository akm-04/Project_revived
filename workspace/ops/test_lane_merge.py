"""Tests for ops/worktree_new.py, ops/lane_merge.py and ops/branch_ledger.py on a throwaway workspace.

Run: cd ops && PYTHONPATH=... ../../../.toolchain/bin/python3 -B -m unittest test_lane_merge
"""
import contextlib
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

OPS = Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import lane_merge
import workspace_registry
import worktree_new
from test_workspace_registry import build_fixture, commit, git, seed

LEDGER_TEXT = '''import pathlib


def main():
    pathlib.Path(__file__).with_name("called.txt").write_text(f"{REPO}\\n{V2}\\n{OUT}\\n")
    OUT.write_text("# ledger\\n")
    return 0
'''


def vet_ok(tree):
    return 0, ''


def vet_red(tree):
    return 1, 'vet failed'


class MergeRecorder:
    """Records each contract merge-check call; optional hooks run inside the dry-run or the absorbing call."""

    def __init__(self, dry_status=0, absorb_status=0):
        self.calls = []
        self.dry_status = dry_status
        self.absorb_status = absorb_status
        self.dry_hook = None
        self.absorb_hook = None

    def __call__(self, tree, base, into, dry_run):
        self.calls.append((str(tree), base, into, dry_run))
        if dry_run:
            if self.dry_hook is not None:
                self.dry_hook()
            return self.dry_status, ''
        if self.absorb_hook is not None:
            self.absorb_hook()
        return self.absorb_status, ''


class WorkspaceFixture(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        seed(self.root)
        self.registry = workspace_registry.load(self.root)
        self.integration = self.root / 'work/backend_i11a'
        self.registry_directory = self.root / 'work/i11/stages/I11A_CONTROL_CORE/REGISTRY'
        self.registry_directory.mkdir(parents=True)
        (self.registry_directory / 'registry.json').write_text('{"stage": "I11A_CONTROL_CORE"}\n')
        (self.registry_directory / 'marker.txt').write_text('original\n')
        self.ledger_directory = self.root / 'work/i9/stages/I9-11/contract_recovery'
        self.ledger_directory.mkdir(parents=True)
        (self.ledger_directory / 'branch_ledger.py').write_text(LEDGER_TEXT)

    def tearDown(self):
        self.temporary.cleanup()

    def make_leaf(self, task='T1'):
        self.assertEqual(worktree_new.create(self.root, 'main', task), 0)
        leaf = self.root / 'work/leaves/main' / task
        self.leaf_head = commit(leaf, f'{task}.txt')
        return leaf

    def merges(self):
        return (self.root / 'work/lanes/main/MERGES.md').read_text()

    def task_note(self, task='T1'):
        return (self.root / 'work/lanes/main/tasks' / f'{task}.md').read_text()


class WorktreeNewTests(WorkspaceFixture):
    def test_creates_the_worktree_and_records_branch_and_base(self):
        self.make_leaf('T1')
        leaf = self.root / 'work/leaves/main/T1'
        self.assertTrue((leaf / '.git').exists())
        self.assertEqual(git(leaf, 'rev-parse', '--abbrev-ref', 'HEAD'), 'main/T1')
        self.assertEqual(git(leaf, 'rev-parse', 'HEAD'), self.leaf_head)
        self.assertEqual(git(leaf, 'rev-parse', 'HEAD~1'), self.facts['ahead'])
        note = self.task_note('T1')
        self.assertIn('# T1', note)
        self.assertIn('- branch: main/T1', note)
        self.assertIn(f'- base commit: {self.facts["ahead"]}', note)

    def test_an_existing_task_file_gets_the_branch_and_base(self):
        path = self.root / 'work/lanes/main/tasks/T4.md'
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text('# T4\n\n- brief: done\n- worker:\n- branch:\n- report:\n- verdict:\n')
        self.assertEqual(worktree_new.create(self.root, 'main', 'T4'), 0)
        note = path.read_text()
        self.assertIn('- brief: done', note)
        self.assertIn('- branch: main/T4', note)
        self.assertIn(f'- base commit: {self.facts["ahead"]}', note)
        self.assertEqual(note.count('- base commit:'), 1)

    def test_create_reads_the_registry_inside_the_lane_lock(self):
        real_lock = workspace_registry.lock

        @contextlib.contextmanager
        def fixing(name, who, timeout, root=None):
            if name == 'lane-main':
                path = self.root / 'work/WORKSPACE.json'
                workspace = json.loads(path.read_text())
                workspace['backend']['integration_branch'] = 'i11a'
                path.write_text(json.dumps(workspace, indent=2) + '\n')
            with real_lock(name, who, timeout, root):
                yield

        path = self.root / 'work/WORKSPACE.json'
        workspace = json.loads(path.read_text())
        workspace['backend']['integration_branch'] = 'missing-branch'
        path.write_text(json.dumps(workspace, indent=2) + '\n')
        with patch.object(workspace_registry, 'lock', fixing):
            self.assertEqual(worktree_new.create(self.root, 'main', 'T9'), 0)
        self.assertTrue((self.root / 'work/leaves/main/T9/.git').exists())

    def test_an_explicit_base_is_respected(self):
        self.assertEqual(worktree_new.create(self.root, 'main', 'T2', self.facts['base']), 0)
        leaf = self.root / 'work/leaves/main/T2'
        self.assertEqual(git(leaf, 'rev-parse', 'HEAD'), self.facts['base'])
        self.assertIn(f'- base commit: {self.facts["base"]}', self.task_note('T2'))

    def test_an_existing_branch_is_refused(self):
        self.make_leaf('T1')
        with self.assertRaises(worktree_new.WorktreeError) as raised:
            worktree_new.create(self.root, 'main', 'T1')
        self.assertIn('already exists', str(raised.exception))

    def test_an_existing_path_is_refused(self):
        (self.root / 'work/leaves/main/T3').mkdir(parents=True)
        with self.assertRaises(worktree_new.WorktreeError) as raised:
            worktree_new.create(self.root, 'main', 'T3')
        self.assertIn('already exists', str(raised.exception))

    def test_an_unknown_lane_is_refused(self):
        with self.assertRaises(workspace_registry.RegistryError):
            worktree_new.create(self.root, 'nope', 'T1')

    def test_a_retired_lane_is_refused(self):
        path = self.root / 'work/lanes/main/LANE.json'
        document = workspace_registry.read_json(path)
        document['status'] = 'retired'
        path.write_text(json.dumps(document) + '\n')
        with self.assertRaises(worktree_new.WorktreeError) as raised:
            worktree_new.create(self.root, 'main', 'T1')
        self.assertIn('retired', str(raised.exception))

    def test_a_task_name_with_a_path_is_refused(self):
        with self.assertRaises(worktree_new.WorktreeError):
            worktree_new.create(self.root, 'main', '../escape')


class LaneMergeTests(WorkspaceFixture):
    def test_happy_path_merges_records_and_calls_the_ledger(self):
        self.make_leaf()
        check = MergeRecorder()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 0)

        self.assertEqual([call[3] for call in check.calls], [True, False])
        self.assertEqual(check.calls[0][2], self.facts['ahead'])
        merge_commit = git(self.integration, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.facts['ahead'])
        self.assertEqual(len(git(self.integration, 'rev-list', '--parents', '-n', '1', merge_commit).split()), 3)
        self.assertEqual(git(self.integration, 'log', '-1', '--format=%s'), 'Merge main/T1: T1')
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), merge_commit)

        merges = self.merges()
        self.assertIn(f'| T1 | main/T1 | {self.leaf_head} | {merge_commit} | PASS | PASS | PASS |', merges)
        self.assertIn(f'merged {merge_commit} into i11a', self.task_note())

        ledger_out = self.root / 'work/lanes/repair/BRANCH_LEDGER.md'
        self.assertEqual(ledger_out.read_text(), '# ledger\n')
        called = (self.ledger_directory / 'called.txt').read_text()
        self.assertIn(str(self.facts['canonical']), called)
        self.assertIn('i8-go1273', called)
        self.assertIn(str(ledger_out), called)
        self.assertTrue((self.root / 'work/INDEX.md').is_file())

    def test_dry_run_stops_before_merging(self):
        self.make_leaf()
        check = MergeRecorder()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', dry_run=True, vet=vet_ok, merge_check=check), 0)
        self.assertEqual(len(check.calls), 1)
        self.assertTrue(check.calls[0][3])
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertNotIn('| T1 |', self.merges())

    def test_a_dirty_integration_tree_is_refused(self):
        self.make_leaf()
        (self.integration / 'scratch.txt').write_text('uncommitted\n')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('dirty', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])

    def test_a_leaf_that_moves_during_the_check_is_refused(self):
        leaf = self.make_leaf()
        check = MergeRecorder()
        check.dry_hook = lambda: commit(leaf, 'moved.txt')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check)
        self.assertIn('moved during the check', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertNotIn('| T1 |', self.merges())

    def test_a_failing_dry_run_check_merges_nothing(self):
        self.make_leaf()
        check = MergeRecorder(dry_status=1)
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 1)
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertEqual(len(check.calls), 1)
        self.assertNotIn('| T1 |', self.merges())
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')

    def test_a_failing_vet_resets_the_integration_branch(self):
        self.make_leaf()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_red, merge_check=MergeRecorder()), 1)
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), self.facts['ahead'])
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_failing_absorbing_check_resets_the_branch_and_restores_the_registry(self):
        self.make_leaf()
        check = MergeRecorder(absorb_status=1)

        def violate():
            (self.registry_directory / 'marker.txt').write_text('absorbed\n')
            (self.registry_directory / 'absorbed.txt').write_text('new\n')

        check.absorb_hook = violate
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 1)
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), self.facts['ahead'])
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertFalse((self.registry_directory / 'absorbed.txt').exists())
        self.assertNotIn('| T1 |', self.merges())

    def test_merge_reads_the_registry_inside_the_integration_lock(self):
        self.make_leaf()
        real_lock = workspace_registry.lock

        @contextlib.contextmanager
        def fixing(name, who, timeout, root=None):
            if name == 'integration':
                path = self.root / 'work/WORKSPACE.json'
                workspace = json.loads(path.read_text())
                workspace['backend']['integration_tree'] = 'work/backend_i11a'
                path.write_text(json.dumps(workspace, indent=2) + '\n')
            with real_lock(name, who, timeout, root):
                yield

        path = self.root / 'work/WORKSPACE.json'
        workspace = json.loads(path.read_text())
        workspace['backend']['integration_tree'] = 'work/backend_stale'
        path.write_text(json.dumps(workspace, indent=2) + '\n')
        with patch.object(workspace_registry, 'lock', fixing):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder()), 0)
        self.assertNotEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])

    def test_a_retired_lane_is_refused(self):
        self.make_leaf()
        path = self.root / 'work/lanes/main/LANE.json'
        document = workspace_registry.read_json(path)
        document['status'] = 'retired'
        path.write_text(json.dumps(document) + '\n')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('retired', str(raised.exception))


class BranchLedgerTests(WorkspaceFixture):
    def test_the_importer_sets_the_context_and_calls_the_implementation(self):
        output = self.root / 'work/lanes/repair/BRANCH_LEDGER.md'
        module = lane_merge.ledger_module()
        self.assertEqual(module.run(self.root), 0)
        called = (self.ledger_directory / 'called.txt').read_text().splitlines()
        self.assertEqual(called[0], str(self.facts['canonical']))
        self.assertEqual(called[1], 'i8-go1273')
        self.assertEqual(called[2], str(output))
        self.assertEqual(output.read_text(), '# ledger\n')


if __name__ == '__main__':
    unittest.main()
