"""Tests for ops/checkpoint.py per series: numbering, legacy mapping, records, handoff, symlinks, fallback.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_checkpoint_series
"""
import contextlib
import importlib.util
import io
import json
import shutil
import subprocess
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path
from unittest.mock import patch

OPS = Path(__file__).resolve().parent
SANDBOX = OPS.parent
sys.path.insert(0, str(OPS))
import checkpoint
import state
import workspace_registry
import workspace_sync
from test_workspace_registry import build_fixture, seed


class CheckpointFixture(unittest.TestCase):
    """A seeded workspace that carries the tools a checkpoint packs, a fake sealed authority and the rules."""
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        shutil.copytree(OPS, self.root / 'ops', dirs_exist_ok=True)
        shutil.copytree(SANDBOX / 'work/workspace_tools', self.root / 'work/workspace_tools', dirs_exist_ok=True)
        (self.root / 'RULES.md').write_text('# Rules\n')
        (self.root / 'work/RULINGS.md').write_text('# Rulings\n')
        (self.root / '.toolchain').mkdir()
        (self.root / '.toolchain/TOOLCHAIN_MANIFEST.json').write_text('{"toolchain": "test"}\n')
        hot = self.root / 'work/authority_p802/hot'
        cold = self.root / 'work/authority_p802/cold'
        cold.mkdir(parents=True, exist_ok=True)
        (hot / 'FILE_MANIFEST.sha256').write_text('')
        (cold / 'FILE_MANIFEST.sha256').write_text('')
        self.stack = contextlib.ExitStack()
        self.start()
        seed(self.root)

    def start(self):
        self.stack.enter_context(patch.object(state, 'W', self.root))
        self.stack.enter_context(patch.object(workspace_sync, 'W', self.root))
        self.stack.enter_context(patch.object(checkpoint, 'W', self.root))
        # test_ops_provenance stubs checkpoint_layout in sys.modules; bind the real functions for this module.
        specification = importlib.util.spec_from_file_location(
            'ws4_checkpoint_layout', SANDBOX / 'work/workspace_tools/checkpoint_layout.py')
        layout = importlib.util.module_from_spec(specification)
        specification.loader.exec_module(layout)
        self.stack.enter_context(patch.object(checkpoint, 'checkpoint_paths', layout.checkpoint_paths))
        self.stack.enter_context(patch.object(checkpoint, 'rotate', layout.rotate))

    def tearDown(self):
        self.stack.close()
        self.temporary.cleanup()

    def run_checkpoint(self, *arguments):
        printed, errors = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(printed), contextlib.redirect_stderr(errors):
            status = checkpoint.main(list(arguments))
        return status, printed.getvalue(), errors.getvalue()

    def record(self, node='I11'):
        return json.loads((self.root / f'work/LATEST_{node}_CHECKPOINT.json').read_text())

    def target(self, *arguments):
        return checkpoint.registry_target(workspace_registry.load(self.root), checkpoint.parse_arguments(list(arguments)))

    def old_zip(self, node, tag):
        folder = self.root / 'checkpoints/old' / node
        folder.mkdir(parents=True, exist_ok=True)
        path = folder / f'gxb1-{node.lower()}-{tag}-cumulative-checkpoint.zip'
        path.write_bytes(b'old')
        return path


