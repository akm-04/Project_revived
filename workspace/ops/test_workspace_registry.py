"""Tests for ops/workspace_registry.py and state.py's registry/fallback modes, on a throwaway workspace.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_workspace_registry
"""
import contextlib
import fcntl
import hashlib
import io
import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

OPS = Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import state
import workspace_registry
import workspace_seed

LAYOUT = {
    'format': 'GXB_WORKSPACE_PATH_BINDINGS_V2',
    'scope': 'ADMINISTRATIVE_PATHS_ONLY_NOT_AUTHORITY_OR_LIFECYCLE',
    'rule': 'generated; never edit by hand',
    'current': {},
    'paths': {
        'sealed_passmap': 'outputs/gxb-backend-pass-802.0-passmap.zip',
        'authority_work_base': 'work/authority_p802',
        'working_backend': 'work/backend_i7c4_full/backend',
        'current_handoff': 'work/i11/START_HERE.md',
        'additional_materials': 'inputs/memory_bank/old/additional_materials.zip',
        'test_runtime': 'tmp/test-databases/dev (PostgreSQL dev cluster, port 55853, user postgres; ops/TESTING_GUIDE.md section 0)',
        'testing_guide': 'ops/TESTING_GUIDE.md',
    },
    'historical_paths': {'working_backend_archive': 'outputs/old.zip'},
    'preserved_work_dependencies': {'backend_i7c4_full': 'working product'},
}


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *arguments], capture_output=True, text=True, check=True).stdout.strip()


def commit(tree, name):
    (tree / name).write_text(name)
    git(tree, 'add', '-A')
    git(tree, '-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', name)
    return git(tree, 'rev-parse', 'HEAD')


def write_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, indent=2) + '\n')


def build_fixture(root):
    """A mini workspace: sealed authority, layout, phase inputs, checkpoint records, and canonical plus an
    integration worktree one commit ahead of the sealed head."""
    root = Path(root)
    for relative in ('work/backend_i7c4_full/backend', 'work/i11/passmap/inputs', 'work/audit', 'work/asset_recovery',
                     'work/asset_experimental', 'outputs', 'inputs/memory_bank', 'inputs/backend', 'tmp/locks',
                     'ops', 'checkpoints/active/I11'):
        (root / relative).mkdir(parents=True, exist_ok=True)
    canonical = root / 'work/backend_i7c4_full/backend'
    git(canonical, 'init', '-q', '-b', 'i8-go1273')
    (canonical / 'VERSION').write_text('v0.test\n')
    (canonical / 'migrations').mkdir()
    (canonical / 'migrations/00001_base.sql').write_text('select 1;\n')
    base = commit(canonical, 'base.txt')
    git(canonical, 'worktree', 'add', '-q', '-b', 'i11a', str(root / 'work/backend_i11a'))
    integration = root / 'work/backend_i11a'
    ahead = commit(integration, 'ahead.txt')

    sealed_zip = root / 'outputs/gxb-backend-pass-802.0-passmap.zip'
    sealed_zip.write_bytes(b'sealed passmap')
    write_json(root / 'outputs/gxb-backend-pass-802.0-passmap.complete.json',
               {'sha256': hashlib.sha256(sealed_zip.read_bytes()).hexdigest()})
    hot = root / 'work/authority_p802/hot'
    write_json(hot / 'records/frontier.json',
               {'node': 'I11A_CONTROL_CORE', 'stage': 'I11A_CONTROL_CORE', 'step': 'I11A_1_OTA', 'next_action': 'build'})
    write_json(hot / 'records/backend.json',
               {'head': base, 'branch': 'i8-go1273', 'version': 'v0.test', 'migration_head': '00001_base.sql',
                'uncommitted_changes': False})
    write_json(hot / 'ROUTES.json', {'nodes': {'I11A_CONTROL_CORE': 'stages.json'}})
    write_json(hot / 'records/roadmap/I11.json', {'nodes': {'I11A_CONTROL_CORE': {'status': 'ACTIVE'}}})
    write_json(hot / 'stages.json', {'nodes': {'I11A_CONTROL_CORE': {'status': 'ACTIVE'}}})
    write_json(root / 'work/i11/passmap/inputs/FRONTIER.json',
               {'node': 'I11A_CONTROL_CORE', 'stage': 'I11A_CONTROL_CORE', 'step': 'I11A_1_OTA',
                'next_action': 'build', 'summary': 'test'})
    write_json(root / 'work/i11/passmap/inputs/STAGES.json', {'I11A_CONTROL_CORE': {'status': 'ACTIVE'}})
    write_json(root / 'work/LATEST_I11_CHECKPOINT.json',
               {'checkpoint_id': 'r1-test', 'path': 'checkpoints/active/I11/gxb1-i11-r1-test.zip', 'sha256': 'a' * 64})
    write_json(root / 'work/LATEST_AUDIT_CHECKPOINT.json',
               {'checkpoint_id': 'a1-test', 'path': 'checkpoints/active/AUDIT/a1-test.zip', 'sha256': 'b' * 64})
    write_json(root / 'work/LATEST_ASSET_RECOVERY_CHECKPOINT.json',
               {'checkpoint_id': 'ar1-test', 'path': 'checkpoints/active/ASSET_RECOVERY/ar1-test.zip', 'sha256': 'c' * 64})
    write_json(root / 'work/LATEST_ASSET_EXPERIMENTAL_CHECKPOINT.json',
               {'checkpoint_id': 'x1-test', 'path': 'checkpoints/active/ASSET_EXPERIMENTAL/x1-test.zip', 'sha256': 'd' * 64})
    write_json(root / 'WORKSPACE_LAYOUT.json', LAYOUT)
    (root / 'CLAUDE.md').write_text('# fixture workspace\n')
    (root / 'START_HERE.md').write_text('# fixture\n')
    (root / 'work/LEAD_QUEUE.md').write_text(
        '# Lead queue\n\n| id | source | item | status | evidence |\n|---|---|---|---|---|\n'
        '| LQ-01 | O1 | first item | NEW | none |\n'
        '| LQ-08 | O1 | finished item | DONE | none |\n')
    (root / 'work/REPAIR_LANE_SEQUENCE.md').write_text(
        '# Repair\n\n1. OPEN  first repair\n18. DONE (i9-12) finished repair\n')
    (root / 'ops/TESTING_GUIDE.md').write_text('# Testing\n')
    return {'root': root, 'base': base, 'ahead': ahead, 'canonical': canonical, 'integration': integration}


