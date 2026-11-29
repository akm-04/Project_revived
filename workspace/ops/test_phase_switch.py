"""Acceptance for ops/lane.py phase and the phase-switch dry run (WORKSPACE_TOOLS_SPEC section 5, R2-21, R3-12..31).

A synthetic workspace is built in a temporary directory: only inputs/, checkpoints/ and the sealed authority's cold
records are hard-linked from a source tree, everything writable is copied. The steps mirror the spec: lane.py phase ->
workspace_sync --check -> checkpoint -> contract_manifest merge-check --dry-run -> GXB_SEAL_DRY_RUN seal -> restore
the checkpoint into a second scratch, state.py --write then --check there. The only stubbed step is the sealed
passmap_maintain sync/check, replaced by a trivial script in the fixture's ops/passmap_tools because a synthetic
authority cannot satisfy the real maintainer's record set; the seal script's own dry-run branch runs unmodified.

Run: cd ops && PYTHONPATH=<contract_recovery> ../../../.toolchain/bin/python3 -B -m unittest test_phase_switch
"""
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
SANDBOX = OPS.parent
PYTHON = sys.executable
PHASE = 'I12'
STAGE = 'I12A_CONTROL_CORE'
SEALED = 802
NEXT_SEAL = 803
GIT_CONFIG = ('-c', 'user.name=fixture', '-c', 'user.email=fixture@test')
CONTRACT_DOCUMENT = '# Demo contract\n\nContract-Id: DEMO_A_V1\n\nContract-Systems: demo\n'
OBLIGATIONS_DOCUMENT = (
    '# Control-plane obligations\n\nContract-Id: CONTROL_PLANE_OBLIGATIONS_V1\n\n'
    '| id | systems | surface | obligation | due | status | source |\n'
    '|---|---|---|---|---|---|---|\n'
    '| CPO-01 | demo | COMMAND | test | OWNER_KNOB | OPEN | OPS |\n')
SEALABLE_DOCUMENT = '# Demo policy\n\nContract-Id: DEMO_POLICY_V1\n\nThis fixture contract names no code.\n'
PASSMAP_STUB = ('#!/usr/bin/env python3\nimport sys\n'
                'if sys.argv[1:2] not in (["sync"], ["check"]):\n    sys.exit("stub: only sync and check")\n'
                'print("stub " + sys.argv[1])\n')


def write_text(path, text):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)


def write_json(path, data):
    write_text(path, json.dumps(data, indent=2) + '\n')


def link_tree(source, destination):
    for base, _, names in os.walk(source):
        relative = Path(base).relative_to(source)
        (destination / relative).mkdir(parents=True, exist_ok=True)
        for name in names:
            os.link(Path(base) / name, destination / relative / name)


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *GIT_CONFIG, *arguments],
                          capture_output=True, text=True, check=True).stdout.strip()


