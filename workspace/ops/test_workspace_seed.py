"""Tests for ops/workspace_seed.py on a throwaway workspace: dry run, apply, idempotence, no overwrite.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_workspace_seed
"""
import contextlib
import hashlib
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path

OPS = Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import workspace_seed
from test_workspace_registry import build_fixture

SEEDED = ('work/WORKSPACE.json', 'work/lanes/main/LANE.json', 'work/lanes/repair/LANE.json',
          'work/asset_recovery/LANE.json', 'work/audit/LANE.json',
          'work/lanes/main/START_HERE.md', 'work/lanes/main/HANDOFF.md', 'work/lanes/main/QUEUE.md',
          'work/lanes/repair/QUEUE.md', 'work/audit/MERGES.md', 'ops/templates/lane/START_HERE.md',
          'ops/templates/task.md')


def run(root, *arguments):
    printed = io.StringIO()
    with contextlib.redirect_stdout(printed), contextlib.redirect_stderr(printed):
        status = workspace_seed.main(['--root', str(root), *arguments])
    return status, printed.getvalue()


def snapshot(root):
    found = {}
    for path in sorted(Path(root).rglob('*')):
        if not path.is_file() or '.git' in path.parts:
            continue
        relative = str(path.relative_to(root))
        found[relative] = hashlib.sha256(path.read_bytes()).hexdigest()
    return found


class SeedTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']

    def tearDown(self):
        self.temporary.cleanup()

    def test_the_default_is_a_dry_run_that_writes_nothing(self):
        before = snapshot(self.root)
        status, output = run(self.root)
        self.assertEqual(status, 0)
        self.assertIn('WOULD WRITE work/WORKSPACE.json', output)
        self.assertIn('WOULD WRITE work/lanes/main/LANE.json', output)
        self.assertIn('dry run:', output)
        self.assertFalse((self.root / 'work/WORKSPACE.json').exists())
        self.assertFalse((self.root / 'work/lanes').exists())
        self.assertEqual(snapshot(self.root), before)

    def test_apply_writes_the_registry_skeletons_and_templates(self):
        status, _ = run(self.root, '--apply')
        self.assertEqual(status, 0)
        for relative in SEEDED:
            self.assertTrue((self.root / relative).is_file(), relative)
        workspace = json.loads((self.root / 'work/WORKSPACE.json').read_text())
        self.assertEqual(workspace['schema_version'], 1)
        self.assertEqual(workspace['backend']['integration_tree'], 'work/backend_i11a')
        self.assertEqual(workspace['roadmap'], {'lane': 'main', 'phase': 'I11', 'phase_folder': 'work/i11'})
        self.assertEqual([entry['name'] for entry in workspace['lanes']], ['main', 'repair', 'asset', 'audit'])
        asset = json.loads((self.root / 'work/asset_recovery/LANE.json').read_text())
        self.assertEqual([series['prefix'] for series in asset['series']], ['ar', 'x'])
        self.assertEqual(asset['extra_folders'], ['work/asset_experimental'])
        self.assertEqual(asset['leads'][0]['who'], 'claude-opus')
        # dynamic layout keys are stripped from the registry; state.py regenerates them
        self.assertNotIn('current_handoff', workspace['layout']['paths'])
        self.assertNotIn('test_runtime', workspace['layout']['paths'])
        self.assertEqual(workspace['layout']['paths']['testing_guide'], 'ops/TESTING_GUIDE.md')

    def test_applying_twice_changes_nothing(self):
        run(self.root, '--apply')
        before = snapshot(self.root)
        status, output = run(self.root, '--apply')
        self.assertEqual(status, 0)
        self.assertIn('nothing to do', output)
        self.assertEqual(snapshot(self.root), before)

    def test_an_existing_file_is_never_overwritten(self):
        run(self.root, '--apply')
        workspace = self.root / 'work/WORKSPACE.json'
        workspace.write_text('{"hand": "edited"}\n')
        status, output = run(self.root, '--apply')
        self.assertEqual(status, 0)
        self.assertNotIn('work/WORKSPACE.json', output)
        self.assertEqual(workspace.read_text(), '{"hand": "edited"}\n')

    def test_queue_proposals_are_written_not_rows(self):
        run(self.root, '--apply')
        main = (self.root / 'work/lanes/main/QUEUE.seed.md').read_text()
        self.assertIn('LQ-01', main)
        self.assertNotIn('LQ-08', main)
        self.assertIn('proposal', main.lower())
        self.assertFalse((self.root / 'work/lanes/main/QUEUE.seed.md').read_text().startswith('| LQ-'))
        repair = (self.root / 'work/lanes/repair/QUEUE.seed.md').read_text()
        self.assertIn('first repair', repair)
        self.assertNotIn('finished repair', repair)

    def test_a_non_workspace_root_is_refused(self):
        empty = Path(self.temporary.name) / 'empty'
        empty.mkdir()
        status, output = run(empty)
        self.assertEqual(status, 2)
        self.assertIn('not a workspace root', output)

    def test_a_missing_source_writes_no_proposal(self):
        (self.root / 'work/LEAD_QUEUE.md').unlink()
        run(self.root, '--apply')
        self.assertFalse((self.root / 'work/lanes/main/QUEUE.seed.md').exists())


if __name__ == '__main__':
    unittest.main()
