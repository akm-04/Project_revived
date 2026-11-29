"""Tests for the backend identity of the contract tools, checkpoint bundle, package scripts and seal (spec 1.1, R3-3/4/14/17/18/33).

A registry-mode fixture builds an integration worktree two commits ahead of the sealed head; fallback mode keeps the
sealed frontier and records the sealed head too (spec 1.1, audit L6). Run: cd ops && ../.toolchain/bin/python3 -B -m
unittest test_backend_identity
"""
import contextlib
import importlib.util
import io
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

OPS = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import checkpoint
import contract_index
import contract_manifest
import contract_registry
import state

from test_workspace_registry import build_fixture, seed

def project_toolchain():
    for parent in [OPS, *OPS.parents]:
        if (parent / '.toolchain/bin/python3').is_file():
            return parent / '.toolchain'
    raise RuntimeError('no .toolchain/bin/python3 above ops/')


TOOLCHAIN = project_toolchain()
PHASE = 'I11A_CONTROL_CORE'


def write_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, indent=2) + '\n')


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *arguments], capture_output=True, text=True, check=True).stdout.strip()


def commit_files(tree, files):
    for relative, content in files.items():
        path = tree / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
    git(tree, 'add', '-A')
    git(tree, '-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', 'change')
    return git(tree, 'rev-parse', 'HEAD')


class BackendIdentityFixture(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.temporary.name)
        fixture = build_fixture(self.root)
        self.base = fixture['base']
        self.canonical = fixture['canonical']
        self.integration = fixture['integration']
        self.ahead_one = fixture['ahead']
        self.ahead_two = commit_files(self.integration, {'ahead_two.txt': 'two\n'})
        hot = self.root / 'work/authority_p802/hot'
        write_json(hot / 'records/contracts.json', {'contracts': {}})
        write_json(hot / 'records/contract_scope.json', {'bindings': {}, 'path_bindings': {}, 'kinds': {}})
        (hot / '00_PASSMAP').mkdir(parents=True, exist_ok=True)
        (hot / 'cold/ARCHIVE/HOT_P763/00_PASSMAP').mkdir(parents=True, exist_ok=True)
        write_json(hot / 'GENERATION.json', {'schema_version': 2})
        write_json(self.root / 'outputs/gxb-backend-pass-802.0-passmap.complete.json',
                   {'sha256': state.sha256(self.root / 'outputs/gxb-backend-pass-802.0-passmap.zip')})

    def tearDown(self):
        self.temporary.cleanup()

    def patched(self, backend=None):
        stack = contextlib.ExitStack()
        stack.enter_context(patch.object(state, 'W', self.root))
        for module in (contract_registry, contract_manifest, contract_index):
            stack.enter_context(patch.object(module, 'ROOT', self.root))
        stack.enter_context(patch.object(contract_index, 'INDEX', self.root / 'tmp/fleet_contracts/CONTRACTS_CURRENT.md'))
        stack.enter_context(patch.object(contract_index, 'DOCUMENTS', self.root / 'tmp/fleet_contracts/CONTRACT_DOCUMENTS.txt'))
        stack.enter_context(patch.object(checkpoint, 'W', self.root))
        if backend is not None:
            stack.enter_context(patch.object(state, 'BACKEND', backend))
        return stack

    def open_stage(self, stage, *extra):
        (self.root / 'work/i11/stages' / stage / 'contracts').mkdir(parents=True, exist_ok=True)
        printed = io.StringIO()
        argv = ['contract_registry.py', 'open', stage, *extra]
        with self.patched(), patch.object(sys, 'argv', argv), contextlib.redirect_stdout(printed):
            status = contract_registry.main()
        self.assertEqual(status, 0, printed.getvalue())
        return contract_registry.load(self.root / 'work/i11/stages' / stage / 'REGISTRY')


