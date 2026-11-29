"""Seal and harness-deploy guards: H1 re-seal, H2 integration.lock, M2 archived authority, M7 deploy source.

A throwaway workspace holds the real ops/seal_passmap.sh and ops/harness_deploy.sh with every other tool stubbed, so
the scripts' own branching and locking run unmodified.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_seal_guards
"""
import fcntl
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

OPS = Path(__file__).resolve().parent
GIT_CONFIG = ('-c', 'user.name=fixture', '-c', 'user.email=fixture@test')
GENERATION = 803
PHASE = 'I11'

GATE_STUB = 'import sys\nsys.exit(0)\n'
CONTRACT_STUB = (
    'import pathlib, sys\n'
    'def registry_for():\n'
    '    return pathlib.Path(sys.argv[0]).resolve().parent / "missing-registry"\n'
    'if __name__ == "__main__":\n'
    '    print("stub contract check")\n'
    '    sys.exit(0)\n')
STATE_STUB = (
    'import pathlib, sys\n'
    'W = pathlib.Path(__file__).resolve().parents[1]\n'
    'class _Registry:\n'
    '    workspace = {"roadmap": {"phase": "I11"}}\n'
    'def registry_or_exit(root=None):\n'
    '    return _Registry()\n'
    'def facts():\n'
    '    return {"phase_workspace": {"path": "work/i11"}, "backend": {"path": "work/backend_i11a"}}\n'
    'def main(argv=None):\n'
    '    return 0\n'
    'if __name__ == "__main__":\n'
    '    sys.exit(main())\n')
PACKAGE_STUB = (
    'import os, sys\n'
    'from pathlib import Path\n'
    'command = sys.argv[1]\n'
    'if command in ("sync", "check"):\n'
    '    print(command)\n'
    '    sys.exit(0)\n'
    'if command != "package":\n'
    '    sys.exit(2)\n'
    'record = os.environ.get("STUB_PACKAGE_RECORD")\n'
    'if record:\n'
    '    Path(record).write_text(" ".join(sys.argv))\n'
    'output = Path(sys.argv[sys.argv.index("--output") + 1])\n'
    'output.parent.mkdir(parents=True, exist_ok=True)\n'
    'if os.environ.get("STUB_PACKAGE_FAIL"):\n'
    '    output.write_text("partial")\n'
    '    sys.exit(1)\n'
    'output.write_text(os.environ.get("STUB_PACKAGE_CONTENT", "packaged"))\n'
    'output.with_suffix(".verification.json").write_text("{}")\n'
    'output.with_suffix(".sha256").write_text("stub")\n'
    'sys.exit(0)\n')


def write_script(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)
    path.chmod(0o755)


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *GIT_CONFIG, *arguments],
                          capture_output=True, text=True, check=True).stdout.strip()


def make_repo(path, branch):
    path.mkdir(parents=True)
    git(path, 'init', '-q', '-b', branch)
    (path / 'VERSION').write_text('v0.fixture\n')
    git(path, 'add', '-A')
    git(path, 'commit', '-q', '-m', 'base')
    return git(path, 'rev-parse', 'HEAD')


