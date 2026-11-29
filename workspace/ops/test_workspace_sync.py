"""Tests for ops/workspace_sync.py and state.py --write/--check on a throwaway workspace.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_workspace_sync
"""
import contextlib
import importlib.util
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

OPS = Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import state
import workspace_registry
import workspace_sync
from test_workspace_registry import build_fixture, seed


class SyncTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        seed(self.root)

    def tearDown(self):
        self.temporary.cleanup()

    def sync(self, *arguments):
        printed = io.StringIO()
        with patch.object(state, 'W', self.root), patch.object(workspace_sync, 'W', self.root), \
             contextlib.redirect_stdout(printed):
            status = workspace_sync.main(list(arguments))
        return status, printed.getvalue()

    def test_write_generates_every_checked_target(self):
        status, output = self.sync('--write')
        self.assertEqual(status, 0, output)
        self.assertIn('generated', (self.root / 'work/LANES.md').read_text().lower())
        self.assertTrue((self.root / 'ops/workspace_paths.json').is_file())
        self.assertTrue((self.root / 'ops/workspace_paths.py').is_file())
        self.assertTrue((self.root / 'ops/workspace_paths.sh').is_file())
        self.assertIn('workspace_sync:begin', (self.root / 'work/lanes/main/START_HERE.md').read_text())
        self.assertTrue((self.root / 'work/backend').is_symlink())
        self.assertEqual(os.readlink(self.root / 'work/backend'), 'backend_i11a')
        self.assertIn('Live stage: I11A_CONTROL_CORE/I11A_1_OTA', (self.root / 'CLAUDE.md').read_text())

    def test_ensure_writes_nothing_when_clean(self):
        status, _ = self.sync('--write')
        self.assertEqual(status, 0)
        status, output = self.sync('--ensure')
        self.assertEqual(status, 0)
        self.assertIn('clean', output)
        self.assertNotIn('WROTE', output)

    def test_ensure_reads_facts_under_the_workspace_lock(self):
        self.assertEqual(self.sync('--write')[0], 0)
        real_lock = workspace_registry.lock

        @contextlib.contextmanager
        def changing(name, who, timeout, root=None):
            path = self.root / 'work/WORKSPACE.json'
            workspace = json.loads(path.read_text())
            workspace['test_cluster']['port'] = 55999
            path.write_text(json.dumps(workspace, indent=2) + '\n')
            with real_lock(name, who, timeout, root):
                yield

        with patch.object(workspace_registry, 'lock', changing):
            status, output = self.sync('--ensure')
        self.assertEqual(status, 0, output)
        self.assertIn('55999', (self.root / 'ops/workspace_paths.sh').read_text())

    def test_paths_outside_the_workspace_are_absolute(self):
        outside = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, outside, ignore_errors=True)
        registry = workspace_registry.load(self.root)
        registry.workspace['backend']['integration_tree'] = outside
        with patch.object(state, 'W', self.root):
            facts = state.facts()
            python_text = state._paths_python(facts, registry)
            shell_text = state._paths_shell(facts, registry)
        self.assertIn(f'INTEGRATION_TREE = Path({outside!r})', python_text)
        self.assertIn(f'GXB_BACKEND:={outside}', shell_text)

    def test_doctor_reports_a_missing_queue_done(self):
        self.assertEqual(self.sync('--write')[0], 0)
        (self.root / 'work/lanes/main/QUEUE_DONE.md').unlink()
        status, output = self.sync('--doctor')
        self.assertEqual(status, 1)
        self.assertIn('QUEUE_DONE.md', output)

    def test_doctor_scans_rulings_for_dead_paths(self):
        self.assertEqual(self.sync('--write')[0], 0)
        (self.root / 'work/RULINGS.md').write_text('see work/lanes.json for the old structure\n')
        status, output = self.sync('--doctor')
        self.assertIn('work/RULINGS.md names a missing path', output)

    def test_doctor_warns_a_merged_leaf_past_expiry(self):
        self.assertEqual(self.sync('--write')[0], 0)
        subprocess.run(['git', '-C', str(self.facts['canonical']), 'worktree', 'add', '-q', '-b', 'main/T1',
                        str(self.root / 'work/leaves/main/T1'), 'i11a'], check=True, capture_output=True)
        path = self.root / 'work/WORKSPACE.json'
        workspace = json.loads(path.read_text())
        workspace['budgets']['worktree_expiry_days'] = 0
        path.write_text(json.dumps(workspace, indent=2) + '\n')
        status, output = self.sync('--doctor')
        self.assertIn('merged leaf work/leaves/main/T1', output)

    def test_check_detects_drift(self):
        self.sync('--write')
        status, _ = self.sync('--check')
        self.assertEqual(status, 0)
        (self.root / 'work/LANES.md').write_text('edited by hand\n')
        status, output = self.sync('--check')
        self.assertEqual(status, 1)
        self.assertIn('STALE', output)
        self.assertIn('work/LANES.md', output)

    def test_check_detects_a_missing_paths_file(self):
        self.sync('--write')
        (self.root / 'ops/workspace_paths.py').unlink()
        status, output = self.sync('--check')
        self.assertEqual(status, 1)
        self.assertIn('ops/workspace_paths.py', output)

    def test_a_backend_link_drift_is_reported(self):
        self.sync('--write')
        (self.root / 'work/backend').unlink()
        (self.root / 'work/backend').mkdir()
        status, output = self.sync('--check')
        self.assertEqual(status, 1)
        self.assertIn('backend is not a symlink', output)

    def test_paths_shell_keeps_an_exported_value(self):
        self.sync('--write')
        script = f'export GXB_BACKEND=/custom/backend; . {self.root}/ops/workspace_paths.sh; printf %s "$GXB_BACKEND"'
        result = subprocess.run(['bash', '-c', script], capture_output=True, text=True, check=True)
        self.assertEqual(result.stdout, '/custom/backend')
        script = (f'. {self.root}/ops/workspace_paths.sh; '
                  f'printf %s:%s:%s "$GXB_BACKEND" "$GXB_TEST_PGPORT" "$GXB_TEST_PGHOST"')
        result = subprocess.run(['bash', '-c', script], capture_output=True, text=True, check=True)
        self.assertEqual(result.stdout, f'{self.root}/work/backend_i11a:55853:{self.root}/tmp/test-databases/dev')

    def test_state_write_and_check_agree_with_the_sync_cli(self):
        with patch.object(state, 'W', self.root), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(state.main(['--write']), 0)
            self.assertEqual(state.main(['--check']), 0)
            (self.root / 'work/LANES.md').write_text('drift\n')
            self.assertEqual(state.main(['--check']), 1)

    def test_doctor_is_green_on_a_seeded_workspace(self):
        self.sync('--write')
        status, output = self.sync('--doctor')
        self.assertEqual(status, 0, output)
        self.assertNotIn('FAIL:', output)

    def test_doctor_reports_a_stale_lock(self):
        self.sync('--write')
        (self.root / 'tmp/locks/workspace.lock').write_text('owner 999999 dead --write 2026-11-28T00:00:00Z\n')
        status, output = self.sync('--doctor')
        self.assertEqual(status, 1)
        self.assertIn('stale lock workspace.lock', output)
        self.assertIn('rm tmp/locks/workspace.lock', output)

    def test_doctor_ignores_trailing_punctuation_on_a_path(self):
        self.sync('--write')
        (self.root / 'work/RULINGS.md').write_text('See work/LEAD_QUEUE.md. Also see work/absent.md.\n')
        status, output = self.sync('--doctor')
        self.assertNotIn('names a missing path: work/LEAD_QUEUE.md', output)
        self.assertIn('names a missing path: work/absent.md', output)

    def test_doctor_globs_a_brace_or_star_placeholder(self):
        self.sync('--write')
        (self.root / 'work/RULINGS.md').write_text(
            'See ops/workspace_paths.{sh,py}, ops/workspace_paths.* and work/backend_audit_a<NNN>.\n')
        status, output = self.sync('--doctor')
        self.assertNotIn('names a missing path: ops/workspace_paths', output)
        self.assertNotIn('backend_audit_a', output)

    def test_doctor_warns_when_a_path_pattern_matches_nothing(self):
        self.sync('--write')
        (self.root / 'work/RULINGS.md').write_text('See work/absent_{a,b}.\n')
        status, output = self.sync('--doctor')
        self.assertIn('names a missing path: work/absent_*', output)

    def test_doctor_reports_the_ops_mirror_as_info(self):
        self.sync('--write')
        mirror = self.root / 'inputs/ops_mirror'
        mirror.mkdir(parents=True, exist_ok=True)
        (mirror / 'drifted.md').write_text('old copy\n')
        status, output = self.sync('--doctor')
        self.assertIn('INFO: inputs/ops_mirror differs from ops/', output)
        self.assertNotIn('WARN: inputs/ops_mirror', output)

    def test_doctor_reports_the_compatibility_cluster_symlink_as_info(self):
        self.sync('--write')
        clusters = self.root / 'tmp/test-databases'
        old_name = 'i853' + '_dev'
        (clusters / 'dev').mkdir(parents=True)
        (clusters / old_name).symlink_to('dev')
        status, output = self.sync('--doctor')
        self.assertIn(f'INFO: tmp/test-databases/{old_name} is a compatibility symlink', output)
        self.assertNotIn('WARN: postgres cluster outside the registered test cluster', output)

    def test_doctor_warns_a_cluster_outside_the_registry(self):
        self.sync('--write')
        (self.root / 'tmp/test-databases/other').mkdir(parents=True)
        status, output = self.sync('--doctor')
        self.assertIn('WARN: postgres cluster outside the registered test cluster: tmp/test-databases/other', output)

    def test_large_file_scan_skips_pruned_directories(self):
        self.sync('--write')
        big = b'x' * (1000 ** 2 + 1)
        (self.root / 'work/audit/node_modules').mkdir()
        (self.root / 'work/audit/node_modules/big.bin').write_bytes(big)
        (self.root / 'work/audit/big.bin').write_bytes(big)
        status, output = self.sync('--doctor')
        self.assertNotIn('node_modules/big.bin', output)
        self.assertIn('large file in a lane folder: work/audit/big.bin', output)

    def test_large_file_scan_skips_a_registered_worktree(self):
        self.sync('--write')
        worktree = self.root / 'work/audit/nested'
        subprocess.run(['git', '-C', str(self.facts['canonical']), 'worktree', 'add', '-q', '-b', 'audit/nested',
                        str(worktree)], check=True, capture_output=True)
        (worktree / 'big.bin').write_bytes(b'x' * (1000 ** 2 + 1))
        status, output = self.sync('--doctor')
        self.assertNotIn('nested/big.bin', output)

    def test_large_file_scan_reports_a_truncated_scan_as_info(self):
        self.sync('--write')
        with patch.object(workspace_sync, 'LARGE_SCAN_ENTRY_CAP', 0):
            status, output = self.sync('--doctor')
        self.assertIn('INFO: large-file scan stopped after', output)

    def test_doctor_warns_when_the_budget_is_exceeded(self):
        self.sync('--write')
        (self.root / 'tmp/scratch.bin').write_bytes(b'x' * (2 * 1000 ** 2))
        self.set_budget('tmp_gb', 0.001)
        status, output = self.sync('--doctor')
        self.assertIn('WARN: tmp/ uses', output)
        self.assertIn('over the 0.001 GB budget', output)

    def test_doctor_reports_an_incomplete_budget_scan_as_info(self):
        self.sync('--write')
        self.set_budget('tmp_gb', 0.001)
        with patch.object(workspace_sync, '_du_bytes', return_value=None):
            status, output = self.sync('--doctor')
        self.assertIn('INFO: tmp/ size check incomplete', output)
        self.assertNotIn('WARN: tmp/ uses', output)

    def test_du_bytes_measures_the_directory_and_honours_the_deadline(self):
        self.sync('--write')
        (self.root / 'tmp/measured.bin').write_bytes(b'x' * 1000)
        self.assertTrue(workspace_sync._du_bytes(self.root / 'tmp', time.monotonic() + 10))
        self.assertIsNone(workspace_sync._du_bytes(self.root / 'tmp', time.monotonic() - 1))

    def set_budget(self, key, value):
        path = self.root / 'work/WORKSPACE.json'
        workspace = json.loads(path.read_text())
        workspace['budgets'][key] = value
        path.write_text(json.dumps(workspace, indent=2) + '\n')