class OpenIdentityTests(BackendIdentityFixture):
    def test_open_records_the_sealed_head_not_the_integration_head(self):
        seed(self.root)
        self.assertNotEqual(self.ahead_two, self.base)
        registry = self.open_stage(PHASE)
        self.assertEqual(registry['base_commit'], self.base)
        self.assertEqual(registry['base_seal'], 802)

    def test_open_base_commit_override_wins(self):
        seed(self.root)
        registry = self.open_stage(PHASE, '--base-commit', self.ahead_one)
        self.assertEqual(registry['base_commit'], self.ahead_one)

    def test_default_tree_is_the_integration_tree(self):
        seed(self.root)
        stage_registry = self.root / 'work/i11/stages' / PHASE / 'REGISTRY'
        stage_registry.mkdir(parents=True)
        write_json(stage_registry / 'registry.json', {'integration': str(self.integration)})
        with self.patched(backend=self.canonical):
            self.assertEqual(contract_manifest.default_tree().resolve(), self.integration.resolve())
            self.assertEqual(contract_manifest.registry_for(), stage_registry)


class RegistryForTests(BackendIdentityFixture):
    def test_state_applies_the_registry_integration_tree_as_the_backend(self):
        seed(self.root)
        original_backend, original_lanes = state.BACKEND, state.LANES
        try:
            with patch.object(state, 'W', self.root):
                state._apply_import_registry()
                self.assertEqual(state.BACKEND.resolve(), self.integration.resolve())
        finally:
            state.BACKEND, state.LANES = original_backend, original_lanes

    def test_registry_mode_reads_the_current_phase_frontier(self):
        seed(self.root)
        write_json(self.root / 'work/i11/passmap/inputs/FRONTIER.json',
                   {'node': 'I11A_LIVE', 'stage': 'I11A_LIVE', 'step': 'I11A_1_OTA'})
        with self.patched():
            self.assertEqual(state.working_stage(state.facts()), 'I11A_LIVE')
            self.assertEqual(contract_manifest.registry_for(), self.root / 'work/i11/stages/I11A_LIVE/REGISTRY')

    def test_registry_mode_refuses_without_a_live_stage(self):
        seed(self.root)
        (self.root / 'work/i11/passmap/inputs/FRONTIER.json').unlink()
        with self.patched():
            facts = state.facts()
            with self.assertRaises(SystemExit) as caught:
                state.working_stage(facts)
        self.assertIn('FRONTIER.json missing or has no stage', str(caught.exception))

    def test_fallback_mode_keeps_the_sealed_frontier_and_the_sealed_head(self):
        write_json(self.root / 'work/i11/passmap/inputs/FRONTIER.json',
                   {'node': 'I11A_LIVE', 'stage': 'I11A_LIVE', 'step': 'I11A_1_OTA'})
        moved = commit_files(self.canonical, {'moved.txt': 'moved\n'})
        self.assertNotEqual(moved, self.base)
        with self.patched(backend=self.canonical), contextlib.redirect_stdout(io.StringIO()):
            facts = state.facts()
            self.assertEqual(state.working_stage(facts), PHASE)
            self.assertEqual(contract_manifest.registry_for(), self.root / 'work/i11/stages' / PHASE / 'REGISTRY')
            self.assertEqual(contract_manifest.default_tree().resolve(), self.canonical.resolve())
            registry = self.open_stage(PHASE)
        self.assertEqual(registry['base_commit'], self.base)


class SealCheckIdentityTests(BackendIdentityFixture):
    def test_seal_check_checks_the_integration_tree_from_the_sealed_head(self):
        tree = self.root / 'identity_tree'
        tree.mkdir()
        git(tree, 'init', '-q', '-b', 'main')
        base = commit_files(tree, {
            'docs/architecture/system_map/systems/ota.json': json.dumps({'name': 'ota', 'mids': [], 'tables': {'owned': []}}),
            'internal/application/ota/base.go': 'package ota\n'})
        commit_files(tree, {'internal/application/ota/one.go': 'package ota\n'})
        commit_files(tree, {'internal/application/ota/two.go': 'package ota\n'})
        hot = self.root / 'work/authority_p802/hot'
        stage_contracts = self.root / 'stage_contracts'
        stage_contracts.mkdir()
        directory = self.root / 'REGISTRY'
        contract_registry.open_registry(directory, 802, hot, self.root / 'empty_inputs', stage_contracts, PHASE, base_commit=base)
        write_json(directory / 'verdicts.json', {})
        (tree / 'docs/i11').mkdir(parents=True)
        facts = {'phase_workspace': {'path': 'work/i11'}, 'frontier': {'stage': PHASE, 'step': 'I11A_1_OTA'}}
        printed = io.StringIO()
        with self.patched(backend=tree), patch.object(contract_manifest, 'registry_for', return_value=directory), \
             patch.object(state, 'facts', return_value=facts), patch.object(contract_manifest, 'sealed_obligations', return_value=[]), \
             contextlib.redirect_stdout(printed):
            status = contract_manifest.seal_check()
        output = printed.getvalue()
        self.assertEqual(status, 1, output)
        self.assertIn('UNCOVERED ota', output)
        self.assertIn('one.go', output)
        self.assertIn('two.go', output)
        self.assertEqual(contract_manifest.changed_files(tree, base, 'HEAD'), ['internal/application/ota/one.go',
                                                                              'internal/application/ota/two.go'])


