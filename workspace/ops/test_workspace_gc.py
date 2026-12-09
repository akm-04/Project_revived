"""Tests for ops/workspace_gc.py on a throwaway workspace.

Run: cd ops && ../../../.toolchain/bin/python3 -B -m unittest test_workspace_gc
"""
import contextlib
import fcntl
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
import workspace_gc
import workspace_registry
from test_workspace_registry import build_fixture, seed

DAYS = 86400


def run(root, *arguments):
    printed = io.StringIO()
    with contextlib.redirect_stdout(printed), contextlib.redirect_stderr(printed):
        status = workspace_gc.main(['--root', str(root), *arguments])
    return status, printed.getvalue()


def make_old(path, days=30):
    stamp = time.time() - days * DAYS
    for directory, names, files in os.walk(path):
        for name in names + files:
            os.utime(Path(directory) / name, (stamp, stamp), follow_symlinks=False)
    os.utime(path, (stamp, stamp))


def make_directory(root, relative, old_days=None):
    path = Path(root) / relative
    path.mkdir(parents=True, exist_ok=True)
    (path / 'content.bin').write_bytes(b'fixture')
    if old_days is not None:
        make_old(path, old_days)
    return path


def commit_at(tree, name, days):
    (tree / name).write_text(name)
    subprocess.run(['git', '-C', str(tree), 'add', '-A'], check=True)
    stamp = f'{int(time.time() - days * DAYS)} +0000'
    environment = dict(os.environ, GIT_AUTHOR_DATE=stamp, GIT_COMMITTER_DATE=stamp)
    subprocess.run(['git', '-C', str(tree), '-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', name],
                   check=True, env=environment)
    return subprocess.run(['git', '-C', str(tree), 'rev-parse', 'HEAD'],
                          capture_output=True, text=True, check=True).stdout.strip()


def read_registry(root):
    return json.loads((Path(root) / 'work/WORKSPACE.json').read_text())


def write_registry(root, document):
    (Path(root) / 'work/WORKSPACE.json').write_text(json.dumps(document, indent=2) + '\n')


def plan(root):
    output = Path(root) / 'plan.json'
    status, printed = run(root, 'plan', '--out', str(output))
    if status != 0:
        raise AssertionError(printed)
    return json.loads(output.read_text())


def archive_plan(root):
    output = Path(root) / 'archive-plan.json'
    status, printed = run(root, 'archive', '--out', str(output))
    if status != 0:
        raise AssertionError(printed)
    return json.loads(output.read_text())


def rows_by_rule(document, rule):
    return [row for row in document['rows'] if row['rule'] == rule]