class NumberingTests(CheckpointFixture):
    def test_next_number_is_one_past_the_record_and_active_old_zips(self):
        self.assertEqual(checkpoint.next_number('work/LATEST_I11_CHECKPOINT.json', 'I11', 'r'), 2)
        self.assertEqual(checkpoint.next_number('work/LATEST_ASSET_RECOVERY_CHECKPOINT.json', 'ASSET_RECOVERY', 'ar'), 2)
        self.assertEqual(checkpoint.next_number('work/LATEST_ASSET_EXPERIMENTAL_CHECKPOINT.json', 'ASSET_EXPERIMENTAL', 'x'), 2)
        self.old_zip('ASSET_RECOVERY', 'ar24-old')
        self.assertEqual(checkpoint.next_number('work/LATEST_ASSET_RECOVERY_CHECKPOINT.json', 'ASSET_RECOVERY', 'ar'), 25)
        self.old_zip('ASSET_RECOVERY', 'x70-other')
        self.assertEqual(checkpoint.next_number('work/LATEST_ASSET_RECOVERY_CHECKPOINT.json', 'ASSET_RECOVERY', 'ar'), 25)

    def test_history_nodes_continue_the_numbering(self):
        self.old_zip('I9', 'r509-old')
        self.old_zip('I7C-5A', 'r600-old')
        (self.root / 'work/LATEST_I8_CHECKPOINT.json').write_text(json.dumps({'checkpoint_id': 'r550-old'}))
        self.assertEqual(checkpoint.next_number('work/LATEST_I12_CHECKPOINT.json', 'I12', 'r',
                                                ['I7C-*', 'I8', 'I8_5', 'I9']), 601)

    def test_legacy_tags_map_to_their_series(self):
        for arguments, expected in (
                (('r2-x',), ('main', 'r', 'r2-x')),
                (('rp1-x',), ('repair', 'rp', 'rp1-x')),
                (('ar2-x', '--lane', 'asset-recovery'), ('asset', 'ar', 'ar2-x')),
                (('x2-x', '--lane', 'asset-experimental'), ('asset', 'x', 'x2-x')),
                (('a2-x', '--audit'), ('audit', 'a', 'a2-x'))):
            target, tag = self.target(*arguments)
            self.assertEqual((target.lane_name, target.prefix, tag), expected)

    def test_explicit_numbers_must_equal_the_computed_next_number(self):
        self.old_zip('ASSET_RECOVERY', 'ar24-old')
        target, tag = self.target('ar25-ok', '--lane', 'asset-recovery')
        self.assertEqual((target.prefix, tag), ('ar', 'ar25-ok'))
        with self.assertRaises(checkpoint.Refusal):
            self.target('ar24-stale', '--lane', 'asset-recovery')
        with self.assertRaises(checkpoint.Refusal):
            self.target('r9-stale')
        with self.assertRaises(checkpoint.Refusal):
            self.target('ar2-wrong-series', '--audit')

    def test_an_unknown_prefix_is_refused(self):
        with self.assertRaises(workspace_registry.RegistryError):
            self.target('zz2-x')

    def test_by_is_required_when_the_lane_has_several_leads(self):
        path = self.root / 'work/lanes/repair/LANE.json'
        document = json.loads(path.read_text())
        document['leads'].append({'who': 'sol', 'since': '2026-11-28T00:00:00Z'})
        path.write_text(json.dumps(document, indent=2) + '\n')
        with self.assertRaises(checkpoint.Refusal):
            self.target('repair', 'slug')
        target, _ = self.target('repair', 'slug', '--by', 'sol')
        self.assertEqual(target.by, 'sol')