class FixtureCase(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.root = Path(self.temporary.name)
        ops = self.root / 'ops'
        ops.mkdir()
        (ops / 'passmap_tools').mkdir()
        (self.root / '.toolchain/bin').mkdir(parents=True)
        os.symlink(sys.executable, self.root / '.toolchain/bin/python3')
        (self.root / 'outputs').mkdir()
        (self.root / 'inputs').mkdir()
        (self.root / 'work/i11/passmap/inputs').mkdir(parents=True)
        shutil.copy2(OPS / 'workspace_registry.py', ops / 'workspace_registry.py')
        (ops / 'gate_evidence.py').write_text(GATE_STUB)
        (ops / 'contract_manifest.py').write_text(CONTRACT_STUB)
        (ops / 'state.py').write_text(STATE_STUB)
        (ops / 'passmap_tools/passmap_maintain.py').write_text(PACKAGE_STUB)
        for name in ('package_backend.sh', 'package_virtualclient.sh'):
            write_script(ops / name, '#!/usr/bin/env bash\nexit 0\n')

    def tearDown(self):
        self.temporary.cleanup()

    def base_environment(self, **extra):
        environment = {key: value for key, value in os.environ.items()
                       if key not in ('GXB_SEAL_DRY_RUN', 'GXB_SEAL_RESEAL', 'GXB_SEAL_LOCKED', 'GXB_HARNESS_LOCKED',
                                      'GXB_BACKEND', 'HARNESS_DEPLOY_WIPE')}
        environment.update(extra)
        return environment


class SealGuardTests(FixtureCase):
    def setUp(self):
        super().setUp()
        shutil.copy2(OPS / 'seal_passmap.sh', self.root / 'ops/seal_passmap.sh')
        write_script(self.root / 'ops/harness_deploy.sh', '#!/usr/bin/env bash\nexit 0\n')
        self.record = self.root / 'package-args.txt'
        self.backend = self.root / 'work/backend_i11a'
        make_repo(self.backend, 'i11a')
        hot = self.root / 'work/authority_p802/hot'
        hot.mkdir(parents=True)
        (hot / 'GENERATION.json').write_text('{"schema_version": 2}\n')
        (hot / 'tools').mkdir()
        (self.root / 'work/authority_p802/cold').mkdir()
        self.zip = self.root / f'outputs/gxb-backend-pass-{GENERATION}.0-passmap.zip'
        self.completion = self.root / f'outputs/gxb-backend-pass-{GENERATION}.0-passmap.complete.json'

    def seal(self, **environment):
        return subprocess.run(['bash', str(self.root / 'ops/seal_passmap.sh'), str(GENERATION), PHASE],
                              capture_output=True, text=True, timeout=120,
                              env=self.base_environment(GATE_EVIDENCE='test', GXB_SEAL_STAGE_START='1',
                                                        STUB_PACKAGE_RECORD=str(self.record), **environment))

    def complete_seal(self, content='old seal'):
        self.zip.parent.mkdir(parents=True, exist_ok=True)
        self.zip.write_text(content)
        digest = hashlib.sha256(content.encode()).hexdigest()
        self.zip.with_suffix('.verification.json').write_text(json.dumps({'sha256': digest}))
        self.zip.with_suffix('.sha256').write_text(f'{digest}  {self.zip.name}\n')
        self.completion.write_text(json.dumps({'generation': GENERATION, 'zip': f'outputs/{self.zip.name}',
                                               'sha256': digest}))

    def test_a_completed_generation_is_refused_without_the_reseal_flag(self):
        self.complete_seal()
        result = self.seal()
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('already sealed', result.stderr)
        self.assertEqual(self.zip.read_text(), 'old seal')
        self.assertTrue(self.completion.is_file())

    def test_reseal_archives_the_old_seal_and_replaces_it_from_a_staged_package(self):
        self.complete_seal()
        result = self.seal(GXB_SEAL_RESEAL='1', STUB_PACKAGE_CONTENT='new seal')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn(f'SEAL_{GENERATION}_PASS', result.stdout)
        self.assertEqual(self.zip.read_text(), 'new seal')
        self.assertEqual(json.loads(self.completion.read_text())['sha256'],
                         hashlib.sha256(b'new seal').hexdigest())
        archives = sorted((self.root / f'logs/passmap-seal/{GENERATION}').glob('reseal-*'))
        self.assertEqual(len(archives), 1)
        self.assertEqual((archives[0] / self.zip.name).read_text(), 'old seal')
        self.assertTrue((archives[0] / self.completion.name).is_file())
        self.assertIn(f'tmp/seal_package_{GENERATION}', self.record.read_text())
        self.assertNotIn('outputs/', self.record.read_text().split('--output', 1)[1].split()[0])

    def test_a_failed_package_keeps_the_old_seal(self):
        self.complete_seal()
        before = self.completion.read_text()
        result = self.seal(GXB_SEAL_RESEAL='1', STUB_PACKAGE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.zip.read_text(), 'old seal')
        self.assertEqual(self.completion.read_text(), before)

    def test_an_aborted_seal_leftover_is_cleared_before_packaging(self):
        self.zip.write_text('stale partial')
        result = self.seal(STUB_PACKAGE_CONTENT='fresh')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.zip.read_text(), 'fresh')

    def test_a_symlinked_authority_is_refused(self):
        (self.root / f'work/authority_p{GENERATION}').symlink_to(self.root / 'work/authority_p802')
        result = self.seal()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('symlink', result.stderr)

    def test_the_seal_takes_the_integration_lock_once_and_releases_it(self):
        result = self.seal(GXB_SEAL_WHO='test-seal', GXB_SEAL_LOCK_TIMEOUT='2')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        lock_file = self.root / 'tmp/locks/integration.lock'
        self.assertTrue(lock_file.is_file())
        self.assertEqual(lock_file.read_text(), '')