class ShellSourcingTests(unittest.TestCase):
    """A ported shell script sources ops/workspace_paths.sh when it exists; fallback keeps today's literal."""

    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        seed(self.root)
        (self.root / 'ops/testing').mkdir(parents=True, exist_ok=True)
        shutil.copy(OPS / 'testing/goenv.sh', self.root / 'ops/testing/goenv.sh')

    def tearDown(self):
        self.temporary.cleanup()

    def generate_paths(self):
        printed = io.StringIO()
        with patch.object(state, 'W', self.root), patch.object(workspace_sync, 'W', self.root), \
                contextlib.redirect_stdout(printed):
            self.assertEqual(workspace_sync.main(['--write']), 0, printed.getvalue())

    def goenv(self, exported=None):
        script = (f'. {self.root}/ops/testing/goenv.sh >/dev/null 2>&1; '
                  f'printf %s:%s:%s "$PWD" "$GXB_TEST_PGPORT" "$GXB_TEST_PGHOST"')
        environment = {key: value for key, value in os.environ.items()
                       if key not in ('GXB_BACKEND', 'GXB_TEST_PGPORT', 'GXB_TEST_PGHOST', 'GXB_W')}
        environment.update(exported or {})
        result = subprocess.run(['bash', '-c', script], capture_output=True, text=True, env=environment)
        self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout

    def test_registry_mode_resolves_the_integration_tree_and_cluster(self):
        self.generate_paths()
        self.assertEqual(self.goenv(), f'{self.root}/work/backend_i11a:55853:{self.root}/tmp/test-databases/dev')

    def test_an_exported_backend_wins(self):
        self.generate_paths()
        exported = str(self.root / 'work/backend_i7c4_full/backend')
        self.assertEqual(self.goenv({'GXB_BACKEND': exported}), f'{exported}:55853:{self.root}/tmp/test-databases/dev')

    def test_fallback_mode_uses_the_literal_backend(self):
        (self.root / 'work/WORKSPACE.json').unlink()
        self.assertFalse((self.root / 'ops/workspace_paths.sh').exists())
        self.assertTrue(self.goenv().startswith(f'{self.root}/work/backend_i7c4_full/backend:'))