class SealCheckNoExportTests(BackendIdentityFixture):
    """A seal dry run checks without exporting into the live phase inputs (R3-14/33, spec 2c)."""

    def clean_registry(self):
        directory = self.root / 'REGISTRY'
        directory.mkdir()
        write_json(directory / 'registry.json', {'stage': PHASE, 'base_seal': 802, 'base_commit': self.base, 'contracts': {}})
        write_json(directory / 'verdicts.json', {})
        (self.root / 'work/i11/passmap/inputs').mkdir(parents=True, exist_ok=True)
        return directory

    def test_no_export_checks_without_writing_phase_inputs(self):
        directory = self.clean_registry()
        facts = {'phase_workspace': {'path': 'work/i11'}, 'frontier': {'stage': PHASE}}
        printed = io.StringIO()
        with self.patched(backend=self.integration), patch.object(contract_manifest, 'registry_for', return_value=directory), \
                patch.object(state, 'facts', return_value=facts), patch.object(contract_registry, 'check', return_value=[]), \
                patch.object(contract_registry, 'sweep', return_value=[]), \
                patch.object(contract_manifest, 'sealed_obligations', return_value=[]), \
                patch.object(contract_registry, 'load_waivers', return_value=[]), \
                patch.object(contract_manifest, 'breaches', return_value=[]), \
                patch.object(contract_manifest, 'merge_check', return_value=([], [], {})), \
                patch.object(contract_registry, 'export') as export, contextlib.redirect_stdout(printed):
            status = contract_manifest.seal_check(export=False)
        self.assertEqual(status, 0, printed.getvalue())
        export.assert_not_called()
        self.assertIn('--no-export', printed.getvalue())
        self.assertIn('SEAL_CONTRACT_CHECK PASS', printed.getvalue())

    def test_the_cli_parses_no_export_and_stage_start(self):
        with patch.object(contract_manifest, 'seal_check', return_value=0) as check, \
                patch.object(sys, 'argv', ['contract_manifest.py', 'seal-check', '--stage-start', '--no-export']):
            self.assertEqual(contract_manifest.main(), 0)
        check.assert_called_once_with(True, export=False)

    def test_the_cli_refuses_an_unknown_flag(self):
        with patch.object(contract_manifest, 'seal_check') as check, \
                patch.object(sys, 'argv', ['contract_manifest.py', 'seal-check', '--export-everything']):
            with self.assertRaises(SystemExit):
                contract_manifest.main()
        check.assert_not_called()