class HarnessDeployTests(FixtureCase):
    def setUp(self):
        super().setUp()
        shutil.copy2(OPS / 'harness_deploy.sh', self.root / 'ops/harness_deploy.sh')
        self.integration = self.root / 'work/backend_i11a'
        self.integration_head = make_repo(self.integration, 'i11a')
        self.other = self.root / 'work/other'
        self.other_head = make_repo(self.other, 'other')
        (self.root / 'work/WORKSPACE.json').write_text(json.dumps(
            {'backend': {'integration_tree': 'work/backend_i11a', 'integration_branch': 'i11a'}}))
        harness = self.root / 'test_harness'
        (harness / 'backend').mkdir(parents=True)
        self.calls = self.root / 'harness-calls.txt'
        call_stub = ('import os, sys\n'
                     'open(os.environ["STUB_HARNESS_CALLS"], "a").write(" ".join(sys.argv[1:]) + "\\n")\n')
        (harness / 'harness.py').write_text(call_stub)
        (harness / 'helpers.py').write_text(call_stub)

    def deployed_commit(self):
        return (self.root / 'test_harness/backend/BACKEND_COMMIT').read_text().strip()

    def deploy(self, *arguments, **environment):
        return subprocess.run(['bash', str(self.root / 'ops/harness_deploy.sh'), *arguments],
                              capture_output=True, text=True, timeout=120,
                              env=self.base_environment(STUB_HARNESS_CALLS=str(self.calls), **environment))

    def recorded_calls(self):
        if not self.calls.exists():
            return []
        return [line.split()[0] for line in self.calls.read_text().splitlines()]

    def test_the_default_source_is_the_registry_integration_tree(self):
        result = self.deploy(GXB_BACKEND=str(self.other))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('HARNESS_DEPLOY_PASS', result.stdout)
        self.assertEqual(self.deployed_commit(), self.integration_head)
        self.assertIn('upgrade', self.recorded_calls())

    def test_a_foreign_source_is_refused_without_an_override(self):
        result = self.deploy('--source', str(self.other))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('not the registry integration tree', result.stderr)
        self.assertEqual(self.recorded_calls(), [])

    def test_an_override_deploys_the_named_tree(self):
        result = self.deploy('--source', str(self.other), '--source-override')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.deployed_commit(), self.other_head)

    def test_wipe_needs_the_flag_and_the_environment_variable(self):
        result = self.deploy(HARNESS_DEPLOY_WIPE='1')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn('reset', self.recorded_calls())
        self.assertIn('without --wipe', result.stderr)
        self.calls.unlink()
        result = self.deploy('--wipe', HARNESS_DEPLOY_WIPE='1')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('reset', self.recorded_calls())

    def test_the_wipe_flag_alone_does_not_wipe(self):
        result = self.deploy('--wipe')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn('reset', self.recorded_calls())

    def test_a_held_integration_lock_refuses_the_deploy(self):
        lock_file = self.root / 'tmp/locks/integration.lock'
        lock_file.parent.mkdir(parents=True)
        handle = open(lock_file, 'a+')
        try:
            handle.write('owner 999999 phantom --write 2026-11-28T00:00:00Z\n')
            handle.flush()
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            result = self.deploy(GXB_LOCK_TIMEOUT='0.2')
        finally:
            handle.close()
        self.assertEqual(result.returncode, 1)
        self.assertIn('timed out', result.stderr)
        self.assertEqual(self.recorded_calls(), [])


if __name__ == '__main__':
    unittest.main()