class EndToEndTests(CheckpointFixture):
    def test_a_registry_checkpoint_packs_restores_and_finalises_the_record(self):
        status, _, errors = self.run_checkpoint('main', 'e2e')
        self.assertEqual(status, 0, errors)
        record = self.record()
        self.assertEqual(record['checkpoint_id'], 'r2-e2e')
        self.assertEqual((record['lane'], record['series'], record['by']), ('main', 'r', 'claude-opus'))
        self.assertEqual(record['parent'], {'id': 'r1-test', 'sha256': 'a' * 64})
        self.assertEqual(record['open_tasks'], [])
        self.assertEqual(record['status'], 'CRC_NEW_OBJECT_HASH_ALL_LOGICAL_FILES_RESTORE_PASS')
        self.assertEqual(record['restore']['status'], 'PASS_ALL_CUMULATIVE_WORK_FILES_RESTORED')
        self.assertFalse(Path(record['path']).is_absolute())
        archive = self.root / record['path']
        self.assertTrue(archive.is_file())
        self.assertTrue(archive.with_suffix('.sha256').is_file())
        self.assertTrue(archive.with_suffix('.verification.json').is_file())
        bundle = self.root / record['backend_bundle']['path']
        self.assertTrue(bundle.is_file())
        self.assertEqual(record['backend_bundle']['excludes'], self.facts['base'])
        subprocess.run(['git', '-C', str(self.facts['canonical']), 'bundle', 'verify', str(bundle)],
                       check=True, capture_output=True)
        binding = json.loads((self.root / 'work/i11/CHECKPOINT_BINDING.json').read_text())
        self.assertEqual((binding['series'], binding['checkpoint_id']), ('r', 'r2-e2e'))
        self.assertIn('r2-e2e', (self.root / 'work/LANES.md').read_text())

    def test_the_record_is_pending_inside_the_archive_and_final_on_disk(self):
        status, _, errors = self.run_checkpoint('main', 'pending')
        self.assertEqual(status, 0, errors)
        archive = self.root / self.record()['path']
        with zipfile.ZipFile(archive) as bundle:
            manifest = json.loads(bundle.read('CHECKPOINT.json'))
            row = next(item for item in manifest['files'] if item['path'] == 'work/LATEST_I11_CHECKPOINT.json')
            packed = json.loads(bundle.read('objects/' + row['sha256']))
        self.assertEqual((packed['status'], packed['checkpoint_id']), ('PENDING', 'r2-pending'))
        self.assertEqual(self.record()['status'], 'CRC_NEW_OBJECT_HASH_ALL_LOGICAL_FILES_RESTORE_PASS')

    def test_the_rules_are_packed_at_their_real_paths(self):
        status, _, errors = self.run_checkpoint('main', 'rules')
        self.assertEqual(status, 0, errors)
        archive = self.root / self.record()['path']
        with zipfile.ZipFile(archive) as bundle:
            names = {row['path'] for row in json.loads(bundle.read('CHECKPOINT.json'))['files']}
        self.assertIn('layout/RULES.md', names)
        self.assertIn('work/RULINGS.md', names)
        self.assertNotIn('RULES.md', names)
        self.assertNotIn('RULINGS.md', names)
        self.assertIn('layout', self.record()['restore_roots'])
        self.assertIn('work', self.record()['restore_roots'])

    def test_a_pending_record_is_not_the_lineage_parent(self):
        (self.root / 'work/LATEST_I11_CHECKPOINT.json').write_text(json.dumps(
            {'status': 'PENDING', 'checkpoint_id': 'r2-crashed', 'lane': 'main', 'series': 'r'}) + '\n')
        status, _, errors = self.run_checkpoint('main', 'after-crash')
        self.assertEqual(status, 0, errors)
        record = self.record()
        self.assertEqual(record['checkpoint_id'], 'r3-after-crash')
        self.assertIsNone(record['parent']['id'])

    def test_open_tasks_reports_only_open_and_in_progress_rows(self):
        queue = self.root / 'work/lanes/main/QUEUE.md'
        queue.write_text(queue.read_text() +
                         '| T0010 | DONE | closed | - | 2026-11-28 | - |\n'
                         '| T0011 | OPEN | open | - | 2026-11-28 | - |\n'
                         '| T0012 | IN-PROGRESS | active | - | 2026-11-28 | - |\n')
        status, _, errors = self.run_checkpoint('main', 'open')
        self.assertEqual(status, 0, errors)
        self.assertEqual([row['id'] for row in self.record()['open_tasks']], ['T0011', 'T0012'])

    def test_a_registry_change_while_waiting_for_the_lock_is_refused(self):
        before = self.record()
        real_lock = workspace_registry.lock

        @contextlib.contextmanager
        def changing(name, who, timeout, root=None):
            if name == 'lane-main':
                lane_path = self.root / 'work/lanes/main/LANE.json'
                document = json.loads(lane_path.read_text())
                document['series'][0].update(node='I12', record='work/LATEST_I12_CHECKPOINT.json')
                lane_path.write_text(json.dumps(document, indent=2) + '\n')
                workspace_path = self.root / 'work/WORKSPACE.json'
                workspace = json.loads(workspace_path.read_text())
                workspace['roadmap'].update(phase='I12', phase_folder='work/i12')
                workspace_path.write_text(json.dumps(workspace, indent=2) + '\n')
            with real_lock(name, who, timeout, root):
                yield

        with patch.object(workspace_registry, 'lock', changing):
            status, _, errors = self.run_checkpoint('main', 'race')
        self.assertEqual(status, 1)
        self.assertIn('changed while waiting', errors)
        self.assertEqual(self.record(), before)

    def test_the_asset_lane_checkpoints_each_series_into_its_own_record(self):
        status, _, errors = self.run_checkpoint('asset', 'experimental', '--series', 'x')
        self.assertEqual(status, 0, errors)
        record = self.record('ASSET_EXPERIMENTAL')
        self.assertEqual((record['checkpoint_id'], record['lane'], record['series']), ('x2-experimental', 'asset', 'x'))
        self.assertEqual(self.record('ASSET_RECOVERY')['checkpoint_id'], 'ar1-test')
        self.assertTrue((self.root / 'work/asset_recovery/CHECKPOINT_BINDING_ASSET_EXPERIMENTAL.json').is_file())
        self.assertFalse((self.root / 'work/asset_recovery/CHECKPOINT_BINDING_ASSET_RECOVERY.json').exists())

    def test_a_second_checkpoint_gets_the_next_number(self):
        self.assertEqual(self.run_checkpoint('main', 'one')[0], 0)
        self.assertEqual(self.run_checkpoint('main', 'two')[0], 0)
        self.assertEqual(self.record()['checkpoint_id'], 'r3-two')
        self.assertEqual(self.record()['parent']['id'], 'r2-one')

    def test_a_failed_pack_restores_the_previous_record(self):
        before = self.record()
        with patch.object(checkpoint, 'backend_bundle', side_effect=RuntimeError('boom')):
            with self.assertRaises(RuntimeError):
                self.run_checkpoint('main', 'boom')
        self.assertEqual(self.record(), before)
        self.assertFalse((self.root / 'checkpoints/active/I11/gxb1-i11-r2-boom-cumulative-checkpoint.zip').exists())

    def test_a_missing_handoff_file_refuses_before_writing_the_binding(self):
        binding = self.root / 'work/i11/CHECKPOINT_BINDING.json'
        binding_before = binding.read_text() if binding.is_file() else None
        status, _, errors = self.run_checkpoint('main', 'nohandoff', '--handoff', str(self.root / 'tmp/missing.md'))
        self.assertEqual(status, 1)
        self.assertIn('is not a file', errors)
        self.assertEqual(binding.read_text() if binding.is_file() else None, binding_before)

    def test_a_failed_pack_restores_the_binding_and_the_handoff(self):
        binding = self.root / 'work/i11/CHECKPOINT_BINDING.json'
        handoff_path = self.root / 'work/lanes/main/HANDOFF.md'
        binding_before = binding.read_text() if binding.is_file() else None
        handoff = self.root / 'tmp/handoff.md'
        handoff.write_text('# lead\n\nfresh text\n')
        with patch.object(checkpoint, 'backend_bundle', side_effect=RuntimeError('boom')):
            with self.assertRaises(RuntimeError):
                self.run_checkpoint('main', 'boomhand', '--handoff', str(handoff))
        self.assertEqual(binding.read_text() if binding.is_file() else None, binding_before)
        self.assertNotIn('fresh text', handoff_path.read_text())
        self.assertNotIn('boomhand', binding.read_text() if binding.is_file() else '')

    def test_a_symlink_inside_the_lane_folder_is_refused(self):
        (self.root / 'work/lanes/repair/link').symlink_to(self.root / 'RULES.md')
        status, _, errors = self.run_checkpoint('repair', 'linked')
        self.assertEqual(status, 1)
        self.assertIn('symlink', errors)
        self.assertFalse(list((self.root / 'checkpoints/active').rglob('*repair*')))