class ProbeClusterLocationTests(unittest.TestCase):
    """ops/testing/ssi_escalation_probe.py takes the cluster from env, the paths module, or the literal."""

    def setUp(self):
        path = OPS / 'testing/ssi_escalation_probe.py'
        spec = importlib.util.spec_from_file_location('ssi_escalation_probe', path)
        self.probe = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.probe)

    def test_environment_wins(self):
        with patch.dict(os.environ, {'GXB_TEST_PGHOST': '/by/env', 'GXB_TEST_PGPORT': '55999'}, clear=False):
            self.assertEqual(self.probe.cluster_location(), ('/by/env', 55999))

    def test_fallback_mode_uses_the_literal(self):
        with patch.dict(os.environ, {}, clear=True), \
                patch.object(self.probe, '__file__', str(OPS / 'testing/ssi_escalation_probe.py')):
            self.assertEqual(self.probe.cluster_location(), (self.probe.FALLBACK_SOCKET, self.probe.FALLBACK_PORT))

    def test_registry_mode_reads_the_generated_paths_module(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / 'ops').mkdir()
            (root / 'ops/workspace_paths.py').write_text(
                "TEST_PGHOST = '/from/registry'\nTEST_PGPORT = 55853\n")
            sys.modules.pop('workspace_paths', None)
            with patch.dict(os.environ, {}, clear=True), \
                    patch.object(self.probe, '__file__', str(root / 'ops/testing/ssi_escalation_probe.py')):
                self.assertEqual(self.probe.cluster_location(), ('/from/registry', 55853))
            sys.modules.pop('workspace_paths', None)


class OldClusterNameTest(unittest.TestCase):
    def test_ops_no_longer_names_the_old_cluster(self):
        ops = Path(__file__).resolve().parent
        old_name = 'i853' + '_dev'
        hits = [str(path.relative_to(ops)) for path in ops.rglob('*')
                if path.is_file() and path.suffix in ('.py', '.sh', '.md', '.json') and '.pre_' not in path.name
                and old_name in path.read_text(errors='replace')]
        self.assertEqual(hits, [])


if __name__ == '__main__':
    unittest.main()
