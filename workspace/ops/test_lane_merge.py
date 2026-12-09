"""Tests for ops/worktree_new.py, ops/lane_merge.py and ops/branch_ledger.py on a throwaway workspace.

Run: cd ops && PYTHONPATH=... ../../../.toolchain/bin/python3 -B -m unittest test_lane_merge
"""
import contextlib
import io
import json
import shlex
import subprocess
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

    def make_destination(self, lane='main', task='D1'):
        self.assertEqual(worktree_new.create(self.root, lane, task), 0)
        destination = self.root / 'work/leaves' / lane / task
        self.destination_head = commit(destination, f'{task}.txt')
        return destination

    def commit_text(self, tree, name, text):
        (tree / name).write_text(text)
        git(tree, 'add', '-A')
        git(tree, '-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', text)
        return git(tree, 'rev-parse', 'HEAD')

    def assert_nothing_merged(self, task='T1'):
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), self.facts['ahead'])
        self.assertNotIn(f'| {task} |', self.merges())

    def install_absorbing_hook(self, fail=False):
        """A pre-merge-commit hook that absorbs into the stage registry, as contract_manifest.py merge-hook does."""
        hooks = self.facts['canonical'] / '.git/hooks'
        hooks.mkdir(parents=True, exist_ok=True)
        source = self.root / 'hook-payload.txt'
        source.write_text('hook absorbed\n')
        script = hooks / 'pre-merge-commit'
        script.write_text(f"""#!/bin/sh
cp {shlex.quote(str(source))} {shlex.quote(str(self.registry_directory / 'hook.txt'))}
""" + ('exit 1\n' if fail else ''))
        script.chmod(0o755)
        git(self.facts['canonical'], 'config', 'core.hooksPath', str(hooks))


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

    def test_a_failing_vet_preserves_the_integration_merge_for_manual_review(self):
        self.make_leaf()
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_red,
                                              merge_check=MergeRecorder()), 1)
        merge_commit = git(self.integration, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.facts['ahead'])
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), merge_commit)
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertIn('pre-merge snapshot', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_failing_absorbing_check_that_changed_the_registry_preserves_both(self):
        self.make_leaf()
        check = MergeRecorder(absorb_status=1)

        def violate():
            (self.registry_directory / 'marker.txt').write_text('absorbed\n')
            (self.registry_directory / 'absorbed.txt').write_text('new\n')

        check.absorb_hook = violate
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 1)
        merge_commit = git(self.integration, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.facts['ahead'])
        self.assertEqual(git(self.integration, 'log', '-1', '--format=%s'), 'Merge main/T1: T1')
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), merge_commit)
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'absorbed\n')
        self.assertEqual((self.registry_directory / 'absorbed.txt').read_text(), 'new\n')
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertIn('pre-merge snapshot', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_failing_absorbing_check_preserves_the_merge_even_without_registry_changes(self):
        self.make_leaf()
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok,
                                              merge_check=MergeRecorder(absorb_status=1)), 1)
        merge_commit = git(self.integration, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.facts['ahead'])
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), merge_commit)
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_concurrent_registry_write_during_a_failing_absorption_is_preserved_exactly(self):
        self.make_leaf()
        check = MergeRecorder(absorb_status=1)
        check.absorb_hook = lambda: (self.registry_directory / 'concurrent.txt').write_bytes(b'theirs exactly\n')
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 1)
        self.assertEqual((self.registry_directory / 'concurrent.txt').read_bytes(), b'theirs exactly\n')
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertNotEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_pre_merge_hook_that_absorbs_contracts_does_not_fail_a_good_merge(self):
        self.make_leaf()
        self.install_absorbing_hook()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder()), 0)
        self.assertEqual((self.registry_directory / 'hook.txt').read_text(), 'hook absorbed\n')
        self.assertIn('| T1 |', self.merges())

    def test_a_failing_vet_after_hook_absorption_preserves_the_merge(self):
        self.make_leaf()
        self.install_absorbing_hook()
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_red, merge_check=MergeRecorder()), 1)
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertEqual(git(self.integration, 'log', '-1', '--format=%s'), 'Merge main/T1: T1')
        self.assertEqual((self.registry_directory / 'hook.txt').read_text(), 'hook absorbed\n')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_failing_merge_hook_does_not_erase_its_registry_write(self):
        self.make_leaf()
        self.install_absorbing_hook(fail=True)
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertEqual((self.registry_directory / 'hook.txt').read_text(), 'hook absorbed\n')
        self.assertIn('No abort or cleanup was attempted', str(raised.exception))
        self.assertIn('pre-merge snapshot', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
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


class IntoTaskTests(WorkspaceFixture):
    """Explicit same-lane task destinations: the default integration merge stays untouched and every doubt refuses."""

    def test_an_explicit_task_destination_merges_there_and_leaves_integration_alone(self):
        self.make_leaf()
        destination = self.make_destination()
        integration_head = git(self.integration, 'rev-parse', 'HEAD')
        check = MergeRecorder()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check, into_task='D1'), 0)

        self.assertEqual([call[3] for call in check.calls], [True, False])
        self.assertEqual(check.calls[0][2], self.destination_head)
        merge_commit = git(destination, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.destination_head)
        self.assertEqual(git(destination, 'log', '-1', '--format=%s'), 'Merge main/T1: T1')
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'main/D1'), merge_commit)
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), integration_head)
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'i11a'), integration_head)
        self.assertIn(f'| T1 | main/T1 | {self.leaf_head} | {merge_commit} | PASS | PASS | PASS | main/D1 |', self.merges())
        self.assertIn(f'merged {merge_commit} into main/D1', self.task_note())

    def test_a_dry_run_into_a_task_writes_nothing(self):
        self.make_leaf()
        destination = self.make_destination()
        check = MergeRecorder()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', dry_run=True, vet=vet_ok, merge_check=check,
                                          into_task='D1'), 0)
        self.assertEqual(len(check.calls), 1)
        self.assertEqual(check.calls[0][2], self.destination_head)
        self.assertEqual(git(destination, 'rev-parse', 'HEAD'), self.destination_head)
        self.assertNotIn('| T1 |', self.merges())

    def test_a_missing_destination_record_is_refused(self):
        self.make_leaf()
        destination = self.make_destination()
        (self.root / 'work/lanes/main/tasks/D1.md').unlink()
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        self.assertIn('missing', str(raised.exception))
        self.assertEqual(git(destination, 'rev-parse', 'HEAD'), self.destination_head)
        self.assert_nothing_merged()

    def test_a_destination_record_with_another_branch_is_refused(self):
        self.make_leaf()
        destination = self.make_destination()
        path = self.root / 'work/lanes/main/tasks/D1.md'
        path.write_text(path.read_text().replace('- branch: main/D1', '- branch: main/other'))
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        self.assertIn('records branch', str(raised.exception))
        self.assertEqual(git(destination, 'rev-parse', 'HEAD'), self.destination_head)
        self.assert_nothing_merged()

    def test_a_destination_record_without_a_branch_is_refused(self):
        self.make_leaf()
        self.make_destination()
        path = self.root / 'work/lanes/main/tasks/D1.md'
        path.write_text(path.read_text().replace('- branch: main/D1', '- branch:'))
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        self.assertIn('records no branch', str(raised.exception))
        self.assert_nothing_merged()

    def test_a_detached_destination_is_refused(self):
        self.make_leaf()
        destination = self.make_destination()
        git(destination, 'checkout', '-q', '--detach')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        self.assertIn('not a worktree registered', str(raised.exception))
        self.assert_nothing_merged()

    def test_a_dirty_destination_is_refused(self):
        self.make_leaf()
        destination = self.make_destination()
        (destination / 'scratch.txt').write_text('uncommitted\n')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        self.assertIn('dirty', str(raised.exception))
        self.assertEqual(git(destination, 'rev-parse', 'HEAD'), self.destination_head)
        self.assert_nothing_merged()

    def test_an_unregistered_destination_tree_is_refused(self):
        self.make_leaf()
        foreign = self.root / 'work/leaves/main/D2'
        foreign.mkdir(parents=True)
        subprocess.run(['git', '-C', str(foreign), 'init', '-q', '-b', 'main/D2'],
                       capture_output=True, text=True, check=True)
        (foreign / 'x.txt').write_text('x\n')
        subprocess.run(['git', '-C', str(foreign), 'add', '-A'], capture_output=True, text=True, check=True)
        subprocess.run(['git', '-C', str(foreign), '-c', 'user.name=t', '-c', 'user.email=t@t',
                        'commit', '-q', '-m', 'foreign'], capture_output=True, text=True, check=True)
        (self.root / 'work/lanes/main/tasks/D2.md').write_text(
            f'# D2\n\n- branch: main/D2\n- base commit: {self.facts["base"]}\n')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D2')
        self.assertIn('not a worktree registered', str(raised.exception))
        self.assert_nothing_merged()

    def test_the_source_cannot_be_its_own_destination(self):
        self.make_leaf()
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='T1')
        self.assertIn('same task', str(raised.exception))
        self.assert_nothing_merged()

    def test_an_invalid_destination_name_is_refused(self):
        self.make_leaf()
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='../escape')
        self.assertIn('not a plain name', str(raised.exception))
        self.assert_nothing_merged()

    def test_a_destination_that_moves_during_the_check_is_refused(self):
        self.make_leaf()
        destination = self.make_destination()
        check = MergeRecorder()
        check.dry_hook = lambda: commit(destination, 'moved.txt')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check, into_task='D1')
        self.assertIn('moved during the check', str(raised.exception))
        self.assertNotIn('| T1 |', self.merges())
        self.assertEqual(git(destination, 'log', '--format=%s', '-1'), 'moved.txt')

    def test_a_failing_dry_run_into_a_task_merges_nothing(self):
        self.make_leaf()
        destination = self.make_destination()
        self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(dry_status=1),
                                          into_task='D1'), 1)
        self.assertEqual(git(destination, 'rev-parse', 'HEAD'), self.destination_head)
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_failing_vet_keeps_the_task_destination_merge(self):
        self.make_leaf()
        destination = self.make_destination()
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_red,
                                              merge_check=MergeRecorder(), into_task='D1'), 1)
        merge_commit = git(destination, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.destination_head)
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'main/D1'), merge_commit)
        self.assertEqual(git(destination, 'status', '--porcelain'), '')
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_destination_commit_during_vet_is_preserved(self):
        self.make_leaf()
        destination = self.make_destination()

        def vet_moving(tree):
            commit(destination, 'raced.txt')
            return 1, 'vet failed'

        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_moving,
                                              merge_check=MergeRecorder(), into_task='D1'), 1)
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertIn('stays on main/D1', errors.getvalue())
        self.assertIn('Merge main/T1: T1', git(destination, 'log', '--format=%s'))
        self.assertIn('raced.txt', git(destination, 'log', '--format=%s'))
        self.assertNotIn('| T1 |', self.merges())

    def test_a_registry_change_during_vet_is_preserved(self):
        self.make_leaf()
        self.make_destination()

        def vet_concurrent(tree):
            (self.registry_directory / 'concurrent.txt').write_text('theirs\n')
            return 1, 'vet failed'

        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_concurrent,
                                              merge_check=MergeRecorder(), into_task='D1'), 1)
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertEqual((self.registry_directory / 'concurrent.txt').read_text(), 'theirs\n')
        self.assertEqual((self.registry_directory / 'marker.txt').read_text(), 'original\n')
        self.assertEqual(git(self.root / 'work/leaves/main/D1', 'log', '-1', '--format=%s'), 'Merge main/T1: T1')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_replaced_registry_during_vet_is_preserved(self):
        self.make_leaf()
        self.make_destination()

        def vet_replacing(tree):
            replacement = self.registry_directory.with_name('REGISTRY.replacement')
            replacement.mkdir()
            (replacement / 'theirs.txt').write_text('theirs\n')
            self.registry_directory.rename(self.registry_directory.with_name('REGISTRY.moved'))
            replacement.rename(self.registry_directory)
            return 1, 'vet failed'

        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_replacing,
                                              merge_check=MergeRecorder(), into_task='D1'), 1)
        self.assertIn('NOT rolled back', errors.getvalue())
        self.assertEqual((self.registry_directory / 'theirs.txt').read_text(), 'theirs\n')
        self.assertFalse((self.registry_directory / 'marker.txt').exists())
        self.assertEqual(git(self.root / 'work/leaves/main/D1', 'log', '-1', '--format=%s'), 'Merge main/T1: T1')

    def test_the_cli_forwards_into_task(self):
        self.make_leaf()
        self.make_destination()
        check = MergeRecorder()
        with patch.object(lane_merge, 'default_root', lambda: self.root), \
                patch.object(lane_merge, 'default_merge_check', lambda: check):
            self.assertEqual(lane_merge.main(['main', 'T1', '--dry-run', '--into-task', 'D1']), 0)
        self.assertEqual(len(check.calls), 1)
        self.assertEqual(check.calls[0][2], self.destination_head)