class PhaseSwitchFixture(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.base = Path(self.temporary.name)
        self.source = self.base / 'source'
        self.scratch = self.base / 'scratch'
        self.build_immutable_source()
        self.build_workspace()

    def tearDown(self):
        self.temporary.cleanup()

    def build_immutable_source(self):
        sealed_zip = self.source / 'outputs' / f'gxb-backend-pass-{SEALED}.0-passmap.zip'
        write_text(sealed_zip, 'sealed passmap')
        write_text(self.source / 'checkpoints/active/I11/gxb1-i11-r625-history-cumulative-checkpoint.zip', 'history')
        write_text(self.source / 'authority_cold/FILE_MANIFEST.sha256', '')
        write_text(self.source / 'authority_cold/ARCHIVE/HOT_P763/00_PASSMAP/.keep', '')

    def build_workspace(self):
        self.scratch.mkdir()
        shutil.copytree(OPS, self.scratch / 'ops', ignore=shutil.ignore_patterns('__pycache__', '*.pre_*'))
        shutil.copytree(SANDBOX / 'work/workspace_tools', self.scratch / 'work/workspace_tools',
                        ignore=shutil.ignore_patterns('__pycache__'))
        write_text(self.scratch / 'ops/passmap_tools/passmap_maintain.py', PASSMAP_STUB)
        write_text(self.scratch / 'RULES.md', '# Rules\n')
        write_text(self.scratch / 'work/RULINGS.md', '# Rulings\n')
        (self.scratch / '.toolchain/bin').mkdir(parents=True)
        os.symlink(PYTHON, self.scratch / '.toolchain/bin/python3')
        write_text(self.scratch / '.toolchain/TOOLCHAIN_MANIFEST.json', '{"toolchain": "fixture"}\n')
        link_tree(self.source / 'checkpoints', self.scratch / 'checkpoints')
        (self.scratch / 'inputs').mkdir()
        self.build_backend()
        self.build_authority()
        self.build_records()
        self.build_workspace_registry()
        self.build_phase_inputs()
        write_text(self.scratch / 'CLAUDE.md', '# fixture workspace\n')
        write_text(self.scratch / 'START_HERE.md', '# fixture\n')
        write_json(self.scratch / 'WORKSPACE_LAYOUT.json', {
            'format': 'GXB_WORKSPACE_PATH_BINDINGS_V2', 'current': {}, 'paths': {},
            'pinned_historical_checkpoint_names': [], 'reference_scan_roots': []})
        write_json(self.scratch / 'gate.json', {
            'verdict': 'GREEN', 'commit': self.base_commit, 'mode': 'serial', 'selection': None, 'packages': [],
            'sections': {'general': {'verdict': 'GREEN'},
                         'latency': {'verdict': 'GREEN', 'conditions': [{'breaches': []}]}}})

    def build_backend(self):
        canonical = self.scratch / 'work/backend_i7c4_full/backend'
        canonical.mkdir(parents=True)
        git(canonical, 'init', '-q', '-b', 'i8-go1273')
        write_text(canonical / 'VERSION', 'v0.fixture\n')
        write_text(canonical / 'migrations/00001_base.sql', 'select 1;\n')
        write_json(canonical / 'docs/architecture/system_map/systems/demo.json',
                   {'name': 'demo', 'dispatcher_files': [], 'stores': [], 'tables': {'owned': []}})
        git(canonical, 'add', '-A')
        git(canonical, 'commit', '-q', '-m', 'base')
        self.base_commit = git(canonical, 'rev-parse', 'HEAD')
        git(canonical, 'worktree', 'add', '-q', '-b', 'i11a', str(self.scratch / 'work/backend_i11a'))
        leaf = self.scratch / 'tmp/leaves/demo/contracts'
        git(canonical, 'worktree', 'add', '-q', '-b', 'demo/contracts', str(leaf), self.base_commit)
        write_text(leaf / 'docs/i12/DEMO_A.md', CONTRACT_DOCUMENT)
        git(leaf, 'add', '-A')
        git(leaf, 'commit', '-q', '-m', 'add a contract')
        self.leaf = leaf

    def build_authority(self):
        hot = self.scratch / f'work/authority_p{SEALED}/hot'
        write_json(hot / 'GENERATION.json', {'generation': SEALED})
        write_text(hot / 'FILE_MANIFEST.sha256', '')
        write_text(hot / 'ENTRY.md', '# entry\n')
        write_json(hot / 'ROUTES.json', {'nodes': {'I11A_CONTROL_CORE': 'stages.json'}})
        write_json(hot / 'stages.json', {'nodes': {'I11A_CONTROL_CORE': {'status': 'ACTIVE'}}})
        write_json(hot / 'records/frontier.json', {'node': 'I11A_CONTROL_CORE', 'stage': 'I11A_CONTROL_CORE',
                                                   'step': 'I11A_1_OTA', 'next_action': 'fixture'})
        write_json(hot / 'records/backend.json', {'head': self.base_commit, 'branch': 'i8-go1273',
                                                  'version': 'v0.fixture', 'migration_head': '00001_base.sql',
                                                  'uncommitted_changes': False})
        write_json(hot / 'records/contracts.json', {'contracts': {
            'DEMO_POLICY_V1': {'document': 'contracts/DEMO_POLICY_V1.md', 'status': 'IN_FORCE',
                               'stage': 'I11A_CONTROL_CORE', 'phases': ['I11'], 'title': 'demo policy'},
            'CONTROL_PLANE_OBLIGATIONS_V1': {'document': 'contracts/CONTROL_PLANE_OBLIGATIONS_V1.md',
                                             'status': 'IN_FORCE', 'stage': 'I11A_CONTROL_CORE',
                                             'phases': ['I11'], 'title': 'obligations'}}})
        write_json(hot / 'records/contract_scope.json', {
            'bindings': {'DEMO_POLICY_V1': {'systems': ['demo'], 'reason': 'fixture'},
                         'CONTROL_PLANE_OBLIGATIONS_V1': {'systems': ['demo'], 'reason': 'fixture'}},
            'path_bindings': {}, 'kinds': {}})
        write_text(hot / 'contracts/DEMO_POLICY_V1.md', SEALABLE_DOCUMENT)
        write_text(hot / 'contracts/CONTROL_PLANE_OBLIGATIONS_V1.md', OBLIGATIONS_DOCUMENT)
        write_text(hot / '00_PASSMAP/.keep', '')
        (hot / 'tools').mkdir()
        write_json(hot / 'records/roadmap/I11.json', {'nodes': {'I11': {
            'kind': 'phase_or_subphase', 'status': 'CLOSED', 'depends_on': []}}})
        write_json(hot / 'records/roadmap/I12.json', {'nodes': {
            'I12': {'kind': 'phase_or_subphase', 'status': 'PLANNED', 'depends_on': ['I11']},
            STAGE: {'kind': 'implementation_or_acceptance_subphase', 'status': 'ACTIVE', 'depends_on': [],
                    'parent': 'I12'}}})
        link_tree(self.source / 'authority_cold', self.scratch / f'work/authority_p{SEALED}/cold')
        sealed_zip = self.source / 'outputs' / f'gxb-backend-pass-{SEALED}.0-passmap.zip'
        shutil.copytree(self.source / 'outputs', self.scratch / 'outputs', dirs_exist_ok=True)
        write_json(self.scratch / f'outputs/gxb-backend-pass-{SEALED}.0-passmap.complete.json',
                   {'sha256': hashlib.sha256(sealed_zip.read_bytes()).hexdigest()})

    def build_records(self):
        write_json(self.scratch / 'work/LATEST_I11_CHECKPOINT.json',
                   {'checkpoint_id': 'r625-history', 'path': 'checkpoints/active/I11/x.zip', 'sha256': 'a' * 64})
        write_json(self.scratch / 'work/LATEST_REPAIR_CHECKPOINT.json', {'checkpoint_id': 'rp1-test'})
        write_json(self.scratch / 'work/LATEST_ASSET_RECOVERY_CHECKPOINT.json', {'checkpoint_id': 'ar1-test'})
        write_json(self.scratch / 'work/LATEST_ASSET_EXPERIMENTAL_CHECKPOINT.json', {'checkpoint_id': 'x1-test'})
        write_json(self.scratch / 'work/LATEST_AUDIT_CHECKPOINT.json', {'checkpoint_id': 'a1-test'})

    def build_workspace_registry(self):
        workspace = {
            'schema_version': 1,
            'backend': {'canonical_repo': 'work/backend_i7c4_full/backend', 'integration_branch': 'i11a',
                        'integration_tree': 'work/backend_i11a', 'link': 'work/backend',
                        'historical_integration_refs': ['i9-12']},
            'roadmap': {'lane': 'main', 'phase': 'I11', 'phase_folder': 'work/i11'},
            'test_cluster': {'dir': 'tmp/test-databases/dev', 'port': 55853},
            'budgets': {'tmp_gb': 150, 'logs_gb': 20, 'go_cache_gb': 15,
                        'worktree_expiry_days': 14, 'scratch_expiry_days': 7},
            'protected_roots': ['tmp/locks'], 'large_files': ['*.csv', '*.jsonl'],
            'lanes': [{'name': 'main', 'folder': 'work/lanes/main', 'status': 'active'},
                      {'name': 'repair', 'folder': 'work/lanes/repair', 'status': 'active'},
                      {'name': 'asset', 'folder': 'work/asset_recovery', 'status': 'active'},
                      {'name': 'audit', 'folder': 'work/audit', 'status': 'active'}],
            'layout': {}}
        write_json(self.scratch / 'work/WORKSPACE.json', workspace)
        lanes = {
            'main': dict(kind='roadmap', extra_folders=[],
                         series=[dict(prefix='r', node='I11', record='work/LATEST_I11_CHECKPOINT.json', keep=5)],
                         history_nodes=['I7C-*', 'I8', 'I8_5', 'I9'],
                         leads=[{'who': 'claude-opus', 'since': '2026-11-28T00:00:00Z'}]),
            'repair': dict(kind='repair', extra_folders=[],
                           series=[dict(prefix='rp', node='REPAIR', record='work/LATEST_REPAIR_CHECKPOINT.json', keep=5)],
                           history_nodes=[], leads=[{'who': 'claude-opus', 'since': '2026-11-28T00:00:00Z'}]),
            'asset': dict(kind='asset', extra_folders=['work/asset_experimental'],
                          series=[dict(prefix='ar', node='ASSET_RECOVERY',
                                       record='work/LATEST_ASSET_RECOVERY_CHECKPOINT.json', keep=5),
                                  dict(prefix='x', node='ASSET_EXPERIMENTAL',
                                       record='work/LATEST_ASSET_EXPERIMENTAL_CHECKPOINT.json', keep=5)],
                          history_nodes=[], leads=[{'who': 'claude-opus', 'since': '2026-11-28T00:00:00Z'}]),
            'audit': dict(kind='audit', extra_folders=[],
                          series=[dict(prefix='a', node='AUDIT', record='work/LATEST_AUDIT_CHECKPOINT.json', keep=5)],
                          history_nodes=[], leads=[{'who': 'sol', 'since': '2026-11-28T00:00:00Z'}])}
        folders = {'main': 'work/lanes/main', 'repair': 'work/lanes/repair',
                   'asset': 'work/asset_recovery', 'audit': 'work/audit'}
        for name, lane in lanes.items():
            document = dict(schema_version=1, name=name, status='active', next_task=1, **lane)
            write_json(self.scratch / folders[name] / 'LANE.json', document)
            for skeleton in ('START_HERE.md', 'QUEUE.md', 'QUEUE_DONE.md', 'MERGES.md', 'HANDOFF.md'):
                write_text(self.scratch / folders[name] / skeleton, f'# {name} {skeleton}\n')
            write_text(self.scratch / folders[name] / 'tasks/.keep', '')
        (self.scratch / 'work/asset_experimental').mkdir(parents=True)

    def build_phase_inputs(self):
        write_text(self.scratch / 'work/i11/START_HERE.md', '# I11\n')
        write_json(self.scratch / 'work/i11/passmap/inputs/STAGES.json',
                   {'I11A_CONTROL_CORE': {'status': 'ACTIVE', 'depends_on': []}})
        write_json(self.scratch / 'work/i11/passmap/inputs/FRONTIER.json',
                   {'node': 'I11A_CONTROL_CORE', 'stage': 'I11A_CONTROL_CORE', 'step': 'I11A_1_OTA',
                    'next_action': 'fixture', 'summary': 'fixture'})
        write_json(self.scratch / 'work/i11/passmap/inputs/CONTRACTS.json', {'contracts': []})
        write_json(self.scratch / 'work/i11/passmap/inputs/CONTRACT_SCOPE.json', {'bindings': {}})
        write_json(self.scratch / 'work/i11/passmap/inputs/ROADMAP_RULES.json', {'dependency_edges': []})
        inputs = self.scratch / 'tmp/i12_inputs'
        write_json(inputs / 'STAGES.json', {STAGE: {'status': 'ACTIVE', 'depends_on': []}})
        write_json(inputs / 'FRONTIER.json', {'node': STAGE, 'stage': STAGE, 'step': 'I12A_1',
                                              'next_action': 'fixture', 'summary': 'fixture'})
        self.inputs = inputs

    def run_command(self, *arguments, cwd=None, env=None):
        merged = dict(os.environ)
        merged.update(env or {})
        return subprocess.run([str(item) for item in arguments], cwd=str(cwd or self.scratch),
                              capture_output=True, text=True, env=merged)

    def python(self, script, *arguments):
        return self.run_command(PYTHON, '-B', str(self.scratch / script), *arguments)

    def phase_switch(self, *extra):
        return self.python('ops/lane.py', 'phase', PHASE, '--inputs', str(self.inputs), *extra)

    def read(self, relative):
        return json.loads((self.scratch / relative).read_text())

    def changed_written_files(self):
        paths = [self.scratch / 'work/WORKSPACE.json', self.scratch / 'work/lanes/main/LANE.json',
                 self.scratch / 'work/LANES.md', self.scratch / 'WORKSPACE_LAYOUT.json',
                 self.scratch / 'CLAUDE.md', self.scratch / 'START_HERE.md',
                 self.scratch / 'ops/workspace_paths.json', self.scratch / 'ops/workspace_paths.py',
                 self.scratch / 'ops/workspace_paths.sh', self.scratch / 'work/LATEST_I12_CHECKPOINT.json']
        paths += sorted((self.scratch / f'work/{PHASE.lower()}').rglob('*'))
        paths += sorted((self.scratch / 'checkpoints/active/I12').rglob('*'))
        return [path for path in paths if path.is_file() and not path.is_symlink()]


class PhaseSwitchAcceptanceTests(PhaseSwitchFixture):
    def test_phase_switch_runs_every_step_and_writes_no_shared_files(self):
        authorities_before = sorted(path.name for path in (self.scratch / 'work').glob('authority_p*'))
        result = self.phase_switch()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertIn(f'phase {PHASE}', result.stdout)

        inputs = self.scratch / f'work/{PHASE.lower()}/passmap/inputs'
        self.assertEqual(json.loads((inputs / 'STAGES.json').read_text()),
                         json.loads((self.inputs / 'STAGES.json').read_text()))
        self.assertEqual(json.loads((inputs / 'FRONTIER.json').read_text()),
                         json.loads((self.inputs / 'FRONTIER.json').read_text()))
        self.assertEqual(json.loads((inputs / 'CONTRACTS.json').read_text()), {'contracts': []})
        self.assertTrue((inputs / 'CONTRACT_SCOPE.json').is_file())
        self.assertTrue((inputs / 'ROADMAP_RULES.json').is_file())
        self.assertTrue((self.scratch / f'work/{PHASE.lower()}/DECISIONS.md').is_file())
        self.assertTrue((self.scratch / f'work/{PHASE.lower()}/research/.keep').is_file())
        registry = self.read(f'work/{PHASE.lower()}/stages/{STAGE}/REGISTRY/registry.json')
        self.assertEqual(registry['stage'], STAGE)
        self.assertEqual(registry['base_seal'], SEALED)
        self.assertEqual(registry['base_commit'], self.base_commit)
        self.assertIn('DEMO_POLICY_V1', registry['contracts'])

        workspace = self.read('work/WORKSPACE.json')
        self.assertEqual((workspace['roadmap']['phase'], workspace['roadmap']['phase_folder']),
                         (PHASE, f'work/{PHASE.lower()}'))
        main = self.read('work/lanes/main/LANE.json')
        self.assertEqual(main['series'][0]['node'], PHASE)
        self.assertEqual(main['series'][0]['record'], f'work/LATEST_{PHASE}_CHECKPOINT.json')
        self.assertIn('I11', main['history_nodes'])

        checked = self.python('ops/workspace_sync.py', '--check')
        self.assertEqual(checked.returncode, 0, checked.stdout)

        checkpoint = self.python('ops/checkpoint.py', 'main', 'switch')
        self.assertEqual(checkpoint.returncode, 0, checkpoint.stderr + checkpoint.stdout)
        record = self.read('work/LATEST_I12_CHECKPOINT.json')
        self.assertEqual(record['checkpoint_id'], 'r626-switch')
        self.assertTrue((self.scratch / record['path']).is_file())

        merge = self.python('ops/contract_manifest.py', 'merge-check', '--tree', str(self.leaf),
                            '--base', self.base_commit, '--dry-run')
        self.assertEqual(merge.returncode, 0, merge.stdout + merge.stderr)
        self.assertIn('MERGE_CONTRACT_CHECK PASS', merge.stdout)

        write_json(self.scratch / f'work/{PHASE.lower()}/stages/{STAGE}/REGISTRY/verdicts.json', {})
        seal = self.run_command('ops/seal_passmap.sh', str(NEXT_SEAL), PHASE,
                                env={'GXB_SEAL_DRY_RUN': '1', 'GATE_EVIDENCE': str(self.scratch / 'gate.json')})
        self.assertEqual(seal.returncode, 0, seal.stderr + seal.stdout)
        self.assertIn(f'SEAL_DRY_RUN_{NEXT_SEAL}_PASS', seal.stdout)
        self.assertEqual(sorted(path.name for path in (self.scratch / 'work').glob('authority_p*')),
                         authorities_before)
        self.assertFalse((self.scratch / f'logs/passmap-seal/{NEXT_SEAL}').exists())
        self.assertTrue((self.scratch / f'tmp/seal_dryrun/{NEXT_SEAL}/logs').is_dir())

        self.restore_into_second_scratch(record)

        for path in self.changed_written_files():
            self.assertEqual(path.stat().st_nlink, 1, f'{path} is hard-linked into another tree')

    def restore_into_second_scratch(self, record):
        second = self.base / 'scratch2'
        second.mkdir()
        authority = second / f'work/authority_p{SEALED}'
        shutil.copytree(self.scratch / f'work/authority_p{SEALED}', authority)
        restored = self.base / 'restored'
        restore = self.run_command(PYTHON, '-B', str(self.scratch / 'ops/checkpoint_archive.py'),
                                   '--base', str(authority), '--restore', str(self.scratch / record['path']),
                                   '--destination', str(restored))
        self.assertEqual(restore.returncode, 0, restore.stderr)
        for label, destination in record['restore_roots'].items():
            # The archive already stores the work root's own paths as work/..., so that label lands at work/.
            destination = 'work' if label == 'work' else destination
            shutil.copytree(restored / label, second / destination, dirs_exist_ok=True)
        shutil.copytree(self.scratch / 'outputs', second / 'outputs', dirs_exist_ok=True)
        shutil.copytree(self.scratch / '.toolchain', second / '.toolchain', symlinks=True)
        shutil.copytree(self.scratch / 'work/backend_i7c4_full/backend',
                        second / 'work/backend_i7c4_full/backend', ignore=shutil.ignore_patterns('worktrees'))
        subprocess.run(['git', '-C', str(second / 'work/backend_i7c4_full/backend'), 'worktree', 'add', '-q',
                        str(second / 'work/backend_i11a'), 'i11a'], check=True, capture_output=True)
        (second / 'work/asset_experimental').mkdir(parents=True, exist_ok=True)
        self.assertTrue((second / 'RULES.md').is_file(), 'restored RULES.md is missing')
        self.assertTrue((second / 'work/RULINGS.md').is_file(), 'restored work/RULINGS.md is missing')
        written = self.run_command(PYTHON, '-B', str(second / 'ops/state.py'), '--write', cwd=second)
        self.assertEqual(written.returncode, 0, written.stdout + written.stderr)
        checked = self.run_command(PYTHON, '-B', str(second / 'ops/state.py'), '--check', cwd=second)
        self.assertEqual(checked.returncode, 0, checked.stdout + checked.stderr)
        next_checkpoint = self.run_command(PYTHON, '-B', str(second / 'ops/checkpoint.py'), 'main', 'restored', cwd=second)
        self.assertEqual(next_checkpoint.returncode, 0, next_checkpoint.stderr + next_checkpoint.stdout)
        for relative in ('CLAUDE.md', 'work/LANES.md', 'work/WORKSPACE.json', 'ops/workspace_paths.py'):
            self.assertEqual((second / relative).stat().st_nlink, 1, relative)


class FallbackOpenTests(PhaseSwitchFixture):
    def test_open_in_fallback_mode_records_the_sealed_head(self):
        canonical = self.scratch / 'work/backend_i7c4_full/backend'
        sealed_head = self.base_commit
        write_text(canonical / 'drift.txt', 'drift\n')
        git(canonical, 'add', '-A')
        git(canonical, 'commit', '-q', '-m', 'drift')
        self.assertNotEqual(git(canonical, 'rev-parse', 'HEAD'), sealed_head)
        (self.scratch / 'work/WORKSPACE.json').unlink()
        result = self.python('ops/contract_registry.py', 'open', 'I11A_CONTROL_CORE')
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        registry = self.read('work/i11/stages/I11A_CONTROL_CORE/REGISTRY/registry.json')
        self.assertEqual(registry['base_commit'], sealed_head)


class PhaseSwitchRefusalTests(PhaseSwitchFixture):
    def test_refuses_a_stage_name(self):
        result = self.python('ops/lane.py', 'phase', STAGE, '--inputs', str(self.inputs))
        self.assertEqual(result.returncode, 1)
        self.assertIn('a stage name is not a phase', result.stderr)
        self.assertFalse((self.scratch / f'work/{PHASE.lower()}').exists())

    def test_refuses_an_unknown_phase(self):
        result = self.python('ops/lane.py', 'phase', 'I13', '--inputs', str(self.inputs))
        self.assertEqual(result.returncode, 1)
        self.assertIn('not a roadmap phase record', result.stderr)

    def test_refuses_an_unclosed_dependency_and_accepts_an_override(self):
        roadmap = self.scratch / f'work/authority_p{SEALED}/hot/records/roadmap/I11.json'
        roadmap.write_text(json.dumps({'nodes': {'I11': {'kind': 'phase_or_subphase', 'status': 'PLANNED',
                                                         'depends_on': []}}}) + '\n')
        refused = self.phase_switch()
        self.assertEqual(refused.returncode, 1)
        self.assertIn('does not show as CLOSED', refused.stderr)
        self.assertFalse((self.scratch / f'work/{PHASE.lower()}').exists())
        self.assertEqual(self.read('work/WORKSPACE.json')['roadmap']['phase'], 'I11')

        overridden = self.phase_switch('--override', 'fixture override')
        self.assertEqual(overridden.returncode, 0, overridden.stderr + overridden.stdout)
        self.assertIn('the lead must log this in work/RULINGS.md', overridden.stdout)
        self.assertTrue((self.scratch / f'work/{PHASE.lower()}').is_dir())

    def test_refuses_an_existing_folder(self):
        (self.scratch / f'work/{PHASE.lower()}').mkdir(parents=True)
        result = self.phase_switch()
        self.assertEqual(result.returncode, 1)
        self.assertIn('already exists', result.stderr)
        self.assertEqual(self.read('work/WORKSPACE.json')['roadmap']['phase'], 'I11')

    def test_refuses_missing_or_invalid_inputs(self):
        (self.inputs / 'STAGES.json').unlink()
        missing = self.phase_switch()
        self.assertEqual(missing.returncode, 1)
        self.assertIn('STAGES.json', missing.stderr)
        self.assertFalse((self.scratch / f'work/{PHASE.lower()}').exists())

        write_json(self.inputs / 'STAGES.json', {STAGE: {'status': 'ACTIVE', 'depends_on': ['I11']}})
        inconsistent = self.phase_switch()
        self.assertEqual(inconsistent.returncode, 1)
        self.assertIn('differs from the sealed roadmap', inconsistent.stderr)

        write_json(self.inputs / 'STAGES.json', {STAGE: {'status': 'ACTIVE', 'depends_on': []}})
        write_json(self.inputs / 'FRONTIER.json', {'stage': 'I12B_ELSEWHERE'})
        unknown = self.phase_switch()
        self.assertEqual(unknown.returncode, 1)
        self.assertIn('is not in STAGES.json', unknown.stderr)

    def test_a_failure_after_the_first_write_rolls_back(self):
        workspace_before = (self.scratch / 'work/WORKSPACE.json').read_text()
        lane_before = (self.scratch / 'work/lanes/main/LANE.json').read_text()
        (self.scratch / 'ops/contract_registry.py').unlink()
        result = self.phase_switch()
        self.assertEqual(result.returncode, 1)
        self.assertIn('contract_registry.py is missing', result.stderr)
        self.assertFalse((self.scratch / f'work/{PHASE.lower()}').exists())
        self.assertEqual((self.scratch / 'work/WORKSPACE.json').read_text(), workspace_before)
        self.assertEqual((self.scratch / 'work/lanes/main/LANE.json').read_text(), lane_before)
        self.assertEqual(self.python('ops/workspace_sync.py', '--check').returncode, 0)


if __name__ == '__main__':
    unittest.main()