class CheckpointBundleTests(BackendIdentityFixture):
    def test_bundle_excludes_the_sealed_head_history(self):
        out = self.root / 'checkpoints/active/I11/bundle-test.zip'
        out.parent.mkdir(parents=True, exist_ok=True)
        with self.patched():
            result = checkpoint.backend_bundle(out, self.base)
        self.assertEqual(result['excludes'], self.base)
        self.assertEqual(result['path'], 'checkpoints/active/I11/bundle-test.bundle')
        self.assertEqual(result['restore'], "git -C work/backend_i7c4_full/backend fetch "
                                            "checkpoints/active/I11/bundle-test.bundle 'refs/*:refs/*'")
        heads = git(self.canonical, 'bundle', 'list-heads', str(self.root / result['path']))
        self.assertIn('refs/heads/i11a', heads)
        self.assertIn(self.ahead_two, heads)
        self.assertNotIn(self.base, heads)

    def test_bundle_uses_the_registry_canonical_repository(self):
        seed(self.root)
        other = self.root / 'work/second/backend'
        other.mkdir(parents=True)
        git(other, 'init', '-q', '-b', 'state')
        first = commit_files(other, {'one.txt': 'one\n'})
        second = commit_files(other, {'two.txt': 'two\n'})
        workspace = json.loads((self.root / 'work/WORKSPACE.json').read_text())
        workspace['backend']['canonical_repo'] = 'work/second/backend'
        (self.root / 'work/WORKSPACE.json').write_text(json.dumps(workspace, indent=2) + '\n')
        out = self.root / 'checkpoints/active/I11/second.zip'
        with self.patched():
            result = checkpoint.backend_bundle(out, first)
        heads = git(other, 'bundle', 'list-heads', str(self.root / result['path']))
        self.assertIn('refs/heads/state', heads)
        self.assertIn(second, heads)

    def test_registry_mode_excludes_the_sealed_head_and_fallback_the_backend_head(self):
        seed(self.root)
        write_json(self.root / 'work/authority_p802/hot/records/backend.json',
                   {'head': self.ahead_one, 'branch': 'i8-go1273', 'uncommitted_changes': False})
        with self.patched():
            facts = state.facts()
        self.assertEqual(checkpoint.bundle_excluded_head(facts), self.ahead_one)
        fallback = {'backend': {'head': self.base}, 'sealed_backend': {'head': self.ahead_one}}
        self.assertEqual(checkpoint.bundle_excluded_head(fallback), self.base)


class PackageBackendTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.temporary.name)
        (self.root / 'ops').mkdir()
        (self.root / 'ops/package_backend.sh').write_bytes((OPS / 'package_backend.sh').read_bytes())
        (self.root / 'ops/testing').mkdir()
        (self.root / 'ops/testing/goenv.sh').write_text('')
        fakebin = self.root / 'fakebin'
        fakebin.mkdir()
        fake_go = fakebin / 'go'
        fake_go.write_text(
            '#!/usr/bin/env bash\n'
            'if [ "$1" = env ]; then echo linux; exit 0; fi\n'
            'output=""\n'
            'while [ $# -gt 0 ]; do\n'
            '  [ "$1" = -o ] && { output=$2; shift 2; continue; }\n'
            '  shift\n'
            'done\n'
            '[ -n "$output" ] && cat old.txt > "$output"\n')
        fake_go.chmod(0o755)
        os.symlink(TOOLCHAIN, self.root / '.toolchain')
        (self.root / 'outputs').mkdir()
        repo = self.root / 'work/backend_i7c4_full/backend'
        repo.mkdir(parents=True)
        git(repo, 'init', '-q', '-b', 'sealed')
        (repo / 'VERSION').write_text('v0.test\n')
        (repo / 'old.txt').write_text('old\n')
        (repo / 'migrations').mkdir()
        (repo / 'migrations/00001_sealed.sql').write_text('select 1;\n')
        git(repo, 'add', '-A')
        git(repo, '-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', 'sealed head')
        self.sealed_head = git(repo, 'rev-parse', 'HEAD')
        (repo / 'old.txt').write_text('new\n')
        (repo / 'new.txt').write_text('new\n')
        (repo / 'migrations/00002_after.sql').write_text('select 2;\n')
        git(repo, 'add', '-A')
        git(repo, '-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', 'after the seal')
        self.tip_after_seal = git(repo, 'rev-parse', 'HEAD')
        self.repo = repo

    def tearDown(self):
        self.temporary.cleanup()

    def record(self, generation, head):
        write_json(self.root / f'work/authority_p{generation}/hot/records/backend.json',
                   {'repository': str(self.repo), 'head': head, 'branch': 'sealed', 'version': 'v0.test'})

    def run_package(self, generation, release=None):
        arguments = [str(generation)] + ([str(release)] if release is not None else [])
        environment = {**os.environ,
                       'PATH': f"{self.root / 'fakebin'}:{self.root / '.toolchain/bin'}:{os.environ['PATH']}"}
        return subprocess.run(['bash', str(self.root / 'ops/package_backend.sh'), *arguments],
                              capture_output=True, text=True, env=environment)

    def test_package_reads_the_head_of_the_generation_being_sealed(self):
        self.record(999, self.sealed_head)
        self.record(998, self.tip_after_seal)
        result = self.run_package(999)
        self.assertEqual(result.returncode, 0, result.stderr)
        name = f"gxb-backend-v2-v0.test-p999-{self.sealed_head[:7]}"
        frozen = self.root / 'outputs' / f'{name}-frozen-candidate.zip'
        self.assertTrue(frozen.is_file())
        self.assertTrue((self.root / 'outputs' / f'{name}-working-with-git.zip').is_file())
        import zipfile
        with zipfile.ZipFile(frozen) as archive:
            self.assertEqual(archive.read('backend/old.txt'), b'old\n')
            self.assertNotIn('backend/new.txt', archive.namelist())
        self.assertFalse(list((self.root / 'outputs').glob(f'*-p999-{self.tip_after_seal[:7]}-*.zip')))

    def test_package_refuses_without_the_generation_record(self):
        result = self.run_package(1000)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('is missing', result.stderr)

    def test_release_builds_from_the_record_head_not_the_checkout_tip(self):
        self.record(999, self.sealed_head)
        release = self.root / 'release'
        result = self.run_package(999, release)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((release / 'BACKEND_COMMIT').read_text().strip(), self.sealed_head)
        self.assertTrue((release / 'migrations/00001_sealed.sql').is_file())
        self.assertFalse((release / 'migrations/00002_after.sql').exists())
        self.assertEqual((release / 'bin/gxb-api').read_text(), 'old\n')
        self.assertFalse((self.root / 'tmp/package_release_999').exists())

    def test_virtualclient_package_reads_the_same_record(self):
        (self.root / 'ops/package_virtualclient.sh').write_bytes((OPS / 'package_virtualclient.sh').read_bytes())
        result = subprocess.run(['bash', str(self.root / 'ops/package_virtualclient.sh'), '1000'],
                                capture_output=True, text=True, env={**os.environ, 'PATH': os.environ['PATH']})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('is missing', result.stderr)