class Round2GuardTests(WorkspaceFixture):
    """Source ancestry, pinned source/destination, snapshot consistency and preserved-failure contracts."""

    def test_a_source_based_on_a_newer_unrelated_integration_commit_is_refused(self):
        self.make_destination()
        advanced = commit(self.integration, 'advanced.txt')
        self.assertEqual(worktree_new.create(self.root, 'main', 'T2', advanced), 0)
        leaf = self.root / 'work/leaves/main/T2'
        commit(leaf, 'T2.txt')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T2', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        message = str(raised.exception)
        self.assertIn('not an ancestor of destination', message)
        self.assertIn('main/D1', message)
        self.assertEqual(git(self.root / 'work/leaves/main/D1', 'rev-parse', 'HEAD'), self.destination_head)
        self.assertEqual(git(self.facts['canonical'], 'rev-parse', 'main/D1'), self.destination_head)
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), advanced)
        self.assertNotIn('| T2 |', self.merges())

    def test_a_source_that_imported_a_later_integration_merge_is_refused(self):
        self.make_destination()
        leaf = self.make_leaf()
        advanced = commit(self.integration, 'advanced.txt')
        git(leaf, '-c', 'user.name=t', '-c', 'user.email=t@t', 'merge', '--no-ff', '--no-edit', advanced)
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        message = str(raised.exception)
        self.assertIn('contains merge commit', message)
        self.assertIn('main/T1', message)
        self.assertEqual(git(self.root / 'work/leaves/main/D1', 'rev-parse', 'HEAD'), self.destination_head)
        self.assertNotIn('| T1 |', self.merges())

    def test_a_default_merge_refuses_a_source_that_imported_another_branch(self):
        leaf = self.make_leaf()
        advanced = commit(self.integration, 'advanced.txt')
        git(leaf, '-c', 'user.name=t', '-c', 'user.email=t@t', 'merge', '--no-ff', '--no-edit', advanced)
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('contains merge commit', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), advanced)
        self.assertNotIn('| T1 |', self.merges())

    def test_a_registry_write_during_the_snapshot_copy_is_refused_before_merging(self):
        self.make_leaf()
        real = lane_merge.snapshot_registry

        def copying(root, directory):
            snapshot = real(root, directory)
            (self.registry_directory / 'concurrent.txt').write_text('theirs\n')
            return snapshot

        with patch.object(lane_merge, 'snapshot_registry', copying):
            with self.assertRaises(lane_merge.MergeError) as raised:
                lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('changed while its merge snapshot was copied', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertEqual((self.registry_directory / 'concurrent.txt').read_text(), 'theirs\n')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_replaced_registry_during_the_snapshot_copy_is_refused_before_merging(self):
        self.make_leaf()
        real = lane_merge.snapshot_registry

        def copying(root, directory):
            snapshot = real(root, directory)
            directory.rename(directory.with_name('REGISTRY.moved'))
            directory.mkdir()
            (directory / 'registry.json').write_text('{"stage": "I11A_CONTROL_CORE"}\n')
            return snapshot

        with patch.object(lane_merge, 'snapshot_registry', copying):
            with self.assertRaises(lane_merge.MergeError) as raised:
                lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('changed while its merge snapshot was copied', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertEqual((self.registry_directory / 'registry.json').read_text(),
                         '{"stage": "I11A_CONTROL_CORE"}\n')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_missing_registry_is_reported_without_a_traceback(self):
        self.make_leaf()
        missing = self.registry_directory.with_name('MISSING_REGISTRY')
        with patch.object(lane_merge, 'stage_registry', lambda root, registry: missing):
            with self.assertRaises(lane_merge.MergeError) as raised:
                lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('cannot read contract registry', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertNotIn('| T1 |', self.merges())

    def test_a_destination_commit_during_the_snapshot_copy_is_refused_before_merging(self):
        self.make_leaf()
        real = lane_merge.snapshot_registry

        def copying(root, directory):
            snapshot = real(root, directory)
            commit(self.integration, 'during-snapshot.txt')
            return snapshot

        with patch.object(lane_merge, 'snapshot_registry', copying):
            with self.assertRaises(lane_merge.MergeError) as raised:
                lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('moved during the checks', str(raised.exception))
        self.assertEqual(git(self.integration, 'log', '-1', '--format=%s'), 'during-snapshot.txt')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_merge_that_lands_on_a_moved_destination_is_preserved(self):
        self.make_leaf()
        real = lane_merge.destination_state
        raced = []

        def skipping(root, registry, destination, expected):
            problems = real(root, registry, destination, expected)
            if expected == self.facts['ahead'] and not raced:
                raced.append(commit(self.integration, 'raced-before-merge.txt'))
                return []
            return problems

        errors = io.StringIO()
        with patch.object(lane_merge, 'destination_state', skipping), contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder()), 1)
        self.assertIn('landed on a different destination', errors.getvalue())
        self.assertIn('first parent', errors.getvalue())
        self.assertIn('raced-before-merge.txt', git(self.integration, 'log', '--format=%s'))
        self.assertIn('Merge main/T1: T1', git(self.integration, 'log', '--format=%s'))
        self.assertNotIn('| T1 |', self.merges())

    def test_a_source_that_moves_during_vet_is_not_absorbed_and_the_merge_is_preserved(self):
        leaf = self.make_leaf()
        check = MergeRecorder()

        def vet_moving(tree):
            commit(leaf, 'moved-during-vet.txt')
            return 0, ''

        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_moving, merge_check=check), 1)
        self.assertEqual(len(check.calls), 1)
        merge_commit = git(self.integration, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.facts['ahead'])
        self.assertIn('the source moved after the merge', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_source_that_moves_during_absorption_preserves_the_merge(self):
        leaf = self.make_leaf()
        check = MergeRecorder()
        check.absorb_hook = lambda: commit(leaf, 'moved-during-absorption.txt')
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 1)
        self.assertEqual(len(check.calls), 2)
        merge_commit = git(self.integration, 'rev-parse', 'HEAD')
        self.assertNotEqual(merge_commit, self.facts['ahead'])
        self.assertIn('source moved during absorption', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_destination_that_moves_after_absorption_preserves_the_merge(self):
        self.make_leaf()
        check = MergeRecorder()
        check.absorb_hook = lambda: commit(self.integration, 'destination-after-absorption.txt')
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors):
            self.assertEqual(lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=check), 1)
        self.assertEqual(git(self.integration, 'log', '-1', '--format=%s'), 'destination-after-absorption.txt')
        self.assertIn('destination moved during absorption', errors.getvalue())
        self.assertNotIn('| T1 |', self.merges())

    def test_a_conflicted_merge_is_left_in_progress_with_diagnostics(self):
        leaf = self.make_leaf()
        destination = self.make_destination()
        self.commit_text(leaf, 'shared.txt', 'source\n')
        self.commit_text(destination, 'shared.txt', 'destination\n')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder(), into_task='D1')
        message = str(raised.exception)
        self.assertIn('No abort or cleanup was attempted', message)
        self.assertIn('in progress', message)
        self.assertNotIn('back at', message)
        merge_head = subprocess.run(['git', '-C', str(destination), 'rev-parse', '--verify', '--quiet', 'MERGE_HEAD'],
                                    capture_output=True, text=True)
        self.assertEqual(merge_head.returncode, 0)
        self.assertNotEqual(git(destination, 'status', '--porcelain'), '')
        self.assertNotIn('| T1 |', self.merges())

    def test_a_dirty_source_leaf_is_refused(self):
        leaf = self.make_leaf()
        (leaf / 'scratch.txt').write_text('uncommitted\n')
        with self.assertRaises(lane_merge.MergeError) as raised:
            lane_merge.merge(self.root, 'main', 'T1', vet=vet_ok, merge_check=MergeRecorder())
        self.assertIn('source', str(raised.exception))
        self.assertIn('dirty', str(raised.exception))
        self.assertEqual(git(self.integration, 'rev-parse', 'HEAD'), self.facts['ahead'])
        self.assertNotIn('| T1 |', self.merges())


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