def seed(root):
    with contextlib.redirect_stdout(io.StringIO()):
        status = workspace_seed.main(['--root', str(root), '--apply'])
    if status != 0:
        raise AssertionError(f'seeding failed with {status}')
    return workspace_registry.load(root)


def read(root, relative):
    return json.loads((Path(root) / relative).read_text())


def write(root, relative, data):
    (Path(root) / relative).write_text(json.dumps(data, indent=2) + '\n')


class RegistryValidationTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        seed(self.root)

    def tearDown(self):
        self.temporary.cleanup()

    def test_a_valid_seeded_registry_loads(self):
        registry = workspace_registry.load(self.root)
        self.assertEqual([lane.name for lane in registry.lanes], ['main', 'repair', 'asset', 'audit'])

    def test_a_bad_lane_name_is_refused(self):
        document = read(self.root, 'work/lanes/main/LANE.json')
        document['name'] = 'Bad'
        write(self.root, 'work/lanes/main/LANE.json', document)
        with self.assertRaises(workspace_registry.RegistryError) as raised:
            workspace_registry.load(self.root)
        self.assertIn('name is not [a-z]', str(raised.exception))

    def test_a_duplicate_prefix_is_refused(self):
        document = read(self.root, 'work/asset_recovery/LANE.json')
        document['series'][1]['prefix'] = 'ar'
        write(self.root, 'work/asset_recovery/LANE.json', document)
        with self.assertRaises(workspace_registry.RegistryError) as raised:
            workspace_registry.load(self.root)
        self.assertIn("prefix 'ar' is used by both", str(raised.exception))

    def test_an_unknown_who_is_refused(self):
        document = read(self.root, 'work/audit/LANE.json')
        document['leads'] = [{'who': 'claude-code', 'since': '2026-11-28T00:00:00Z'}]
        write(self.root, 'work/audit/LANE.json', document)
        with self.assertRaises(workspace_registry.RegistryError) as raised:
            workspace_registry.load(self.root)
        self.assertIn('claude-code', str(raised.exception))

    def test_a_missing_active_lane_folder_is_refused(self):
        shutil.rmtree(self.root / 'work/asset_experimental')
        with self.assertRaises(workspace_registry.RegistryError) as raised:
            workspace_registry.load(self.root)
        self.assertIn("folder 'work/asset_experimental' does not exist", str(raised.exception))

    def test_every_prefix_resolves(self):
        registry = workspace_registry.load(self.root)
        for tag, lane, prefix in [('r3', 'main', 'r'), ('rp3', 'repair', 'rp'), ('ar3', 'asset', 'ar'),
                                  ('x3', 'asset', 'x'), ('a3', 'audit', 'a')]:
            found_lane, series = registry.resolve_tag(tag)
            self.assertEqual((found_lane.name, series.prefix), (lane, prefix), tag)

    def test_a_tag_whose_letters_are_not_a_prefix_is_refused(self):
        registry = workspace_registry.load(self.root)
        for tag in ('rx3', 'r', 'r3x', 'z3'):
            with self.assertRaises(workspace_registry.RegistryError, msg=tag):
                registry.resolve_tag(tag)

    def test_legacy_lane_aliases_are_kept(self):
        registry = workspace_registry.load(self.root)
        lane_map = registry.lane_map()
        self.assertEqual(lane_map['asset-recovery'], ('ASSET_RECOVERY', 'work/asset_recovery'))
        self.assertEqual(lane_map['asset-experimental'], ('ASSET_EXPERIMENTAL', 'work/asset_experimental'))
        self.assertEqual(lane_map['audit'], ('AUDIT', 'work/audit'))


class StateModeTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']

    def tearDown(self):
        self.temporary.cleanup()

    def test_fallback_mode_uses_todays_literals_and_registry_mode_the_integration_tree(self):
        with patch.object(state, 'W', self.root):
            before = state.facts()
        self.assertEqual(before['backend']['path'], 'work/backend_i7c4_full/backend')
        self.assertEqual(before['backend']['head'], self.facts['base'])
        self.assertEqual(before['phase_workspace']['path'], 'work/i11')
        self.assertEqual(before['live_stage']['stage'], 'I11A_CONTROL_CORE')

        seed(self.root)
        with patch.object(state, 'W', self.root):
            after = state.facts()
        self.assertEqual(after['backend']['path'], 'work/backend_i11a')
        self.assertEqual(after['backend']['head'], self.facts['base'], 'the sealed head, not the integration head')
        self.assertEqual(after['sealed_backend']['head'], self.facts['base'])
        self.assertEqual(after['phase_workspace']['handoff'], 'work/lanes/main/HANDOFF.md')
        self.assertEqual(after['live_stage']['step'], 'I11A_1_OTA')
        self.assertEqual(after['checkpoint']['id'], 'r1-test')
        self.assertIn('asset-experimental', after['lanes'])

    def test_checked_output_has_no_integration_head(self):
        seed(self.root)
        with patch.object(state, 'W', self.root):
            current = state.facts()
            text = state.targets(current)[self.root / 'WORKSPACE_LAYOUT.json']
        self.assertNotIn(self.facts['ahead'], text)
        self.assertIn(self.facts['base'], text)


class LockTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.root = Path(self.temporary.name)
        (self.root / 'tmp/locks').mkdir(parents=True)

    def tearDown(self):
        self.temporary.cleanup()

    def test_a_held_lock_times_out_with_the_holder_line(self):
        path = self.root / 'tmp/locks/workspace.lock'
        with open(path, 'w') as handle:
            handle.write('owner 999999 phantom --write 2026-11-28T00:00:00Z\n')
            handle.flush()
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            with self.assertRaises(workspace_registry.LockTimeout) as raised:
                with workspace_registry.lock('workspace', 'codex', 0.1, self.root):
                    pass
        message = str(raised.exception)
        self.assertIn('timed out', message)
        self.assertIn('owner 999999 phantom', message)

    def test_a_free_lock_is_written_and_cleared(self):
        path = self.root / 'tmp/locks/integration.lock'
        with workspace_registry.lock('integration', 'sol', 1, self.root) as held:
            self.assertEqual(held, path)
            self.assertIn('sol ', path.read_text())
        self.assertEqual(path.read_text(), '')

    def lock_cli(self, *arguments):
        return subprocess.run([sys.executable, '-B', str(OPS / 'workspace_registry.py'), '--root', str(self.root),
                               'lock', 'integration', *arguments], capture_output=True, text=True)

    def test_the_lock_cli_runs_the_command_under_the_lock(self):
        path = self.root / 'tmp/locks/integration.lock'
        code = 'import pathlib, sys; sys.exit(0 if "sol " in pathlib.Path(sys.argv[1]).read_text() else 3)'
        completed = self.lock_cli('--who', 'sol', '--timeout', '5', '--', sys.executable, '-c', code, str(path))
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertEqual(path.read_text(), '')

    def test_the_lock_cli_refuses_on_timeout_with_the_holder_and_runs_nothing(self):
        path = self.root / 'tmp/locks/integration.lock'
        marker = self.root / 'ran.txt'
        with open(path, 'w') as handle:
            handle.write('owner 999999 phantom --write 2026-11-28T00:00:00Z\n')
            handle.flush()
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            code = 'open(__import__("sys").argv[1], "w").write("ran")'
            completed = self.lock_cli('--who', 'sol', '--timeout', '0.1', '--', sys.executable, '-c', code, str(marker))
        self.assertEqual(completed.returncode, 1)
        self.assertIn('timed out', completed.stderr)
        self.assertIn('owner 999999 phantom', completed.stderr)
        self.assertFalse(marker.exists())


if __name__ == '__main__':
    unittest.main()