class HandoffTests(CheckpointFixture):
    def test_only_the_lead_section_is_replaced(self):
        path = self.root / 'work/lanes/main/HANDOFF.md'
        path.write_text('# Handoff\n\n## claude-opus\n\nold text\n\n## sol\n\nkeep me\n')
        checkpoint.replace_handoff(path, 'claude-opus', '# New\n\nfresh text\n')
        content = path.read_text()
        self.assertIn('fresh text', content)
        self.assertNotIn('old text', content)
        self.assertIn('## sol', content)
        self.assertIn('keep me', content)

    def test_subheadings_and_fenced_lead_headers_do_not_duplicate_on_repeat(self):
        path = self.root / 'work/lanes/main/HANDOFF.md'
        path.write_text(
            '# Handoff\n\n## claude-opus\n\n## Authority\n\nold body\n\n'
            '```markdown\n## sol\nexample\n```\n\n## sol\n\n## Sol Notes\n\nkeep me\n'
        )
        fresh = '## Authority\n\nfresh body\n\n## Next\n\nstep two\n'
        checkpoint.replace_handoff(path, 'claude-opus', fresh)
        first = path.read_text()
        self.assertNotIn('old body', first)
        self.assertEqual(first.count('## Authority'), 1)
        self.assertIn('## sol\n\n## Sol Notes\n\nkeep me\n', first)
        checkpoint.replace_handoff(path, 'claude-opus', fresh)
        self.assertEqual(path.read_text(), first)

    def test_a_handoff_by_a_non_lead_is_refused(self):
        handoff = self.root / 'tmp/handoff.md'
        handoff.write_text('new\n')
        with self.assertRaises(checkpoint.Refusal):
            self.target('asset', 'slug', '--by', 'sol', '--handoff', str(handoff))


class FallbackTests(CheckpointFixture):
    def test_fallback_mode_keeps_todays_record_and_binding_shape(self):
        (self.root / 'work/WORKSPACE.json').unlink()
        status, _, errors = self.run_checkpoint('r7-fallback')
        self.assertEqual(status, 0, errors)
        record = self.record()
        self.assertEqual(record['checkpoint_id'], 'r7-fallback')
        self.assertNotIn('lane', record)
        self.assertNotIn('series', record)
        self.assertEqual(record['status'], 'CRC_NEW_OBJECT_HASH_ALL_LOGICAL_FILES_RESTORE_PASS')
        self.assertTrue((self.root / record['path']).is_file())
        binding = json.loads((self.root / 'work/i11/CHECKPOINT_BINDING.json').read_text())
        self.assertNotIn('series', binding)
        self.assertEqual(binding['checkpoint_id'], 'r7-fallback')


class SideLaneLineTests(CheckpointFixture):
    def test_each_lane_is_listed_once_with_every_series_checkpoint(self):
        facts = state.facts()
        line = next(item for item in state.summary(facts).splitlines() if item.startswith('Side lanes'))
        self.assertIn('asset work/asset_recovery/START_HERE.md, latest checkpoint ar ar1-test, x x1-test', line)
        self.assertEqual(line.count('work/asset_recovery/START_HERE.md'), 1)
        self.assertNotIn('asset-recovery', line)
        self.assertNotIn('asset-experimental', line)


if __name__ == '__main__':
    unittest.main()