class SealDryRunTests(unittest.TestCase):
    """GXB_SEAL_DRY_RUN=1 builds the candidate under tmp/seal_dryrun and stops before outputs/ (R3-14/33)."""

    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.temporary.name)
        (self.root / 'ops/passmap_tools').mkdir(parents=True)
        (self.root / 'ops/seal_passmap.sh').write_bytes((OPS / 'seal_passmap.sh').read_bytes())
        os.symlink(TOOLCHAIN, self.root / '.toolchain')
        (self.root / 'outputs').mkdir()
        (self.root / 'ops/gate_evidence.py').write_text('import sys\nsys.exit(0)\n')
        (self.root / 'ops/contract_manifest.py').write_text(
            'import os, sys\n'
            'if os.environ.get("DRYRUN_ARGS"):\n'
            '    open(os.environ["DRYRUN_ARGS"], "w").write(" ".join(sys.argv[1:]))\n'
            'print("SEAL_CONTRACT_CHECK PASS")\nsys.exit(0)\n')
        (self.root / 'ops/state.py').write_text(
            'import os, pathlib\n'
            'W = pathlib.Path(__file__).resolve().parents[1]\n'
            'class _Registry:\n'
            '    workspace = {"roadmap": {"phase": "I11"}}\n'
            'def registry_or_exit(root=None):\n'
            '    return None if os.environ.get("DRYRUN_FALLBACK") else _Registry()\n'
            'def facts():\n'
            '    return {"phase_workspace": {"path": "work/i11"}, "backend": {"path": os.environ.get("DRYRUN_BACKEND", "work/backend_i11a")}}\n')
        (self.root / 'ops/passmap_tools/passmap_maintain.py').write_text(
            'import os, pathlib, sys\n'
            'authority = sys.argv[sys.argv.index("--authority") + 1]\n'
            'backend = sys.argv[sys.argv.index("--backend") + 1]\n'
            'workspace = sys.argv[sys.argv.index("--workspace") + 1] if "--workspace" in sys.argv else ""\n'
            'root = pathlib.Path(os.environ["DRYRUN_ROOT"])\n'
            '(root / "tmp").mkdir(exist_ok=True)\n'
            '(root / "tmp/dryrun-authority.txt").write_text(authority + "\\n" + backend + "\\n" + workspace + "\\n")\n'
            'sys.exit(1 if os.environ.get("DRYRUN_FAIL") else 0)\n')
        write_json(self.root / 'work/WORKSPACE.json', {'schema_version': 1})
        self.backend = self.root / 'work/backend_i11a'
        self.backend.mkdir(parents=True)
        git(self.backend, 'init', '-q', '-b', 'i11a')
        commit_files(self.backend, {'VERSION': 'v0.test\n'})
        (self.root / 'work/i11/passmap/inputs').mkdir(parents=True)
        hot = self.root / 'work/authority_p802/hot'
        write_json(hot / 'GENERATION.json', {'schema_version': 2})
        (hot / 'tools').mkdir(parents=True, exist_ok=True)
        (self.root / 'work/authority_p802/cold').mkdir(parents=True)

    def tearDown(self):
        self.temporary.cleanup()

    def seal(self, generation, phase, **environment):
        return subprocess.run(['bash', str(self.root / 'ops/seal_passmap.sh'), str(generation), phase],
                              capture_output=True, text=True,
                              env={**os.environ, 'GXB_SEAL_DRY_RUN': '1', 'GATE_EVIDENCE': 'test',
                                   'DRYRUN_ROOT': str(self.root), **environment})

    def test_a_dry_run_writes_no_authority_logs_or_output(self):
        result = self.seal(803, 'I11')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('SEAL_DRY_RUN_803_PASS', result.stdout)
        self.assertFalse((self.root / 'work/authority_p803').exists())
        self.assertFalse((self.root / 'logs/passmap-seal/803').exists())
        self.assertEqual(list((self.root / 'outputs').iterdir()), [])
        self.assertFalse((self.root / 'tmp/seal_dryrun/803/authority').exists())
        self.assertTrue((self.root / 'tmp/seal_dryrun/803/logs/check_803.log').is_file())
        lines = (self.root / 'tmp/dryrun-authority.txt').read_text().splitlines()
        self.assertEqual(lines[0], str(self.root / 'tmp/seal_dryrun/803/authority'))
        self.assertEqual(lines[1], str(self.backend))
        self.assertEqual(lines[2], str(self.root))

    def test_a_dry_run_passes_no_export_to_seal_check(self):
        recorded = self.root / 'seal-check-args.txt'
        result = self.seal(803, 'I11', DRYRUN_ARGS=str(recorded))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('--no-export', recorded.read_text())

    def test_a_failed_dry_run_keeps_its_logs(self):
        result = self.seal(803, 'I11', DRYRUN_FAIL='1')
        self.assertEqual(result.returncode, 1)
        self.assertIn('seal dry run logs:', result.stderr)
        self.assertFalse((self.root / 'tmp/seal_dryrun/803/authority').exists())
        self.assertTrue((self.root / 'tmp/seal_dryrun/803/logs/sync_803.log').is_file())

    def test_a_fallback_mode_dry_run_uses_the_canonical_backend(self):
        (self.root / 'work/WORKSPACE.json').unlink()
        canonical = self.root / 'work/backend_canonical'
        canonical.mkdir(parents=True)
        git(canonical, 'init', '-q', '-b', 'main')
        commit_files(canonical, {'VERSION': 'v0.test\n'})
        result = self.seal(803, 'I11', DRYRUN_FALLBACK='1', DRYRUN_BACKEND='work/backend_canonical')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('SEAL_DRY_RUN_803_PASS', result.stdout)
        self.assertFalse((self.root / 'work/authority_p803').exists())
        lines = (self.root / 'tmp/dryrun-authority.txt').read_text().splitlines()
        self.assertEqual(lines[1], str(canonical))

    def test_a_different_phase_argument_is_refused_in_registry_mode(self):
        result = self.seal(803, 'I12')
        self.assertEqual(result.returncode, 1)
        self.assertIn('differs from the registry roadmap phase', result.stderr)
        self.assertFalse((self.root / 'work/authority_p803').exists())

    def test_a_dry_run_refuses_an_existing_authority(self):
        (self.root / 'work/authority_p803').mkdir(parents=True)
        result = self.seal(803, 'I11')
        self.assertEqual(result.returncode, 1)
        self.assertIn('exists', result.stderr)
        self.assertFalse((self.root / 'outputs/gxb-backend-pass-803.0-passmap.zip').exists())