class GcTestCase(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.facts = build_fixture(self.temporary.name)
        self.root = self.facts['root']
        seed(self.root)

    def tearDown(self):
        self.temporary.cleanup()

    def queue(self, lane, text):
        path = self.root / 'work' / 'lanes' / lane / 'QUEUE.md'
        path.write_text('# Queue\n\n| id | status | task | branch | created | notes |\n|---|---|---|---|---|---|\n' + text)

    def closed_queue(self, lane, text):
        path = self.root / 'work' / 'lanes' / lane / 'QUEUE_DONE.md'
        path.write_text('# Done\n\n| id | status | task | branch | created | notes |\n|---|---|---|---|---|---|\n' + text)


class PlanRuleTests(GcTestCase):
    def test_scratch_rule_deletes_only_old_closed_tasks(self):
        self.queue('main', '| T0001 | DONE | closed | - | 2026-01-01 | |\n'
                            '| T0002 | OPEN | open | - | 2026-01-01 | |\n'
                            '| T0005 | DONE | recent | - | 2026-01-01 | |\n')
        self.closed_queue('main', '| T0003 | DROPPED | dropped | - | 2026-01-01 | |\n')
        make_directory(self.root, 'tmp/main/T0001', old_days=30)
        make_directory(self.root, 'tmp/main/T0002', old_days=30)
        make_directory(self.root, 'tmp/main/T0003', old_days=30)
        make_directory(self.root, 'tmp/main/T0005', old_days=0)
        document = plan(self.root)
        scratch = sorted(row['path'] for row in rows_by_rule(document, workspace_gc.RULE_SCRATCH))
        self.assertEqual(scratch, ['tmp/main/T0001', 'tmp/main/T0003'])

    def test_tmp_top_level_skips_protected_worktree_cited_and_lane_parents(self):
        make_directory(self.root, 'tmp/unreferenced', old_days=30)
        make_directory(self.root, 'tmp/recent_unreferenced')
        make_directory(self.root, 'tmp/virtualclient', old_days=30)
        make_directory(self.root, 'tmp/cited', old_days=30)
        note = self.root / 'work/i11/research/note.md'
        note.parent.mkdir(parents=True, exist_ok=True)
        note.write_text('scratch at tmp/cited is still in use\n')
        make_directory(self.root, 'tmp/main', old_days=30)
        subprocess.run(['git', '-C', str(self.facts['canonical']), 'worktree', 'add', '-q', '-b', 'scratch/registered',
                        str(self.root / 'tmp/registered_leaf'), 'i11a'], check=True)
        document = plan(self.root)
        found = sorted(row['path'] for row in rows_by_rule(document, workspace_gc.RULE_TMP))
        self.assertEqual(found, ['tmp/unreferenced'])

    def test_a_closed_phase_document_protects_a_tmp_row(self):
        make_directory(self.root, 'tmp/closed_cited', old_days=30)
        note = self.root / 'work/i9/stages/I9-10/evidence/note.md'
        note.parent.mkdir(parents=True, exist_ok=True)
        note.write_text('the qualification ledger lives at tmp/closed_cited\n')
        document = plan(self.root)
        found = sorted(row['path'] for row in rows_by_rule(document, workspace_gc.RULE_TMP))
        self.assertNotIn('tmp/closed_cited', found)

    def test_go_cache_rule_respects_its_budget(self):
        cache = make_directory(self.root, 'tmp/cache/tools_r4/go-build', old_days=30)
        document = read_registry(self.root)
        document['budgets']['go_cache_gb'] = 0
        write_registry(self.root, document)
        planned = plan(self.root)
        go_rows = rows_by_rule(planned, workspace_gc.RULE_GO)
        self.assertEqual([row['path'] for row in go_rows], ['tmp/cache/tools_r4/go-build'])
        self.assertEqual(go_rows[0]['budget'], 0)
        document['budgets']['go_cache_gb'] = 1
        write_registry(self.root, document)
        self.assertEqual(rows_by_rule(plan(self.root), workspace_gc.RULE_GO), [])
        self.assertTrue(cache.is_dir())

    def test_leaf_rule_selects_only_old_merged_clean_unpinned_leaves(self):
        integration = self.facts['integration']
        canonical = self.facts['canonical']
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', '-b', 'leaf/old'], check=True)
        commit_at(integration, 'old.txt', days=30)
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', 'i11a'], check=True)
        subprocess.run(['git', '-C', str(integration), '-c', 'user.name=t', '-c', 'user.email=t@t',
                        'merge', '-q', '--no-ff', '-m', 'merge old', 'leaf/old'], check=True)
        (self.root / 'work/leaves/main').mkdir(parents=True, exist_ok=True)
        subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q',
                        str(self.root / 'work/leaves/main/old'), 'leaf/old'], check=True)

        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', '-b', 'leaf/new'], check=True)
        commit_at(integration, 'new.txt', days=1)
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', 'i11a'], check=True)
        subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q',
                        str(self.root / 'work/leaves/main/new'), 'leaf/new'], check=True)

        subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q', '-b', 'leaf/recent',
                        str(self.root / 'work/leaves/main/recent'), 'i11a'], check=True)

        subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q', '-b', 'leaf/dirty',
                        str(self.root / 'work/leaves/main/dirty'), 'leaf/old'], check=True)
        (self.root / 'work/leaves/main/dirty/untracked.txt').write_text('dirty')

        document = read_registry(self.root)
        document['layout']['preserved_work_dependencies']['backend_leaf_preserved'] = 'fixture preserved leaf'
        write_registry(self.root, document)
        (self.root / 'work').mkdir(parents=True, exist_ok=True)
        subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q', '-b', 'leaf/preserved',
                        str(self.root / 'work/backend_leaf_preserved'), 'leaf/old'], check=True)

        planned = plan(self.root)
        leaves = sorted(row['path'] for row in rows_by_rule(planned, workspace_gc.RULE_LEAF))
        self.assertEqual(leaves, ['work/leaves/main/old'])
        self.assertEqual(rows_by_rule(planned, workspace_gc.RULE_LEAF)[0]['head'],
                         subprocess.run(['git', '-C', str(canonical), 'rev-parse', 'leaf/old'],
                                        capture_output=True, text=True, check=True).stdout.strip())

    def test_leaf_rule_takes_a_detached_leaf_only_when_its_head_is_merged(self):
        integration = self.facts['integration']
        canonical = self.facts['canonical']
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', '-b', 'leaf/merged'], check=True)
        commit_at(integration, 'merged.txt', days=30)
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', 'i11a'], check=True)
        subprocess.run(['git', '-C', str(integration), '-c', 'user.name=t', '-c', 'user.email=t@t',
                        'merge', '-q', '--no-ff', '-m', 'merge merged', 'leaf/merged'], check=True)
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', '-b', 'leaf/unmerged'], check=True)
        commit_at(integration, 'unmerged.txt', days=30)
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', 'i11a'], check=True)
        (self.root / 'work/leaves/main').mkdir(parents=True, exist_ok=True)
        for name, branch in (('detached_merged', 'leaf/merged'), ('detached_unmerged', 'leaf/unmerged')):
            subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q', '--detach',
                            str(self.root / 'work/leaves/main' / name), branch], check=True)

        planned = plan(self.root)
        leaves = sorted(row['path'] for row in rows_by_rule(planned, workspace_gc.RULE_LEAF))
        self.assertEqual(leaves, ['work/leaves/main/detached_merged'])
        status, printed = run(self.root, 'apply', str(self.root / 'plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertFalse((self.root / 'work/leaves/main/detached_merged').exists())
        self.assertTrue((self.root / 'work/leaves/main/detached_unmerged').is_dir())

    def test_every_protected_root_is_never_a_delete_row(self):
        document_registry = read_registry(self.root)
        for relative in document_registry['protected_roots']:
            path = self.root / relative
            if path.exists() or path.is_symlink():
                continue
            if relative.endswith('.lock'):
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('')
            else:
                make_directory(self.root, relative, old_days=30)
        planned = plan(self.root)
        for row in planned['rows']:
            for relative in document_registry['protected_roots']:
                self.assertFalse(row['path'] == relative or row['path'].startswith(relative + '/'),
                                 f'{row["path"]} is inside protected root {relative}')

    def test_canonical_and_integration_tree_are_never_rows(self):
        planned = plan(self.root)
        paths = {row['path'] for row in planned['rows']}
        self.assertNotIn('work/backend_i7c4_full/backend', paths)
        self.assertNotIn('work/backend_i11a', paths)

    def test_plan_row_shape_and_total(self):
        make_directory(self.root, 'tmp/unreferenced', old_days=30)
        planned = plan(self.root)
        self.assertEqual(planned['format'], workspace_gc.PLAN_FORMAT)
        self.assertEqual(planned['total']['rows'], len(planned['rows']))
        self.assertEqual(planned['total']['bytes'], sum(row['bytes'] for row in planned['rows']))
        for row in planned['rows']:
            for key in ('path', 'rule', 'bytes', 'dev', 'ino', 'mtime'):
                self.assertIn(key, row)


class ApplyTests(GcTestCase):
    def test_apply_skips_a_changed_row_and_then_deletes(self):
        self.queue('main', '| T0001 | DONE | closed | - | 2026-01-01 | |\n')
        target = make_directory(self.root, 'tmp/main/T0001', old_days=30)
        planned = plan(self.root)
        plan_path = self.root / 'plan.json'
        (target / 'content.bin').write_bytes(b'changed after the plan')
        status, printed = run(self.root, 'apply', str(plan_path))
        self.assertEqual(status, 0, printed)
        self.assertIn('SKIPPED tmp/main/T0001', printed)
        self.assertIn('changed since the plan', printed)
        self.assertTrue(target.is_dir())
        make_old(target, 30)
        planned = plan(self.root)
        status, printed = run(self.root, 'apply', str(plan_path))
        self.assertEqual(status, 0, printed)
        self.assertIn('DELETED tmp/main/T0001', printed)
        self.assertFalse(target.exists())

    def test_apply_removes_a_merged_leaf_with_git_worktree_remove(self):
        integration = self.facts['integration']
        canonical = self.facts['canonical']
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', '-b', 'leaf/old'], check=True)
        commit_at(integration, 'old.txt', days=30)
        subprocess.run(['git', '-C', str(integration), 'checkout', '-q', 'i11a'], check=True)
        subprocess.run(['git', '-C', str(integration), '-c', 'user.name=t', '-c', 'user.email=t@t',
                        'merge', '-q', '--no-ff', '-m', 'merge old', 'leaf/old'], check=True)
        leaf = self.root / 'work/leaves/main/old'
        leaf.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(['git', '-C', str(canonical), 'worktree', 'add', '-q', str(leaf), 'leaf/old'], check=True)
        plan(self.root)
        status, printed = run(self.root, 'apply', str(self.root / 'plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertIn('DELETED work/leaves/main/old', printed)
        self.assertFalse(leaf.exists())
        listing = subprocess.run(['git', '-C', str(canonical), 'worktree', 'list', '--porcelain'],
                                 capture_output=True, text=True, check=True).stdout
        self.assertNotIn(str(leaf), listing)


    def test_apply_skips_a_candidate_with_a_live_process_cwd(self):
        target = make_directory(self.root, 'tmp/unreferenced', old_days=30)
        plan(self.root)
        proc = self.root / 'proc'
        (proc / '4242').mkdir(parents=True)
        os.symlink(target, proc / '4242/cwd')
        with patch.object(workspace_gc, 'PROC_ROOT', proc):
            status, printed = run(self.root, 'apply', str(self.root / 'plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertIn('SKIPPED tmp/unreferenced', printed)
        self.assertIn('process working directory', printed)
        self.assertTrue(target.is_dir())

    def test_apply_refuses_when_the_workspace_lock_is_held(self):
        target = make_directory(self.root, 'tmp/unreferenced', old_days=30)
        plan(self.root)
        lock_path = self.root / 'tmp/locks/workspace.lock'
        handle = open(lock_path, 'a+')
        try:
            handle.write('owner 999999 phantom --write 2026-11-28T00:00:00Z\n')
            handle.flush()
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            with patch.object(workspace_gc, 'LOCK_TIMEOUT', 0.1):
                status, printed = run(self.root, 'apply', str(self.root / 'plan.json'))
        finally:
            handle.close()
        self.assertEqual(status, 1)
        self.assertIn('timed out', printed)
        self.assertTrue(target.is_dir())

    def test_a_failed_go_clean_is_failed_and_nonzero(self):
        cache = make_directory(self.root, 'tmp/cache/tools_r4/go-build', old_days=30)
        document = read_registry(self.root)
        document['budgets']['go_cache_gb'] = 0
        write_registry(self.root, document)
        plan(self.root)
        with patch.object(workspace_gc, 'clean_go_cache', return_value=(False, 'boom')):
            status, printed = run(self.root, 'apply', str(self.root / 'plan.json'))
        self.assertEqual(status, 1)
        self.assertIn('FAILED tmp/cache/tools_r4/go-build', printed)
        self.assertIn('boom', printed)
        self.assertTrue(cache.is_dir())

    def test_worktree_entries_fails_closed_when_git_fails(self):
        registry = workspace_registry.load(self.root)
        with patch.object(workspace_gc.worktree_index, 'list_worktrees', side_effect=RuntimeError('git worktree list failed')):
            with self.assertRaises(RuntimeError):
                workspace_gc.worktree_entries(self.root, registry)

    def test_recheck_scratch_refuses_newly_protected_root(self):
        self.queue('main', '| T0001 | DONE | closed | - | 2026-01-01 | |\n')
        target = make_directory(self.root, 'tmp/main/T0001', old_days=30)
        plan(self.root)
        document = read_registry(self.root)
        document['protected_roots'].append('tmp/main/T0001')
        write_registry(self.root, document)
        status, printed = run(self.root, 'apply', str(self.root / 'plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertIn('SKIPPED tmp/main/T0001', printed)
        self.assertIn('forbidden or protected', printed)
        self.assertTrue(target.is_dir())


class ArchiveTests(GcTestCase):
    def setUp(self):
        super().setUp()
        shutil.rmtree(self.root / 'work/authority_p802')
        (self.root / 'outputs/gxb-backend-pass-802.0-passmap.complete.json').unlink()
        for generation in range(100, 106):
            make_directory(self.root, f'work/authority_p{generation}')
        shutil.rmtree(self.root / 'work/authority_p101')
        (self.root / 'work/authority_p101').symlink_to('../old/authority-workspaces/authority_p101')
        document = read_registry(self.root)
        document['layout']['preserved_work_dependencies']['authority_p102'] = 'fixture preserved'
        document['layout'].setdefault('compatibility_links', []).append(
            {'path': 'work/authority_p101', 'target': 'old/authority-workspaces/authority_p101'})
        write_registry(self.root, document)
        record_path = self.root / 'work/LATEST_I11_CHECKPOINT.json'
        record = json.loads(record_path.read_text())
        record['base_generation'] = 100
        record_path.write_text(json.dumps(record, indent=2) + '\n')
        for generation in range(100, 106):
            make_directory(self.root, f'logs/passmap-seal/{generation}')
        for generation in (103, 104, 105):
            (self.root / f'outputs/gxb-backend-pass-{generation}.0-passmap.complete.json').write_text(
                json.dumps({'generation': generation}))

    def passing_records(self):
        for record in ('LATEST_I11_CHECKPOINT.json', 'LATEST_ASSET_RECOVERY_CHECKPOINT.json',
                       'LATEST_ASSET_EXPERIMENTAL_CHECKPOINT.json', 'LATEST_AUDIT_CHECKPOINT.json'):
            path = self.root / 'work' / record
            document = json.loads(path.read_text())
            document['restore'] = {'status': 'PASS_FIXTURE_RESTORE'}
            path.write_text(json.dumps(document, indent=2) + '\n')
        (self.root / 'work/LATEST_REPAIR_CHECKPOINT.json').write_text(json.dumps(
            {'checkpoint_id': 'rp1-fixture', 'restore': {'status': 'PASS_FIXTURE_RESTORE'}}, indent=2) + '\n')

    def test_archive_plan_skips_symlinks_pins_bases_and_the_newest_two(self):
        planned = archive_plan(self.root)
        authorities = [row['path'] for row in rows_by_rule(planned, workspace_gc.RULE_AUTHORITY)]
        self.assertEqual(authorities, ['work/authority_p103'])
        self.assertEqual(rows_by_rule(planned, workspace_gc.RULE_AUTHORITY)[0]['destination'],
                         'old/authority-workspaces/authority_p103')
        logs = sorted(row['path'] for row in rows_by_rule(planned, workspace_gc.RULE_SEAL_LOG))
        self.assertEqual(logs, ['logs/passmap-seal/100', 'logs/passmap-seal/101', 'logs/passmap-seal/102'])
        self.assertFalse(planned['restore_evidence']['ok'])
        self.assertTrue(any('REPAIR' in problem for problem in planned['restore_evidence']['problems']))

    def test_archive_apply_refuses_without_restore_evidence(self):
        archive_plan(self.root)
        status, printed = run(self.root, 'archive', 'apply', str(self.root / 'archive-plan.json'))
        self.assertEqual(status, 1)
        self.assertIn('REFUSED', printed)
        self.assertTrue((self.root / 'work/authority_p103').is_dir())
        self.assertTrue((self.root / 'logs/passmap-seal/100').is_dir())
        self.assertFalse((self.root / 'old/logs/passmap-seal/100').exists())

    def test_a_base_named_by_a_retained_verification_or_checkpoint_is_never_planned(self):
        verification = self.root / 'checkpoints/active/I9/gxb1-i9-r156.verification.json'
        verification.parent.mkdir(parents=True, exist_ok=True)
        verification.write_text(json.dumps({'base_generation': 103}))
        record = self.root / 'checkpoints/active/I9/CHECKPOINT.json'
        record.write_text(json.dumps({'checkpoint_id': 'r156', 'base_pass': '104.0'}))
        planned = archive_plan(self.root)
        authorities = [row['path'] for row in rows_by_rule(planned, workspace_gc.RULE_AUTHORITY)]
        self.assertEqual(authorities, [])

    def test_archive_apply_repairs_a_move_that_crashed_before_the_symlink(self):
        self.passing_records()
        archive_plan(self.root)
        destination = self.root / 'old/authority-workspaces/authority_p103'
        destination.parent.mkdir(parents=True, exist_ok=True)
        shutil.move(str(self.root / 'work/authority_p103'), str(destination))
        status, printed = run(self.root, 'archive', 'apply', str(self.root / 'archive-plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertIn('LINKED work/authority_p103 -> old/authority-workspaces/authority_p103', printed)
        link = self.root / 'work/authority_p103'
        self.assertTrue(link.is_symlink())
        self.assertEqual(os.readlink(link), '../old/authority-workspaces/authority_p103')

    def test_archive_apply_refuses_a_destination_outside_the_archive(self):
        self.passing_records()
        planned = archive_plan(self.root)
        for row in planned['rows']:
            if row['rule'] == workspace_gc.RULE_AUTHORITY:
                row['destination'] = '../escaped/authority_p103'
        (self.root / 'archive-plan.json').write_text(json.dumps(planned))
        status, printed = run(self.root, 'archive', 'apply', str(self.root / 'archive-plan.json'))
        self.assertEqual(status, 1)
        self.assertIn('REFUSED', printed)
        self.assertTrue((self.root / 'work/authority_p103').is_dir())
        self.assertFalse((self.root.parent / 'escaped').exists())

    def test_archive_apply_refuses_when_the_workspace_lock_is_held(self):
        self.passing_records()
        archive_plan(self.root)
        lock_path = self.root / 'tmp/locks/workspace.lock'
        handle = open(lock_path, 'a+')
        try:
            handle.write('owner 999999 phantom --write 2026-11-28T00:00:00Z\n')
            handle.flush()
            fcntl.flock(handle.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            with patch.object(workspace_gc, 'LOCK_TIMEOUT', 0.1):
                status, printed = run(self.root, 'archive', 'apply', str(self.root / 'archive-plan.json'))
        finally:
            handle.close()
        self.assertEqual(status, 1)
        self.assertIn('timed out', printed)
        self.assertTrue((self.root / 'work/authority_p103').is_dir())

    def test_archive_apply_moves_and_leaves_a_symlink(self):
        self.passing_records()
        archive_plan(self.root)
        status, printed = run(self.root, 'archive', 'apply', str(self.root / 'archive-plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertIn('MOVED work/authority_p103 -> old/authority-workspaces/authority_p103', printed)
        self.assertTrue((self.root / 'old/authority-workspaces/authority_p103').is_dir())
        link = self.root / 'work/authority_p103'
        self.assertTrue(link.is_symlink())
        self.assertEqual(os.readlink(link), '../old/authority-workspaces/authority_p103')
        self.assertIn('MOVED logs/passmap-seal/100 -> old/logs/passmap-seal/100', printed)
        self.assertTrue((self.root / 'old/logs/passmap-seal/100').is_dir())
        self.assertTrue((self.root / 'logs/passmap-seal/103').is_dir())
        self.assertTrue((self.root / 'logs/passmap-seal/104').is_dir())
        self.assertTrue((self.root / 'logs/passmap-seal/105').is_dir())

    def test_seal_log_apply_does_not_need_restore_evidence(self):
        for path in (self.root / 'work').glob('authority_p*'):
            path.unlink() if path.is_symlink() else shutil.rmtree(path)
        for generation in range(100, 106):
            make_directory(self.root, f'logs/passmap-seal/{generation}')
        for generation in (103, 104, 105):
            (self.root / f'outputs/gxb-backend-pass-{generation}.0-passmap.complete.json').write_text(
                json.dumps({'generation': generation}))
        archive_plan(self.root)
        status, printed = run(self.root, 'archive', 'apply', str(self.root / 'archive-plan.json'))
        self.assertEqual(status, 0, printed)
        self.assertFalse((self.root / 'logs/passmap-seal/100').exists())
        self.assertTrue((self.root / 'old/logs/passmap-seal/100').is_dir())


class SpaceWatchTests(GcTestCase):
    def test_unexplained_directories_flags_the_deepest_unregistered_directory(self):
        sizes = {Path('/a'): 100, Path('/a/b'): 60, Path('/a/c'): 30}
        flagged = workspace_gc.unexplained_directories(sizes, [Path('/a/c')], 20)
        self.assertEqual(flagged, [{'path': '/a/b', 'bytes': 60}])

    def test_container_loose_bytes_are_not_flagged_but_its_children_are(self):
        sizes = {Path('/a'): 100, Path('/a/b'): 30, Path('/a/c'): 5}
        self.assertEqual(workspace_gc.unexplained_directories(sizes, [], 20, [Path('/a')]),
                         [{'path': '/a/b', 'bytes': 30}])
        self.assertEqual([row['path'] for row in workspace_gc.unexplained_directories(sizes, [], 20)],
                         ['/a', '/a/b'])

    def test_stale_files_keeps_recent_files_and_drops_old_or_oversized_idle_ones(self):
        directory = self.root / 'tmp/cache/go/tmp'
        directory.mkdir(parents=True)
        old, fresh, oversized, writing = (directory / name for name in ('old', 'fresh', 'oversized', 'writing'))
        old.write_bytes(b'x')
        fresh.write_bytes(b'x')
        oversized.write_bytes(b'x' * 100)
        writing.write_bytes(b'x' * 100)
        os.utime(old, (time.time() - 2 * DAYS, time.time() - 2 * DAYS))
        os.utime(oversized, (time.time() - 3600, time.time() - 3600))
        detail = workspace_gc.prune_stale_files(directory, DAYS, 50, time.time())
        self.assertEqual(detail, 'removed 2 file(s), 101 bytes')
        self.assertEqual(sorted(path.name for path in directory.iterdir()), ['fresh', 'writing'])

    def test_watch_prunes_registered_roots_and_writes_the_report(self):
        document = read_registry(self.root)
        document['space'] = {'scan': [{'path': '.', 'depth': 2}], 'unknown_gb': 0.000005,
                             'roots': [{'path': 'tmp/cache/go/tmp', 'budget_gb': 1, 'prune': 'stale-files',
                                        'age_hours': 1}]}
        write_registry(self.root, document)
        stale = self.root / 'tmp/cache/go/tmp/leftover'
        stale.parent.mkdir(parents=True)
        stale.write_bytes(b'x')
        os.utime(stale, (time.time() - DAYS, time.time() - DAYS))
        (make_directory(self.root, 'tmp/unregistered') / 'large.bin').write_bytes(b'x' * 10000)
        status, printed = run(self.root, 'watch', '--prune')
        self.assertEqual(status, 0, printed)
        self.assertFalse(stale.exists())
        report = json.loads((self.root / workspace_gc.SPACE_REPORT).read_text())
        self.assertEqual(report['roots'][0]['path'], 'tmp/cache/go/tmp')
        self.assertIn(str(self.root / 'tmp/unregistered'), [row['path'] for row in report['unknown']])
        self.assertIn('disk:', printed)
        self.assertTrue((self.root / workspace_gc.SPACE_HISTORY).is_file())


if __name__ == '__main__':
    unittest.main()