class PassmapWorkspaceTests(unittest.TestCase):
    """A dry-run candidate sits under tmp/seal_dryrun, where authority.parents[1] is not the workspace (seal R3-14/33)."""

    @staticmethod
    def maintain_tool():
        sealed_tools = max(OPS.parent.glob('work/authority_p*/hot/tools/passmap.py')).parent
        sys.path.insert(0, str(sealed_tools))
        try:
            specification = importlib.util.spec_from_file_location(
                'passmap_maintain_identity', OPS / 'passmap_tools/passmap_maintain.py')
            module = importlib.util.module_from_spec(specification)
            specification.loader.exec_module(module)
            return module
        finally:
            del sys.path[0]

    def test_a_work_reference_resolves_through_the_workspace_argument(self):
        maintain = self.maintain_tool()
        with tempfile.TemporaryDirectory() as scratch:
            root = pathlib.Path(scratch)
            authority = root / 'tmp/seal_dryrun/803/authority'
            hot = authority / 'hot'
            hot.mkdir(parents=True)
            reference = root / 'work/i11/PLAN.md'
            reference.parent.mkdir(parents=True)
            reference.write_text('plan\n')
            passmap = types.SimpleNamespace(authority=authority, hot=hot)
            nodes = {'N': {'evidence': ['work/i11/PLAN.md']}}
            self.assertTrue(maintain.unresolved_node_references(passmap, nodes, set()))
            self.assertEqual(maintain.unresolved_node_references(passmap, nodes, set(), workspace=root), [])

    def test_check_passes_the_workspace_argument(self):
        maintain = self.maintain_tool()
        workspace = pathlib.Path('/tmp/workspace')
        argv = ['passmap_maintain.py', 'check', '--authority', '/tmp/authority', '--workspace', str(workspace)]
        with patch.object(maintain, 'PassMap'), \
             patch.object(maintain, 'findings_of', return_value=[]) as findings, \
             contextlib.redirect_stdout(io.StringIO()), patch.object(sys, 'argv', argv):
            with self.assertRaises(SystemExit) as caught:
                maintain.main()
        self.assertEqual(caught.exception.code, 0)
        self.assertEqual(findings.call_args.args[2], workspace)


class ContractIndexIdentityTests(BackendIdentityFixture):
    def index_text(self, backend=None):
        with self.patched(backend=backend), contextlib.redirect_stdout(io.StringIO()):
            path = contract_index.write()
            documents = contract_index.DOCUMENTS
            self.assertTrue(path.is_relative_to(self.root), path)
            self.assertTrue(documents.is_relative_to(self.root), documents)
        return path.read_text()

    def test_registry_mode_indexes_the_live_stage_contracts(self):
        seed(self.root)
        live = self.root / 'work/i11/stages/I11A_LIVE/contracts'
        live.mkdir(parents=True)
        (live / 'LIVE.json').write_text('{"contract_id": "LIVE_V1"}')
        write_json(self.root / 'work/i11/passmap/inputs/FRONTIER.json',
                   {'node': 'I11A_LIVE', 'stage': 'I11A_LIVE', 'step': 'I11A_1_OTA'})
        text = self.index_text(self.integration)
        self.assertIn('LIVE_V1', text)
        self.assertIn('stage working contract I11A_LIVE', text)

    def test_fallback_mode_indexes_the_sealed_frontier_stage_contracts(self):
        live = self.root / 'work/i11/stages/I11A_LIVE/contracts'
        live.mkdir(parents=True)
        (live / 'LIVE.json').write_text('{"contract_id": "LIVE_V1"}')
        sealed_stage = self.root / 'work/i11/stages' / PHASE / 'contracts'
        sealed_stage.mkdir(parents=True)
        (sealed_stage / 'SEALED.json').write_text('{"contract_id": "SEALED_V1"}')
        write_json(self.root / 'work/i11/passmap/inputs/FRONTIER.json',
                   {'node': 'I11A_LIVE', 'stage': 'I11A_LIVE', 'step': 'I11A_1_OTA'})
        text = self.index_text(self.canonical)
        self.assertIn('SEALED_V1', text)
        self.assertIn(f'stage working contract {PHASE}', text)
        self.assertNotIn('LIVE_V1', text)


if __name__ == '__main__':
    unittest.main()
