"""Tests for ops/opencode_dispatch.py with a fake opencode executable.

Run: cd ops && ../.toolchain/bin/python3 -B -m unittest test_opencode_dispatch
"""
import contextlib
import email.message
import io
import argparse
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
import unittest
import urllib.error
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest import mock

OPS = Path(__file__).resolve().parent
sys.path.insert(0, str(OPS))
import opencode_dispatch

SCRATCH = OPS.parent / 'tmp' / 'fleet_ws'
PEAK_MOMENT = datetime(2026, 11, 27, 2, 0, tzinfo=timezone.utc)
OFF_PEAK_MOMENT = datetime(2026, 11, 27, 19, 0, tzinfo=timezone.utc)

FAKE_BODY = '''
import json, os, subprocess, sys, time
mode = os.environ.get('FAKE_OPENCODE_MODE', 'success')
marker = os.environ.get('FAKE_OPENCODE_MARKER')
session = os.environ.get('FAKE_SESSION_ID', 'ses_fake')
args_file = os.environ.get('FAKE_ARGS_FILE')

if len(sys.argv) > 1 and sys.argv[1] == 'api':
    compact_marker = os.environ.get('FAKE_COMPACT_MARKER')
    if 'post' in sys.argv:
        with open(compact_marker, 'a') as handle:
            handle.write('compact\\n')
        print(json.dumps({'data': {'id': 'msg_compact', 'type': 'compaction'}}))
        sys.exit(0)
    count = len(open(compact_marker).read().splitlines()) if compact_marker and os.path.exists(compact_marker) else 0
    print(json.dumps({'data': [{'type': 'compaction', 'id': 'msg_%d' % index} for index in range(count)]}))
    sys.exit(0)

if marker:
    with open(marker, 'a') as handle:
        handle.write('called\\n')
if args_file:
    with open(args_file, 'w') as handle:
        json.dump(sys.argv, handle)
operator_file = os.environ.get('FAKE_OPERATOR_FILE')
if operator_file:
    password_file = os.environ.get('GXB_OPERATOR_PASSWORD_FILE')
    exists = bool(password_file and os.path.isfile(password_file))
    info = {'path': password_file, 'exists': exists,
            'mode': oct(os.stat(password_file).st_mode & 0o777) if exists else None}
    with open(operator_file, 'w') as handle:
        json.dump(info, handle)

def step_finish(reason, input_tokens=0, output_tokens=0, reasoning=0, read=0, write=0, cost=0, stamp=None):
    part = {'type': 'step-finish', 'reason': reason, 'cost': cost,
            'tokens': {'input': input_tokens, 'output': output_tokens, 'reasoning': reasoning,
                       'cache': {'read': read, 'write': write}}}
    event = {'type': 'step_finish', 'sessionID': session, 'part': part}
    if stamp is not None:
        event['timestamp'] = stamp
    print(json.dumps(event), flush=True)

def text(value, message='m1', stamp=None):
    event = {'type': 'text', 'sessionID': session, 'part': {'type': 'text', 'messageID': message, 'text': value}}
    if stamp is not None:
        event['timestamp'] = stamp
    print(json.dumps(event), flush=True)

if mode == 'success':
    text('OK')
    context_tokens = int(os.environ.get('FAKE_CONTEXT_TOKENS', '0'))
    if context_tokens:
        step_finish('stop', context_tokens, 1)
    sys.exit(0)
if mode == 'timed':
    print(json.dumps({'type': 'step_start', 'sessionID': session, 'timestamp': 1000,
                      'part': {'type': 'step-start', 'messageID': 'm1'}}), flush=True)
    text('OK', stamp=1600)
    step_finish('stop', 100, 20, 5, 50, 0, 0, stamp=2000)
    sys.exit(0)
if mode == 'tool_execute':
    print(json.dumps({'type': 'step_start', 'sessionID': session, 'timestamp': 1000,
                      'part': {'type': 'step-start', 'messageID': 'm1'}}), flush=True)
    print(json.dumps({'type': 'tool_use', 'sessionID': session, 'timestamp': 1500, 'part': {
        'type': 'tool', 'messageID': 'm1', 'tool': 'execute', 'state': {'status': 'completed',
        'input': {'code': 'return await tools.read({ path: "sample.txt" })'},
        'metadata': {'metadata': {'toolCalls': [{'tool': 'read', 'status': 'completed',
                                                 'input': {'path': 'sample.txt'}}]}}}}}), flush=True)
    step_finish('tool-calls', 40, 10, 2, 200, 0, 0, stamp=1600)
    print(json.dumps({'type': 'step_start', 'sessionID': session, 'timestamp': 1700,
                      'part': {'type': 'step-start', 'messageID': 'm2'}}), flush=True)
    text('done', message='m2', stamp=1900)
    step_finish('stop', 30, 5, 0, 300, 0, 0, stamp=2000)
    sys.exit(0)
if mode == 'invalid_tool':
    print(json.dumps({'type': 'step_start', 'sessionID': session, 'timestamp': 1000,
                      'part': {'type': 'step-start', 'messageID': 'm1'}}), flush=True)
    print(json.dumps({'type': 'tool_use', 'sessionID': session, 'timestamp': 1400, 'part': {
        'type': 'tool', 'messageID': 'm1', 'tool': 'shell', 'state': {'status': 'error',
        'input': {}, 'error': 'bad arguments'}}}), flush=True)
    step_finish('tool-calls', 10, 1, 0, 0, 0, 0, stamp=1500)
    text('recovered', message='m2', stamp=1700)
    step_finish('stop', 10, 2, 0, 0, 0, 0, stamp=1800)
    sys.exit(0)
def model_argument():
    return sys.argv[sys.argv.index('--model') + 1] if '--model' in sys.argv else ''

if mode == 'free_limit':
    retry_ms = int(os.environ.get('FAKE_FREE_LIMIT_RETRY_MS', '60000'))
    print(json.dumps({'type': 'error', 'sessionID': session,
                      'error': {'type': 'provider.free-limit', 'message': 'free usage limit reached',
                                'retryAfterMs': retry_ms}}), flush=True)
    sys.exit(1)
if mode in ('error_go', 'unavailable_go'):
    if not model_argument().startswith('opencode-go/'):
        text('OK')
        sys.exit(0)
    if mode == 'unavailable_go':
        print(json.dumps({'type': 'error', 'sessionID': session,
                          'error': {'type': 'provider.no-route', 'message': 'Model unavailable'}}), flush=True)
    else:
        print(json.dumps({'type': 'error', 'sessionID': session,
                          'error': {'type': 'provider.internal', 'message': 'upstream 500'}}), flush=True)
    sys.exit(1)
if mode == 'error_no_route':
    print(json.dumps({'type': 'error', 'sessionID': session,
                      'error': {'type': 'provider.no-route', 'message': 'Model unavailable'}}), flush=True)
    sys.exit(1)
if mode in ('error_provider', 'error_provider_once', 'error_usage_once'):
    once_file = os.environ.get('FAKE_ONCE_FILE')
    if mode != 'error_provider' and once_file and os.path.exists(once_file):
        text('OK')
        sys.exit(0)
    if once_file:
        with open(once_file, 'w') as handle:
            handle.write('failed\\n')
    if mode == 'error_usage_once':
        print(json.dumps({'type': 'error', 'sessionID': session,
                          'error': {'type': 'provider.rate-limit', 'message': 'usage limit reached'}}), flush=True)
    else:
        print(json.dumps({'type': 'error', 'sessionID': session,
                          'error': {'type': 'provider.internal', 'message': 'upstream 500'}}), flush=True)
    sys.exit(1)
if mode == 'noresult':
    print(json.dumps({'type': 'step_start', 'part': {'type': 'step-start'}}), flush=True)
    sys.exit(0)
if mode == 'nonzero':
    print('boom', file=sys.stderr)
    sys.exit(3)
if mode == 'timeout':
    child = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(30)'])
    with open(os.environ['FAKE_CHILD_PID_FILE'], 'w') as handle:
        handle.write(str(child.pid))
    time.sleep(30)
    sys.exit(0)
if mode == 'hang_after_stop':
    print(json.dumps({'type': 'text', 'part': {'type': 'text', 'messageID': 'm1', 'text': 'OK'}}), flush=True)
    step_finish('stop')
    with open(os.environ['FAKE_CHILD_PID_FILE'], 'w') as handle:
        handle.write(str(os.getpid()))
    time.sleep(60)
    sys.exit(0)
if mode == 'hang_on_tool':
    step_finish('tool-calls', 10, 2)
    with open(os.environ['FAKE_CHILD_PID_FILE'], 'w') as handle:
        handle.write(str(os.getpid()))
    time.sleep(60)
    sys.exit(0)
if mode == 'recorded':
    with open(os.environ['FAKE_EVENTS_FILE']) as handle:
        for line in handle:
            sys.stdout.write(line)
    sys.stdout.flush()
    with open(os.environ['FAKE_CHILD_PID_FILE'], 'w') as handle:
        handle.write(str(os.getpid()))
    time.sleep(60)
    sys.exit(0)
sys.exit(9)
'''

RECORDED_EVENTS = [
    {'type': 'step_start', 'part': {'type': 'step-start', 'messageID': 'm1'}},
    {'type': 'text', 'part': {'type': 'text', 'messageID': 'm1', 'text': 'thinking'}},
    {'type': 'tool_use', 'part': {'type': 'tool', 'messageID': 'm1', 'tool': 'read'}},
    {'type': 'step_finish', 'part': {'type': 'step-finish', 'messageID': 'm1', 'reason': 'tool-calls',
                                     'cost': 0.001, 'tokens': {'input': 100, 'output': 10, 'reasoning': 5,
                                                               'cache': {'read': 50, 'write': 2}}}},
    {'type': 'text', 'part': {'type': 'text', 'messageID': 'm2', 'text': 'final answer'}},
    {'type': 'step_finish', 'part': {'type': 'step-finish', 'messageID': 'm2', 'reason': 'stop',
                                     'cost': 0.002, 'tokens': {'input': 200, 'output': 20, 'reasoning': 7,
                                                               'cache': {'read': 300, 'write': 3}}}},
]


class OpenCodeDispatchTests(unittest.TestCase):
    def setUp(self):
        SCRATCH.mkdir(parents=True, exist_ok=True)
        self.root = Path(tempfile.mkdtemp(prefix='oc-dispatch-', dir=SCRATCH))
        self.addCleanup(shutil.rmtree, self.root, ignore_errors=True)
        self.prompt = self.root / '01-smoke.prompt'
        self.prompt.write_text('Reply with the word OK and nothing else.\n')
        self.fake = self.root / 'fake-opencode'
        self.fake.write_text(f'#!{sys.executable}\n' + FAKE_BODY)
        self.fake.chmod(0o755)
        # A background child is a fresh process: give it a fresh catalogue so it never fetches over the network.
        real_models = json.loads((OPS / 'opencode_models.json').read_text())
        real_models['catalogue']['generated'] = opencode_dispatch.utc_now().isoformat(timespec='seconds')
        self.models_file = self.root / 'opencode_models.json'
        self.models_file.write_text(json.dumps(real_models))
        self.marker = self.root / 'called.txt'
        self.out = self.root / 'out'
        self.child_pid_file = self.root / 'child.pid'
        self.args_file = self.root / 'argv.json'
        self.events_file = self.root / 'fixture.events.jsonl'
        self.usage_log = self.root / 'usage.jsonl'
        self.compact_marker = self.root / 'compactions.txt'
        usage_patch = mock.patch.object(opencode_dispatch, 'USAGE_LOG', self.usage_log)
        usage_patch.start()
        self.addCleanup(usage_patch.stop)
        index_patch = mock.patch.object(opencode_dispatch.contract_index, 'write')
        self.index_write = index_patch.start()
        self.addCleanup(index_patch.stop)
        self.real_ensure_catalogue_fresh = opencode_dispatch.ensure_catalogue_fresh
        refresh_patch = mock.patch.object(
            opencode_dispatch, 'ensure_catalogue_fresh',
            side_effect=lambda document=None, **kwargs: document if document is not None
            else opencode_dispatch.load_model_profiles())
        refresh_patch.start()
        self.addCleanup(refresh_patch.stop)
        free_state_patch = mock.patch.object(opencode_dispatch, 'FREE_POOL_STATE', self.root / 'free_pool.json')
        free_state_patch.start()
        self.addCleanup(free_state_patch.stop)
        # The real fleet locks are shared with dispatch processes outside the test; do not wait on them.
        slot_patch = mock.patch.object(opencode_dispatch.fleet_queue, 'acquire_worker_slot',
                                       return_value=contextlib.nullcontext())
        slot_patch.start()
        self.addCleanup(slot_patch.stop)

    def fake_environment(self, mode, context_tokens=None, once_file=None):
        environment = {
            'OPENCODE_BIN': str(self.fake),
            'FAKE_OPENCODE_MODE': mode,
            'FAKE_OPENCODE_MARKER': str(self.marker),
            'FAKE_CHILD_PID_FILE': str(self.child_pid_file),
            'FAKE_ARGS_FILE': str(self.args_file),
            'FAKE_EVENTS_FILE': str(self.events_file),
            'FAKE_COMPACT_MARKER': str(self.compact_marker),
            'FAKE_OPERATOR_FILE': str(self.root / 'operator.json'),
            'FAKE_SESSION_ID': 'ses_fake',
            'OPENCODE_MODELS_PATH': str(self.models_file),
            # Keep fake runs away from the real OpenCode session table.
            'OPENCODE_DB_PATH': str(self.root / 'no-such-opencode.db'),
        }
        if context_tokens is not None:
            environment['FAKE_CONTEXT_TOKENS'] = str(context_tokens)
        if once_file is not None:
            environment['FAKE_ONCE_FILE'] = str(once_file)
        return environment

    def run_queue(self, prompts, model='opencode-go/deepseek-v4.1-flash', extra=(), mode='success',
                  context_tokens=None):
        queue_directory = self.root / 'queue'
        if queue_directory.exists():
            shutil.rmtree(queue_directory)
        queue_directory.mkdir()
        for number, body in enumerate(prompts, 1):
            suffix = '.fresh.prompt' if body.startswith('!fresh ') else '.prompt'
            body = body.removeprefix('!fresh ')
            (queue_directory / f'{number:02d}-task{suffix}').write_text(
                'Contract-Systems: none - fake-binary queue test\n' + body + '\n')
        with mock.patch.dict(os.environ, self.fake_environment(mode, context_tokens=context_tokens)), \
                mock.patch.object(opencode_dispatch, 'real_time', return_value=OFF_PEAK_MOMENT), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(queue_directory), '--slots', '1', '--model', model,
                                           '--cwd', str(self.root), '--timeout', '10', *extra])
        return code, queue_directory

    def chain_document(self):
        document = opencode_dispatch.load_model_profiles()
        document['handset']['aliases']['probe'] = {
            'models': ['opencode-go/deepseek-v4.1-flash', 'opencode/deepseek-v4.1-flash-free'], 'effort': 'high'}
        return document

    def run_dispatch(self, mode='success', model='opencode-go/deepseek-v4.1-flash', extra=(), out_dir=None,
                     cwd=None, timeout=10, now=OFF_PEAK_MOMENT):
        arguments = ['--model', model, '--cwd', str(cwd or self.root), '--timeout', str(timeout), '--label', 'test']
        if out_dir is not None:
            arguments += ['--out', str(out_dir)]
        arguments += list(extra)
        arguments.append(str(self.prompt))
        stderr = io.StringIO()
        clock = mock.patch.object(opencode_dispatch, 'real_time', return_value=now) if now is not None \
            else contextlib.nullcontext()
        with mock.patch.dict(os.environ, self.fake_environment(mode)), clock, \
                contextlib.redirect_stderr(stderr), contextlib.redirect_stdout(io.StringIO()):
            code = opencode_dispatch.main(arguments)
        return code, stderr.getvalue()

    def write_events(self, events):
        self.events_file.write_text(''.join(json.dumps(event) + '\n' for event in events))

    def error_code(self, out=None):
        payload = json.loads(((out or self.out) / '01-smoke.error.json').read_text())
        return payload['error_code']

    def usage(self, out=None):
        return json.loads(((out or self.out) / '01-smoke.usage.json').read_text())

    def dead(self, pid, seconds=3.0):
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            if not opencode_dispatch.process_alive(pid):
                return True
            time.sleep(0.05)
        return False

    def test_success_writes_result_events_and_usage(self):
        code, _ = self.run_dispatch('success', out_dir=self.out)
        self.assertEqual(code, 0)
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'OK')
        self.assertTrue((self.out / '01-smoke.events.jsonl').read_text().strip())
        self.assertFalse((self.out / '01-smoke.error.json').exists())
        self.assertTrue(self.marker.exists())
        usage = self.usage()
        self.assertEqual(usage['steps'], 0)
        self.assertEqual(usage['exit'], 0)

    def test_default_output_beside_the_prompt(self):
        code, _ = self.run_dispatch('success')
        self.assertEqual(code, 0)
        self.assertEqual((self.root / '01-smoke.result.md').read_text().strip(), 'OK')

    def test_timeout_kills_the_process_group(self):
        started = time.monotonic()
        code, _ = self.run_dispatch('timeout', out_dir=self.out, timeout=1)
        self.assertLess(time.monotonic() - started, 15)
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'TIMEOUT')
        child_pid = int(self.child_pid_file.read_text())
        self.assertTrue(self.dead(child_pid), f'grandchild {child_pid} survived the timeout kill')
        self.assertEqual(self.usage()['exit'], 1)

    def test_final_stop_finishes_and_kills_the_hung_process(self):
        started = time.monotonic()
        code, _ = self.run_dispatch('hang_after_stop', out_dir=self.out, timeout=30)
        elapsed = time.monotonic() - started
        self.assertEqual(code, 0)
        self.assertLess(elapsed, 15)
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'OK')
        self.assertEqual(self.usage()['steps'], 1)
        pid = int(self.child_pid_file.read_text())
        self.assertTrue(self.dead(pid), f'process {pid} survived the final-step termination')

    def test_tool_step_is_not_terminal(self):
        started = time.monotonic()
        code, _ = self.run_dispatch('hang_on_tool', out_dir=self.out, timeout=1)
        elapsed = time.monotonic() - started
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'TIMEOUT')
        self.assertGreaterEqual(elapsed, 0.9)
        self.assertFalse((self.out / '01-smoke.result.md').exists())

    def test_usage_sums_every_step_finish(self):
        self.write_events(RECORDED_EVENTS)
        code, _ = self.run_dispatch('recorded', out_dir=self.out, timeout=30)
        self.assertEqual(code, 0)
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'final answer')
        usage = self.usage()
        self.assertEqual(usage['model'], 'opencode-go/deepseek-v4.1-flash')
        self.assertEqual(usage['effort'], 'high')
        self.assertEqual(usage['steps'], 2)
        self.assertEqual(usage['tool_calls'], 1)
        self.assertEqual(usage['input'], 300)
        self.assertEqual(usage['output'], 30)
        self.assertEqual(usage['reasoning'], 12)
        self.assertEqual(usage['cache_read'], 350)
        self.assertEqual(usage['cache_write'], 5)
        self.assertEqual(usage['cache_hit_ratio'], 0.5385)
        self.assertEqual(usage['cost'], 0.003)
        self.assertEqual(usage['exit'], 0)
        self.assertGreater(usage['seconds'], 0)

        row = json.loads(self.usage_log.read_text().splitlines()[0])
        self.assertEqual(row['prompt'], str(self.prompt))
        self.assertEqual(row['label'], 'test')
        self.assertIn('utc', row)
        self.assertEqual(row['input'], 300)

    def test_usage_log_appends_one_line_per_run(self):
        self.run_dispatch('success', out_dir=self.out)
        self.run_dispatch('success', out_dir=self.root / 'second')
        self.assertEqual(len(self.usage_log.read_text().splitlines()), 2)

    def test_usage_report_totals_per_model_and_since(self):
        rows = [
            {'utc': '2026-11-27T10:00:00+00:00', 'model': 'm1', 'steps': 2, 'tool_calls': 1, 'input': 100,
             'output': 10, 'reasoning': 5, 'cache_read': 50, 'cache_write': 2, 'cost': 0.5},
            {'utc': '2026-11-28T10:00:00+00:00', 'model': 'm1', 'steps': 1, 'tool_calls': 0, 'input': 50,
             'output': 5, 'reasoning': 1, 'cache_read': 25, 'cache_write': 1, 'cost': 0.25},
            {'utc': '2026-11-28T11:00:00+00:00', 'model': 'm2', 'steps': 1, 'tool_calls': 0, 'input': 10,
             'output': 1, 'reasoning': 0, 'cache_read': 0, 'cache_write': 0, 'cost': 0.1},
        ]
        self.usage_log.write_text(''.join(json.dumps(row) + '\n' for row in rows))
        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            code = opencode_dispatch.main(['--usage'])
        self.assertEqual(code, 0)
        self.assertIn('m1 2 3 1 150 15 6 75 3 0.75', printed.getvalue())
        self.assertIn('m2 1 1 0 10 1 0 0 0 0.1', printed.getvalue())

        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            code = opencode_dispatch.main(['--usage', '--since', '2026-11-28'])
        self.assertEqual(code, 0)
        self.assertIn('m1 1 1 0 50 5 1 25 1 0.25', printed.getvalue())
        self.assertNotIn('150', printed.getvalue())

    def test_status_shows_the_usage_summary(self):
        self.run_dispatch('success', out_dir=self.out)
        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            code = opencode_dispatch.main(['--status', '01-smoke', '--out', str(self.out)])
        self.assertEqual(code, 0)
        self.assertIn('done', printed.getvalue())
        self.assertIn('usage: steps=0', printed.getvalue())

    def test_unknown_alias_is_a_usage_error(self):
        code, stderr = self.run_dispatch('success', model='no-such-alias', out_dir=self.out)
        self.assertEqual(code, 2)
        self.assertIn('unknown model alias', stderr)
        self.assertFalse(self.marker.exists())

    def test_alias_resolution_and_policy_fields(self):
        profiles = opencode_dispatch.load_model_profiles()
        resolved, problem = opencode_dispatch.resolve_model('flash-max', profiles, moment=OFF_PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual(resolved['model'], 'opencode-go/deepseek-v4.1-flash')
        self.assertEqual(resolved['variant'], 'max')
        self.assertTrue(resolved['peak'])
        self.assertEqual(resolved['pool'], 'go')
        self.assertFalse(resolved['free'])

        raw, problem = opencode_dispatch.resolve_model('opencode-go/glm-5.3#high', profiles)
        self.assertIsNone(problem)
        self.assertEqual(raw['model'], 'opencode-go/glm-5.3')
        self.assertEqual(raw['variant'], 'high')
        self.assertFalse(raw['free'])

        free, problem = opencode_dispatch.resolve_model('opencode-go/beam-free', profiles)
        self.assertIsNone(problem)
        self.assertTrue(free['free'])

        unknown, problem = opencode_dispatch.resolve_model('no-such-alias', profiles)
        self.assertIsNotNone(problem)
        self.assertIsNone(unknown)

    def test_auto_picks_go_off_peak_and_free_at_peak(self):
        profiles = opencode_dispatch.load_model_profiles()
        off_peak, problem = opencode_dispatch.resolve_chain('auto', profiles, moment=OFF_PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual(off_peak[0]['pool'], 'go')
        self.assertEqual(off_peak[0]['pool_reason'], 'off-peak')
        self.assertEqual(off_peak[0]['effort'], 'high')
        peak, problem = opencode_dispatch.resolve_chain('auto', profiles, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual(peak[0]['pool'], 'free')
        self.assertEqual(peak[0]['pool_reason'], 'peak')
        self.assertFalse(peak[0]['peak'])
        self.assertTrue(all(not choice['peak'] for choice in peak))

    def test_free_deepseek_runs_at_peak(self):
        profiles = opencode_dispatch.load_model_profiles()
        chain, problem = opencode_dispatch.resolve_chain('opencode/deepseek-v4.1-flash-free', profiles,
                                                         moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertFalse(chain[0]['peak'])
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='opencode/deepseek-v4.1-flash-free', out_dir=self.out,
                                        now=None)
        self.assertEqual(code, 0)

    def test_legacy_aliases_route_to_pools(self):
        profiles = opencode_dispatch.load_model_profiles()
        flash, problem = opencode_dispatch.resolve_chain('flash', profiles, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual(flash[0]['pool'], 'free')
        maximum, problem = opencode_dispatch.resolve_chain('flash-max', profiles, moment=OFF_PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual((maximum[0]['pool'], maximum[0]['effort']), ('go', 'max'))
        for alias in ('flash-free', 'beam-free'):
            chain, problem = opencode_dispatch.resolve_chain(alias, profiles, moment=OFF_PEAK_MOMENT)
            self.assertIsNone(problem)
            self.assertEqual(chain[0]['pool'], 'free')

    def test_forced_go_waits_at_peak(self):
        queue_directory = self.root / 'forced-go'
        queue_directory.mkdir()
        (queue_directory / '01-task.prompt').write_text('Contract-Systems: none - forced go test\nreply OK\n')
        waits = []
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'real_time', return_value=PEAK_MOMENT), \
                mock.patch.object(opencode_dispatch, 'wait_for_peak',
                                  side_effect=lambda wanted, windows=None: waits.append((wanted, windows))
                                  or OFF_PEAK_MOMENT), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(queue_directory), '--slots', '1', '--model', 'go',
                                           '--cwd', str(self.root), '--timeout', '10'])
        self.assertEqual(code, 0)
        self.assertEqual(waits[0][0], False)
        usage = json.loads((queue_directory / '01-task.usage.json').read_text())
        self.assertEqual(usage['pool'], 'go')

    def test_alias_passes_resolved_model_with_variant(self):
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=OFF_PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='flash-max', out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertEqual(argv[argv.index('--model') + 1], 'opencode-go/deepseek-v4.1-flash#max')
        usage = self.usage()
        self.assertEqual(usage['model'], 'opencode-go/deepseek-v4.1-flash')
        self.assertEqual(usage['variant'], 'max')

    def test_free_alias_runs_without_a_flag(self):
        code, stderr = self.run_dispatch('success', model='beam-free', out_dir=self.out)
        self.assertEqual(code, 0)
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'OK')
        self.assertNotIn('free tiers may log prompts', stderr)

    def test_is_terminal_event_rules(self):
        tool = json.dumps({'type': 'step_finish', 'part': {'reason': 'tool-calls'}})
        stop = json.dumps({'type': 'step_finish', 'part': {'reason': 'stop'}})
        text = json.dumps({'type': 'text', 'part': {'type': 'text', 'text': 'hi'}})
        self.assertFalse(opencode_dispatch.is_terminal_event(tool))
        self.assertTrue(opencode_dispatch.is_terminal_event(stop))
        self.assertFalse(opencode_dispatch.is_terminal_event(text))
        self.assertFalse(opencode_dispatch.is_terminal_event('not json'))

    def test_queue_with_one_slot_skips_done_prompts(self):
        queue_directory = self.root / 'queue'
        queue_directory.mkdir()
        header = 'Contract-Systems: none - fake-binary queue test\n'
        (queue_directory / '01-first.prompt').write_text(header + 'one\n')
        (queue_directory / '02-second.prompt').write_text(header + 'two\n')
        (queue_directory / '03-done.prompt').write_text(header + 'three\n')
        (queue_directory / '03-done.result.md').write_text('kept\n')
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(queue_directory), '--slots', '1',
                                           '--model', 'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--timeout', '10'])
        self.assertEqual(code, 0)
        self.assertEqual((queue_directory / '01-first.result.md').read_text().strip(), 'OK')
        self.assertEqual((queue_directory / '02-second.result.md').read_text().strip(), 'OK')
        self.assertEqual((queue_directory / '03-done.result.md').read_text(), 'kept\n')
        log_lines = (queue_directory / 'queue.log').read_text().splitlines()
        self.assertEqual(len(log_lines), 2)
        self.assertIn('01-first.prompt: exit=0', log_lines[0] + log_lines[1])
        self.assertEqual(len(self.usage_log.read_text().splitlines()), 2)

    def test_nonzero_exit(self):
        code, _ = self.run_dispatch('nonzero', out_dir=self.out)
        self.assertEqual(code, 1)
        payload = json.loads((self.out / '01-smoke.error.json').read_text())
        self.assertEqual(payload['error_code'], 'EXIT_NONZERO')
        self.assertEqual(payload['returncode'], 3)
        self.assertIn('boom', payload['stderr'])

    def test_no_result(self):
        code, _ = self.run_dispatch('noresult', out_dir=self.out)
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'NO_RESULT')

    def test_contributor_refused_before_running(self):
        code, _ = self.run_dispatch('success', model='opencode-go/muse-spark-1.3-contributor', out_dir=self.out)
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'MODEL_REFUSED')
        self.assertFalse(self.marker.exists())
        self.assertFalse((self.out / '01-smoke.events.jsonl').exists())

    def test_free_model_runs_without_a_flag(self):
        code, _ = self.run_dispatch('success', model='opencode/deepseek-v4.1-flash-free', out_dir=self.out)
        self.assertEqual(code, 0)
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'OK')
        self.assertEqual(self.usage()['free'], True)

    def test_unapproved_go_model_is_refused(self):
        code, _ = self.run_dispatch('success', model='opencode-go/glm-5.3', out_dir=self.out)
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'MODEL_REFUSED')
        self.assertIn('not owner-approved', (self.out / '01-smoke.error.json').read_text())
        self.assertFalse(self.marker.exists())

    def test_peak_refusal_and_ignore_peak(self):
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='opencode-go/deepseek-v4.1-flash', out_dir=self.out,
                                        now=None)
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'MODEL_REFUSED')
        self.assertFalse(self.marker.exists())

        allowed_out = self.root / 'allowed'
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='opencode-go/deepseek-v4.1-flash',
                                        extra=['--ignore-peak'], out_dir=allowed_out, now=None)
        self.assertEqual(code, 0)
        self.assertEqual((allowed_out / '01-smoke.result.md').read_text().strip(), 'OK')

        off_peak_out = self.root / 'off-peak'
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=OFF_PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='opencode-go/deepseek-v4.1-flash',
                                        out_dir=off_peak_out, now=None)
        self.assertEqual(code, 0)

    def test_is_peak_boundaries(self):
        def moment(hour, day=27):
            return datetime(2026, 11, day, hour, 0, tzinfo=timezone.utc)
        self.assertTrue(opencode_dispatch.is_peak(moment(1)))
        self.assertFalse(opencode_dispatch.is_peak(moment(4)))
        self.assertTrue(opencode_dispatch.is_peak(moment(6)))
        self.assertFalse(opencode_dispatch.is_peak(moment(10)))
        self.assertFalse(opencode_dispatch.is_peak(moment(2, day=28)))
        self.assertFalse(opencode_dispatch.is_peak(None))

    def test_real_time_reads_date_from_an_error_response(self):
        headers = email.message.Message()
        headers['Date'] = 'Fri, 27 Nov 2026 19:37:07 GMT'
        error = urllib.error.HTTPError('https://api.deepseek.com', 401, 'Unauthorized', headers, None)
        with mock.patch.object(opencode_dispatch.urllib.request, 'urlopen', side_effect=error):
            moment = opencode_dispatch.real_time()
        self.assertEqual(moment, datetime(2026, 11, 27, 19, 37, 7, tzinfo=timezone.utc))

    def test_real_time_falls_back_to_the_system_clock_with_a_warning(self):
        stderr = io.StringIO()
        with mock.patch.object(opencode_dispatch.urllib.request, 'urlopen',
                               side_effect=urllib.error.URLError('offline')), \
                contextlib.redirect_stderr(stderr):
            moment = opencode_dispatch.real_time()
        self.assertIsNotNone(moment.tzinfo)
        self.assertIn('WARNING', stderr.getvalue())

    def test_cwd_outside_workspace_refused(self):
        code, stderr = self.run_dispatch('success', cwd=Path('/home/akm/Chatgpt'), out_dir=self.out)
        self.assertEqual(code, 2)
        self.assertIn('must be inside', stderr)
        self.assertFalse(self.marker.exists())

    def test_status_reports_done_and_failed(self):
        self.run_dispatch('success', out_dir=self.out)
        stdout = io.StringIO()
        with contextlib.redirect_stdout(stdout):
            code = opencode_dispatch.main(['--status', '01-smoke', '--out', str(self.out)])
        self.assertEqual(code, 0)
        self.assertIn('done', stdout.getvalue())

        failed_out = self.root / 'failed'
        self.run_dispatch('nonzero', out_dir=failed_out)
        stdout = io.StringIO()
        with contextlib.redirect_stdout(stdout):
            code = opencode_dispatch.main(['--status', '01-smoke', '--out', str(failed_out)])
        self.assertEqual(code, 0)
        self.assertIn('failed', stdout.getvalue())
        self.assertIn('EXIT_NONZERO', stdout.getvalue())

        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(opencode_dispatch.main(['--status', 'missing', '--out', str(self.out)]), 1)

    def test_background_returns_and_writes_pid(self):
        code, _ = self.run_dispatch('success', extra=['--background', '--slots', '10'], out_dir=self.out)
        self.assertEqual(code, 0)
        self.assertTrue((self.out / '01-smoke.pid').is_file())
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if (self.out / '01-smoke.result.md').is_file():
                break
            time.sleep(0.05)
        self.assertTrue((self.out / '01-smoke.result.md').is_file(),
                        (self.out / '01-smoke.error.json').read_text()
                        if (self.out / '01-smoke.error.json').is_file() else 'background run produced nothing')
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'OK')

    def test_final_text_uses_the_last_message(self):
        events = '\n'.join([
            json.dumps({'part': {'type': 'text', 'messageID': 'm1', 'text': 'thinking out loud'}}),
            json.dumps({'part': {'type': 'step_finish', 'messageID': 'm1'}}),
            json.dumps({'part': {'type': 'text', 'messageID': 'm2', 'text': 'OK'}}),
            'not json',
        ])
        self.assertEqual(opencode_dispatch.final_text(events), 'OK')
        self.assertEqual(opencode_dispatch.final_text(''), '')


    def test_refresh_models_keeps_the_handset_and_prints_the_diff(self):
        target = self.root / 'models.json'
        old_entry = {'provider': 'opencode-go', 'id': 'old-model', 'effort': ['high'], 'context': 1000,
                     'input': None, 'output': 100,
                     'price': {'input': 1, 'cache_read': 0, 'cache_write': None, 'output': 2},
                     'multipliers': [], 'training': False, 'zdr': True, 'recommended_api': 'chat-completions',
                     'free': False}
        flash_entry = {'provider': 'opencode-go', 'id': 'deepseek-v4.1-flash', 'effort': ['low', 'high', 'max'],
                       'context': 1000000, 'input': None, 'output': 384000,
                       'price': {'input': 0.15, 'cache_read': 0.003, 'cache_write': None, 'output': 0.6},
                       'multipliers': [], 'training': False, 'zdr': True,
                       'recommended_api': 'chat-completions', 'free': False}
        target.write_text(json.dumps({
            'catalogue': {'generated': None, 'models': {'opencode-go/old-model': old_entry,
                                                        'opencode-go/deepseek-v4.1-flash': flash_entry}},
            'handset': {'approved_go': ['deepseek-v4.1-flash'],
                        'aliases': {'keep': {'models': ['opencode-go/deepseek-v4.1-flash'], 'effort': 'high'}},
                        'models': {}}}))

        def fetch(url):
            if 'go' in url:
                return [{'id': 'deepseek-v4.1-flash', 'limit': {'context': 1000000, 'output': 384000},
                         'cost': {'text': {'input': {'price': 0.15, 'cache': {'read': 0.003}},
                                           'output': {'price': 0.6}}},
                         'capabilities': {'reasoning': {'effort': ['low', 'high', 'max']}},
                         'go': {'training': False, 'zdr': True}, 'recommended_api': 'chat-completions'}]
            return [{'id': 'new-free', 'limit': {'context': 200000, 'output': 32000},
                     'cost': {'text': {'input': {'price': 0}, 'output': {'price': 0}}}}]

        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            code = opencode_dispatch.refresh_models(target, fetch=fetch)
        self.assertEqual(code, 0)
        document = json.loads(target.read_text())
        self.assertIn('opencode/new-free', document['catalogue']['models'])
        self.assertNotIn('opencode-go/old-model', document['catalogue']['models'])
        self.assertEqual(document['handset']['approved_go'], ['deepseek-v4.1-flash'])
        self.assertIn('keep', document['handset']['aliases'])
        self.assertIn('added', printed.getvalue())
        self.assertIn('removed', printed.getvalue())

    def test_stale_catalogue_warns(self):
        path = self.root / 'stale.json'
        path.write_text('{}')
        old = time.time() - 8 * 86400
        os.utime(path, (old, old))
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            opencode_dispatch.warn_if_stale(path)
        self.assertIn('days old; --refresh-models runs automatically', stderr.getvalue())

    def test_alias_chain_skips_an_unapproved_go_model(self):
        document = self.chain_document()
        document['handset']['aliases']['probe']['models'] = ['opencode-go/glm-5.3',
                                                             'opencode/deepseek-v4.1-flash-free']
        with mock.patch.object(opencode_dispatch, 'load_model_profiles', return_value=document):
            code, stderr = self.run_dispatch('success', model='probe', out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertEqual(argv[argv.index('--model') + 1], 'opencode/deepseek-v4.1-flash-free#high')
        self.assertIn('not owner-approved', stderr)
        usage = self.usage()
        self.assertEqual(usage['model_used'], 'opencode/deepseek-v4.1-flash-free')
        self.assertEqual(usage['fallback_position'], 1)

    def test_unknown_effort_is_a_usage_error(self):
        code, stderr = self.run_dispatch('success', extra=['--effort', 'turbo'], out_dir=self.out)
        self.assertEqual(code, 2)
        self.assertIn('unknown effort level: turbo', stderr)
        self.assertIn('high, xhigh, max', stderr)
        self.assertFalse(self.marker.exists())

    def test_effort_maps_to_the_variant(self):
        code, _ = self.run_dispatch('success', extra=['--effort', 'max'], out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertEqual(argv[argv.index('--model') + 1], 'opencode-go/deepseek-v4.1-flash#max')
        self.assertEqual(self.usage()['effort'], 'max')

    def test_context_fit_is_half_the_window(self):
        self.assertTrue(opencode_dispatch.fits_context({'context': 200000}, 100000))
        self.assertFalse(opencode_dispatch.fits_context({'context': 200000}, 400001))
        self.assertTrue(opencode_dispatch.fits_context({'context': None}, 10 ** 9))

    def test_message_prefix_is_rules_then_manifest_then_task(self):
        manifest = {'revision': 7, 'systems': ['otabuild'], 'unresolved': 0, 'contracts': [{
            'id': 'X_CONTRACT', 'status': 'IN_FORCE', 'review': None, 'systems': ['otabuild'],
            'reasons': ['MID 1'], 'document': '/tmp/does-not-exist.md', 'sha256': 'a' * 64,
            'tier': 'binding'}]}
        prompt = self.root / '02-stable.prompt'
        prompt.write_text('Contract-Systems: otabuild\nDo the task.\n')
        body = opencode_dispatch.message_body(prompt, manifest)
        self.assertLess(body.index('## Contract manifest'), body.index('Do the task.'))
        message = opencode_dispatch.fleet_queue.task_message(body, True, 'RULES')
        self.assertTrue(message.startswith('RULES\n\nTask:\n'))
        self.assertEqual(message, opencode_dispatch.fleet_queue.task_message(body, True, 'RULES'))
        resumed = opencode_dispatch.fleet_queue.task_message(body, False, 'RULES')
        self.assertNotIn('RULES', resumed)
        self.assertTrue(resumed.endswith('Do the task.\n'))

    def test_queue_requires_a_contract_header(self):
        queue_directory = self.root / 'headerless'
        queue_directory.mkdir()
        (queue_directory / '01-task.prompt').write_text('no header\n')
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(queue_directory), '--slots', '1', '--model',
                                           'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--timeout', '10'])
        self.assertEqual(code, 1)
        error = json.loads((queue_directory / '01-task.error.json').read_text())
        self.assertEqual(error['error_code'], 'CONTRACT_HEADER_MISSING')
        self.assertFalse(self.marker.exists())

    def test_none_header_builds_an_empty_manifest(self):
        prompt = self.root / 'none.prompt'
        prompt.write_text('Contract-Systems: none - fake test\n')
        manifest, refusal, warning = opencode_dispatch.prepare_manifest(prompt, strict=True)
        self.assertIsNone(refusal)
        self.assertIsNone(warning)
        self.assertEqual(manifest['systems'], [])

    def test_run_config_sets_the_overrides(self):
        self.out.mkdir(exist_ok=True)
        document = opencode_dispatch.load_model_profiles()
        choice = opencode_dispatch.resolve_chain('flash', document)[0][0]
        private = opencode_dispatch.run_config(self.root, self.out, choice, 42)
        project = json.loads((self.root / '.opencode' / 'opencode.json').read_text())
        self.assertTrue(project['compaction']['auto'])
        self.assertTrue(project['experimental']['full_codemode'])
        self.assertEqual(project['agents']['build']['steps'], 42)
        self.assertEqual(project['providers']['opencode-go']['models']['deepseek-v4.1-flash']['limit']['input'],
                         350000)
        private_settings = json.loads((private / 'opencode.json').read_text())
        self.assertEqual(private_settings['plugins'],
                         ['@upstash/context7-opencode', '@dietrichgebert/ponytail'])
        self.assertEqual(private_settings['websearch'], {'provider': 'random'})
        self.assertEqual(private_settings['mcp']['servers']['playwright']['command'][0], 'npx')
        self.assertIn('gopls', private_settings['mcp']['servers'])
        self.assertEqual(private_settings['permission']['read']['**/test_harness/**'], 'deny')
        self.assertEqual(private_settings['permission']['bash']['*player.json*'], 'deny')
        self.assertEqual(private_settings['permission']['read']['*'], 'allow')

    def test_git_exclude_receives_the_project_config(self):
        subprocess.run(['git', 'init', '-q', str(self.root)], check=True)
        document = opencode_dispatch.load_model_profiles()
        choice = opencode_dispatch.resolve_chain('flash', document)[0][0]
        opencode_dispatch.run_config(self.root, self.out, choice, 1)
        exclude = (self.root / '.git' / 'info' / 'exclude').read_text()
        self.assertIn('.opencode/', exclude)

    def test_read_only_runs_the_plan_agent(self):
        code, _ = self.run_dispatch('success', extra=['--read-only'], out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertEqual(argv[argv.index('--agent') + 1], 'plan')

    def test_run_flags_are_archived_json_auto_standalone(self):
        code, _ = self.run_dispatch('success', out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        for flag in ('--archived', '--auto', '--standalone'):
            self.assertIn(flag, argv)
        self.assertEqual(argv[argv.index('--format') + 1], 'json')

    def test_codemode_and_invalid_tool_calls_are_recorded(self):
        code, _ = self.run_dispatch('tool_execute', out_dir=self.out)
        self.assertEqual(code, 0)
        usage = self.usage()
        self.assertTrue(usage['codemode'])
        self.assertEqual(usage['codemode_calls'], 1)
        self.assertEqual(usage['tool_calls'], 1)
        self.assertEqual(usage['invalid_tool_calls'], 0)
        invalid_out = self.root / 'invalid'
        code, _ = self.run_dispatch('invalid_tool', out_dir=invalid_out)
        self.assertEqual(code, 0)
        usage = self.usage(invalid_out)
        self.assertFalse(usage['codemode'])
        self.assertEqual(usage['invalid_tool_calls'], 1)

    def test_output_rate_and_time_to_first_token(self):
        code, _ = self.run_dispatch('timed', out_dir=self.out)
        self.assertEqual(code, 0)
        usage = self.usage()
        self.assertEqual(usage['output_tokens_per_second'], 25.0)
        self.assertEqual(usage['time_to_first_token_ms'], 600)

    def test_usage_report_groups_effort_and_the_go_pool(self):
        now = opencode_dispatch.utc_now().isoformat(timespec='seconds')
        rows = [{'utc': now, 'model': 'm1', 'effort': 'max', 'provider': 'opencode-go', 'steps': 1,
                 'tool_calls': 0, 'input': 100, 'output': 10, 'reasoning': 0, 'cache_read': 50,
                 'cache_write': 0, 'cost': 0, 'list_cost': 0.25}]
        self.usage_log.write_text(''.join(json.dumps(row) + '\n' for row in rows))
        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            code = opencode_dispatch.main(['--usage'])
        self.assertEqual(code, 0)
        self.assertIn('m1#max 1 1 0 100 10 0 50 0 0.0 0.25', printed.getvalue())
        self.assertIn('go-pool ' + opencode_dispatch.utc_now().strftime('%Y-%m'), printed.getvalue())

    def test_provider_error_retries_once_then_falls_back(self):
        document = self.chain_document()
        with mock.patch.object(opencode_dispatch, 'load_model_profiles', return_value=document):
            code, stderr = self.run_dispatch('error_go', model='probe', out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertEqual(argv[argv.index('--model') + 1], 'opencode/deepseek-v4.1-flash-free#high')
        self.assertIn('retrying', stderr)
        usage = self.usage()
        self.assertEqual(usage['fallback_position'], 1)
        self.assertEqual(len(self.marker.read_text().splitlines()), 3)

    def test_unavailable_model_falls_back_without_a_retry(self):
        document = self.chain_document()
        with mock.patch.object(opencode_dispatch, 'load_model_profiles', return_value=document):
            code, _ = self.run_dispatch('unavailable_go', model='probe', out_dir=self.out)
        self.assertEqual(code, 0)
        self.assertEqual(len(self.marker.read_text().splitlines()), 2)
        self.assertEqual(self.usage()['fallback_position'], 1)

    def test_usage_window_waits_then_retries(self):
        once = self.root / 'once'
        delays = []
        with mock.patch.dict(os.environ, self.fake_environment('error_usage_once', once_file=once)), \
                mock.patch.object(opencode_dispatch, 'real_time', return_value=OFF_PEAK_MOMENT), \
                mock.patch.object(opencode_dispatch.time, 'sleep', side_effect=delays.append), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--model', 'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--timeout', '10', '--out', str(self.out), str(self.prompt)])
        self.assertEqual(code, 0)
        self.assertIn(opencode_dispatch.LIMIT_POLL_SECONDS, delays)
        self.assertEqual((self.out / '01-smoke.result.md').read_text().strip(), 'OK')

    def test_never_compact_model_reuses_the_session_below_the_cap(self):
        chain = [{'model': 'openai/gpt-6.1-sol', 'compaction': 'never-compact', 'context_cap': 140000}]
        arguments = argparse.Namespace(context_cap=None, session=None)
        state = {'session_id': 'ses_1', 'tree': str(self.root), 'model': 'openai/gpt-6.1-sol', 'context': 130000}
        prompt = self.root / '02-next.prompt'
        self.assertFalse(opencode_dispatch.fresh_task(prompt, state, self.root, arguments, chain))
        self.assertTrue(opencode_dispatch.fresh_task(prompt, {**state, 'context': 150000}, self.root, arguments, chain))
        self.assertFalse(opencode_dispatch.should_compact({**state, 'context': 150000}, arguments, chain))

    def test_between_task_compaction_is_counted(self):
        code, queue_directory = self.run_queue(['one', 'two'], extra=['--context-cap', '1'], context_tokens=5000)
        self.assertEqual(code, 0)
        self.assertEqual(self.compact_marker.read_text().count('compact'), 1)
        usage = json.loads((queue_directory / '02-task.usage.json').read_text())
        self.assertEqual(usage['compactions'], 1)
        self.assertTrue(usage['compacted_between_tasks'])
        first = json.loads((queue_directory / '01-task.usage.json').read_text())
        self.assertFalse(first['compacted_between_tasks'])

    def test_fresh_session_model_never_compacts_between_tasks(self):
        code, queue_directory = self.run_queue(['one', 'two'], model='opencode/deepseek-v4.1-flash-free',
                                               extra=['--context-cap', '1'], context_tokens=5000)
        self.assertEqual(code, 0)
        self.assertFalse(self.compact_marker.exists())
        second = json.loads((queue_directory / '02-task.usage.json').read_text())
        self.assertEqual(second['compactions'], 0)
        self.assertTrue(second['fresh'])

    def test_queue_reuses_one_session_until_a_fresh_marker(self):
        code, queue_directory = self.run_queue(['one', 'two', '!fresh three'])
        self.assertEqual(code, 0)
        first = json.loads((queue_directory / '01-task.usage.json').read_text())
        second = json.loads((queue_directory / '02-task.usage.json').read_text())
        third = json.loads((queue_directory / '03-task.usage.json').read_text())
        self.assertTrue(first['fresh'])
        self.assertFalse(second['fresh'])
        self.assertTrue(third['fresh'])
        self.assertEqual(second['session_id'], first['session_id'])

    def test_queue_reruns_a_failed_task_without_a_result(self):
        queue_directory = self.root / 'retry-queue'
        queue_directory.mkdir()
        (queue_directory / '01-task.prompt').write_text('Contract-Systems: none - retry test\nretry me\n')
        (queue_directory / '01-task.error.json').write_text(json.dumps({'error_code': 'EXIT_NONZERO'}))
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'real_time', return_value=OFF_PEAK_MOMENT), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(queue_directory), '--slots', '1', '--model',
                                           'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--timeout', '10'])
        self.assertEqual(code, 0)
        self.assertTrue((queue_directory / '01-task.result.md').is_file())

    def test_wait_for_peak_with_a_fake_clock(self):
        moments = iter([PEAK_MOMENT, PEAK_MOMENT, OFF_PEAK_MOMENT])
        waits = []
        opencode_dispatch.wait_for_peak(False, clock=lambda: next(moments), sleep=waits.append)
        self.assertEqual(waits, [opencode_dispatch.PEAK_POLL_SECONDS, opencode_dispatch.PEAK_POLL_SECONDS])

    def test_transcript_maps_code_mode_reads_to_absolute_paths(self):
        events = json.dumps({'type': 'tool_use', 'part': {
            'tool': 'execute', 'state': {
                'status': 'completed',
                'input': {'code': 'return await tools.read({ path: "sample.txt" })'},
                'metadata': {'metadata': {'toolCalls': [
                    {'tool': 'read', 'input': {'path': 'sample.txt'}}]}}}}})
        path = self.root / 'transcript.jsonl'
        opencode_dispatch.write_transcript(path, events, self.root)
        record = json.loads(path.read_text().splitlines()[0])
        tool = record['message']['content'][0]
        self.assertEqual(tool['name'], 'Read')
        self.assertEqual(tool['input']['file_path'], str((self.root / 'sample.txt').resolve()))

    def test_compliance_check_reads_the_transcript_and_the_tree(self):
        subprocess.run(['git', 'init', '-q', str(self.root)], check=True)
        subprocess.run(['git', '-C', str(self.root), 'config', 'user.email', 'test@example.com'], check=True)
        subprocess.run(['git', '-C', str(self.root), 'config', 'user.name', 'test'], check=True)
        document = self.root / 'CONTRACT.md'
        document.write_text('contract text\n')
        implementation = self.root / 'impl.go'
        implementation.write_text('package impl\n')
        test = self.root / 'impl_test.go'
        test.write_text('package impl\n\nfunc TestProof(t *testing.T) {}\n')
        subprocess.run(['git', '-C', str(self.root), 'add', '-A'], check=True)
        subprocess.run(['git', '-C', str(self.root), 'commit', '-q', '-m', 'base'], check=True)
        base = subprocess.run(['git', '-C', str(self.root), 'rev-parse', 'HEAD'], capture_output=True,
                              text=True, check=True).stdout.strip()
        implementation.write_text('package impl\n\n// changed\n')
        subprocess.run(['git', '-C', str(self.root), 'add', '-A'], check=True)
        subprocess.run(['git', '-C', str(self.root), 'commit', '-q', '-m', 'change'], check=True)
        events = json.dumps({'type': 'tool_use', 'part': {
            'tool': 'execute', 'state': {'status': 'completed', 'input': {'code': ''},
                                         'metadata': {'metadata': {'toolCalls': [
                                             {'tool': 'read', 'input': {'path': 'CONTRACT.md'}}]}}}}})
        transcript = self.root / 'check.jsonl'
        opencode_dispatch.write_transcript(transcript, events, self.root)
        manifest = {'systems': ['x'], 'tree': str(self.root), 'base_commit': base,
                    'contracts': [{'id': 'X_1', 'document': str(document), 'tier': 'binding'}]}
        answer = '## Contract compliance\nX_1 | APPLIED | impl.go:1 TestProof\n'
        self.assertEqual(opencode_dispatch.contract_manifest.verify(manifest, answer, transcript), [])
        self.assertTrue(opencode_dispatch.contract_manifest.verify(
            manifest, '## Contract compliance\nX_1 | APPLIED | impl.go:1 TestProof\n', None))

    def test_chain_skips_a_model_that_is_too_small_for_the_prompt(self):
        document = self.chain_document()
        with mock.patch.object(opencode_dispatch, 'load_model_profiles', return_value=document), \
                mock.patch.object(opencode_dispatch, 'fits_context', side_effect=[False, True]):
            code, stderr = self.run_dispatch('success', model='probe', out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertEqual(argv[argv.index('--model') + 1], 'opencode/deepseek-v4.1-flash-free#high')
        self.assertIn('prompt too large', stderr)

    def test_queue_refreshes_the_contract_index_before_each_task(self):
        code, _ = self.run_queue(['one', 'two'])
        self.assertEqual(code, 0)
        self.assertEqual(self.index_write.call_count, 2)

    def document(self):
        return opencode_dispatch.load_model_profiles()

    def roster(self, main_effort='high'):
        return opencode_dispatch.resolve_roster(self.document(), True, main_effort, OFF_PEAK_MOMENT)

    def configured(self, roster=None, keep_tokens=None, out=None):
        document = self.document()
        choice = opencode_dispatch.resolve_chain('flash-free', document, moment=OFF_PEAK_MOMENT)[0][0]
        opencode_dispatch.run_config(self.root, self.out, choice, 7, out=out or self.out / 'run',
                                     roster=self.roster() if roster is None else roster,
                                     keep_tokens=keep_tokens, document=document)
        return json.loads((self.root / '.opencode' / 'opencode.json').read_text())

    def subagent_event(self, agent, session_id, stamp=None):
        event = {'type': 'tool_use', 'sessionID': 'ses_root', 'part': {
            'type': 'tool', 'messageID': 'm1', 'tool': 'subagent',
            'state': {'status': 'completed',
                      'input': {'agent': agent, 'description': 'work', 'prompt': 'do it'},
                      'metadata': {'metadata': {'sessionID': session_id, 'status': 'running'}},
                      'output': f'The subagent is working in the background (sessionID: {session_id}).'}}}
        if stamp is not None:
            event['timestamp'] = stamp
        return event

    def child_row(self, session_id, agent='helper', time_busy=10, time_idle=None, cost=0.0):
        return {'session_id': session_id, 'agent': agent,
                'model': json.dumps({'providerID': 'opencode-go', 'id': 'deepseek-v4.1-flash',
                                     'variant': 'high'}),
                'cost': cost, 'input': 10, 'output': 2, 'reasoning': 1, 'cache_read': 20, 'cache_write': 0,
                'time_busy': time_busy, 'time_idle': time_idle}

    def test_default_handset_has_the_scout_and_helper_roster(self):
        handset = self.document()['handset']
        agents = handset['agents']
        self.assertEqual(agents['scout']['pool'], 'free')
        self.assertNotIn('model', agents['scout'])
        self.assertEqual(agents['scout']['permission'], 'read-only')
        self.assertEqual(agents['scout']['max_parallel'], 0)
        self.assertEqual(agents['helper']['pool'], 'free')
        self.assertNotIn('model', agents['helper'])
        self.assertEqual(agents['helper']['permission'], 'scratch')
        self.assertEqual(agents['helper']['max_parallel'], 1)
        self.assertFalse(handset['subagents_enabled'])
        self.assertNotIn('scout-hy4', agents)
        self.assertNotIn('compaction_agent_model', handset)
        names = [entry['name'] for entry in self.roster()]
        self.assertEqual(names, ['scout', 'helper'])

    def test_run_config_renders_the_roster_and_disables_the_builtins(self):
        project = self.configured(keep_tokens=1234)
        agents = project['agents']
        self.assertTrue(agents['explore']['disabled'])
        self.assertTrue(agents['general']['disabled'])
        self.assertEqual(agents['scout']['mode'], 'subagent')
        # high -> medium mapped to hy4, whose levels are none/high
        self.assertEqual(agents['scout']['model'], 'opencode/hy4-flash-free#none')
        self.assertEqual(agents['helper']['mode'], 'subagent')
        self.assertEqual(agents['helper']['model'], 'opencode/hy4-flash-free#none')
        self.assertEqual(agents['build']['steps'], 7)
        self.assertEqual(project['compaction']['keep']['tokens'], 1234)
        self.assertEqual(agents['compaction']['model'], 'opencode-go/hy4-flash#high')
        self.assertTrue((self.out / 'run' / 'sub' / 'helper-1').is_dir())
        self.assertTrue((self.out / 'run' / 'sub' / 'scout-1').is_dir())

    def test_no_subagents_flag_keeps_the_builtins_disabled(self):
        project = self.configured(roster=[])
        self.assertNotIn('scout', project['agents'])
        self.assertNotIn('helper', project['agents'])
        self.assertTrue(project['agents']['explore']['disabled'])
        self.assertTrue(project['agents']['general']['disabled'])
        self.assertIn('compaction', project['agents'])

    def test_roster_reads_the_handset_agents_and_merges_defaults(self):
        document = self.document()
        document['handset']['agents']['helper']['model'] = 'opencode/deepseek-v4.1-flash-free'
        document['handset']['agents']['scout'].pop('description')
        roster = opencode_dispatch.resolve_roster(document, True, 'high', OFF_PEAK_MOMENT)
        entries = {entry['name']: entry for entry in roster}
        # high -> medium mapped to the free DeepSeek model's low/high/max levels
        self.assertEqual(opencode_dispatch.model_specification(entries['helper']['choice']),
                         'opencode/deepseek-v4.1-flash-free#low')
        self.assertIn('searches and file reading', entries['scout']['description'])

    def test_subagent_effort_is_one_step_below_the_main_agent(self):
        document = self.document()
        low = opencode_dispatch.resolve_roster(document, True, 'low', OFF_PEAK_MOMENT)
        high = opencode_dispatch.resolve_roster(document, True, 'high', OFF_PEAK_MOMENT)
        maximum = opencode_dispatch.resolve_roster(document, True, 'max', OFF_PEAK_MOMENT)
        self.assertEqual(low[0]['choice']['requested_effort'], 'minimal')
        self.assertEqual(high[0]['choice']['requested_effort'], 'medium')
        self.assertEqual(maximum[0]['choice']['requested_effort'], 'xhigh')
        self.assertEqual(maximum[0]['choice']['effort'], 'high')
        deepseek = opencode_dispatch.choice_from(document, 'opencode/deepseek-v4.1-flash-free',
                                                 'medium', pool='free', peak_bound=False)
        self.assertEqual(deepseek['effort'], 'low')
        deepseek = opencode_dispatch.choice_from(document, 'opencode/deepseek-v4.1-flash-free',
                                                 'xhigh', pool='free', peak_bound=False)
        self.assertEqual(deepseek['effort'], 'high')

    def test_roster_refuses_another_go_model_at_config_time(self):
        document = self.document()
        document['handset']['agents']['helper']['model'] = 'opencode-go/kimi-k3'
        with self.assertRaises(opencode_dispatch.RosterRefused):
            opencode_dispatch.resolve_roster(document, True, 'high', OFF_PEAK_MOMENT)
        with mock.patch.object(opencode_dispatch, 'load_model_profiles', return_value=document):
            code, stderr = self.run_dispatch('success', extra=['--subagents'], out_dir=self.out)
        self.assertEqual(code, 2)
        self.assertIn('ROSTER_REFUSED', stderr)
        self.assertIn('not owner-approved', stderr)
        self.assertFalse(self.marker.exists())

    def test_compaction_follows_go_hy4_then_the_free_pool_then_the_run_model(self):
        document = self.document()
        main = opencode_dispatch.resolve_chain('go', document, moment=OFF_PEAK_MOMENT)[0][0]
        free = opencode_dispatch.pool_choice(document, 'free', 'high', OFF_PEAK_MOMENT)
        self.assertEqual(opencode_dispatch.compaction_agent(document, main, free)['model'],
                         'opencode-go/hy4-flash#high')
        document['handset']['approved_go'] = ['deepseek-v4.1-flash']
        self.assertEqual(opencode_dispatch.compaction_agent(document, main, free)['model'],
                         'opencode/hy4-flash-free#high')
        opencode_dispatch.mark_free_pool_exhausted(60000, OFF_PEAK_MOMENT)
        self.assertIsNone(opencode_dispatch.pool_choice(document, 'free', 'high', OFF_PEAK_MOMENT))
        self.assertEqual(opencode_dispatch.compaction_agent(document, main, None, OFF_PEAK_MOMENT)['model'],
                         'opencode-go/deepseek-v4.1-flash#high')

    def test_scout_is_read_only_and_helper_edits_only_its_scratch(self):
        out = self.root / 'dispatch'
        scout = opencode_dispatch.merged_agent_permission(
            opencode_dispatch.agent_permission_rules('scout', {'permission': 'read-only'}, out))
        self.assertEqual(scout['edit']['*'], 'deny')
        self.assertEqual(scout['bash']['*'], 'deny')
        helper_rules = opencode_dispatch.agent_permission_rules('helper', {'permission': 'scratch'}, out)
        helper = opencode_dispatch.merged_agent_permission(helper_rules)
        self.assertEqual(helper['edit']['*'], 'deny')
        self.assertEqual(helper['edit'][str(out / 'sub' / 'helper-*' / '**')], 'allow')
        self.assertEqual(helper['bash']['*'], 'deny')

    def test_every_agent_denies_every_protected_path(self):
        out = self.root / 'dispatch'
        for entry in self.roster():
            merged = opencode_dispatch.merged_agent_permission(
                opencode_dispatch.agent_permission_rules(entry['name'], entry, out))
            for action in ('read', 'edit', 'external_directory'):
                for name in opencode_dispatch.PROTECTED_PATHS:
                    self.assertEqual(merged[action][name], 'deny', f'{entry["name"]} {action} {name}')
                    self.assertEqual(merged[action][f'**/{name}'], 'deny', f'{entry["name"]} {action} **/{name}')
            for name in opencode_dispatch.PROTECTED_PATHS:
                self.assertEqual(merged['bash'][f'*{name}*'], 'deny', f'{entry["name"]} bash {name}')

    def test_subagent_hint_names_the_agents_and_folders(self):
        hint = opencode_dispatch.subagent_hint(self.out, self.roster())
        self.assertLess(len(hint.split()), opencode_dispatch.SUBAGENT_HINT_WORDS)
        for word in ('scout', 'helper', 'at most one helper'):
            self.assertIn(word, hint)
        self.assertIn(str(self.out / 'sub' / 'helper-<n>'), hint)
        self.assertEqual(opencode_dispatch.subagent_hint(self.out, []), '')

    def test_prompt_carries_the_subagent_hint(self):
        code, _ = self.run_dispatch('success', extra=['--subagents'], out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertIn('Subagents: call scout', argv[-1])
        self.assertIn('at most one helper', argv[-1])

    def test_no_subagents_omits_the_hint(self):
        code, _ = self.run_dispatch('success', extra=['--no-subagents'], out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertNotIn('Subagents: call', argv[-1])

    def test_usage_from_events_adds_child_agent_rows(self):
        events_text = ''.join(json.dumps(event) + '\n' for event in RECORDED_EVENTS)
        document = self.document()
        choice = opencode_dispatch.resolve_chain('flash-free', document)[0][0]
        children = [{'agent': 'scout', 'model': 'opencode/deepseek-v4.1-flash-free', 'session_id': 'ses_s',
                     'input': 10, 'output': 2, 'reasoning': 1, 'cache_read': 100, 'cache_write': 0, 'cost': 0.0}]
        usage = opencode_dispatch.usage_from_events(events_text, choice, time.monotonic(), 0, children=children)
        self.assertEqual(usage['input'], 310)
        self.assertEqual(usage['output'], 32)
        self.assertEqual(usage['reasoning'], 13)
        self.assertEqual(usage['cache_read'], 450)
        self.assertEqual([row['agent'] for row in usage['agents']], ['main', 'scout'])
        self.assertEqual(usage['agents'][0]['input'], 300)
        self.assertEqual(usage['agents'][1]['model'], 'opencode/deepseek-v4.1-flash-free')

    def test_child_usage_rows_read_the_session_table(self):
        database = self.root / 'session.db'
        connection = sqlite3.connect(database)
        connection.execute('create table session_v2 (id text, parent_id text, agent text, model text, cost real, '
                           'tokens_input integer, tokens_output integer, tokens_reasoning integer, '
                           'tokens_cache_read integer, tokens_cache_write integer, time_busy integer, '
                           'time_idle integer, time_created integer)')
        columns = ('id, parent_id, agent, model, cost, tokens_input, tokens_output, tokens_reasoning, '
                   'tokens_cache_read, tokens_cache_write, time_busy, time_idle, time_created')
        model = json.dumps({'providerID': 'opencode-go', 'id': 'deepseek-v4.1-flash', 'variant': 'high'})
        connection.execute(f'insert into session_v2 ({columns}) values (?,?,?,?,?,?,?,?,?,?,?,?,?)',
                           ('ses_root', None, 'build', model, 0, 5, 1, 0, 0, 0, 100, 200, 1))
        connection.execute(f'insert into session_v2 ({columns}) values (?,?,?,?,?,?,?,?,?,?,?,?,?)',
                           ('ses_old', 'ses_root', 'scout', model, 0, 1, 1, 0, 0, 0, 100, 200, 2))
        connection.execute(f'insert into session_v2 ({columns}) values (?,?,?,?,?,?,?,?,?,?,?,?,?)',
                           ('ses_child', 'ses_root', 'helper', model, 0.5, 10, 2, 1, 20, 0, 1000, None, 3))
        connection.execute(f'insert into session_v2 ({columns}) values (?,?,?,?,?,?,?,?,?,?,?,?,?)',
                           ('ses_other', 'ses_other_parent', 'helper', model, 9, 9, 9, 9, 9, 9, 1000, None, 4))
        connection.commit()
        connection.close()
        rows = opencode_dispatch.read_child_sessions('ses_root', 500, database=database)
        self.assertEqual([row['session_id'] for row in rows], ['ses_child'])
        usage = opencode_dispatch.child_usage_rows('ses_root', 500, database=database)
        self.assertEqual(usage[0]['agent'], 'helper')
        self.assertEqual(usage[0]['model'], 'opencode-go/deepseek-v4.1-flash#high')
        self.assertEqual(usage[0]['input'], 10)
        self.assertEqual(usage[0]['cost'], 0.5)
        self.assertIsNone(opencode_dispatch.read_child_sessions('ses_root', 0, database=self.root / 'missing.db'))

    def test_child_monitor_warns_when_two_helpers_overlap(self):
        rows = []
        monitor = opencode_dispatch.ChildSessionMonitor({'helper': 1}, lambda root, since: list(rows), 0,
                                                        clock=lambda: 0.0, poll_seconds=0)
        monitor.observe(json.dumps({'type': 'step_start', 'sessionID': 'ses_root'}))
        monitor.observe(json.dumps(self.subagent_event('helper', 'ses_h1')))
        rows.append(self.child_row('ses_h1', time_busy=10, time_idle=None))
        monitor.observe(json.dumps(self.subagent_event('helper', 'ses_h2')))
        self.assertEqual([warning['code'] for warning in monitor.warnings], ['CAP_EXCEEDED'])
        self.assertIn('ses_h1', monitor.warnings[0]['message'])
        self.assertIn('max_parallel 1', monitor.warnings[0]['message'])

    def test_child_monitor_allows_sequential_helpers(self):
        rows = []
        monitor = opencode_dispatch.ChildSessionMonitor({'helper': 1}, lambda root, since: list(rows), 0,
                                                        clock=lambda: 0.0, poll_seconds=0)
        monitor.observe(json.dumps(self.subagent_event('helper', 'ses_h1')))
        rows.append(self.child_row('ses_h1', time_busy=10, time_idle=20))
        monitor.observe(json.dumps(self.subagent_event('helper', 'ses_h2')))
        self.assertEqual(monitor.warnings, [])

    def test_subagent_call_reads_the_child_from_the_output_when_metadata_is_missing(self):
        event = self.subagent_event('scout', 'ses_s')
        event['part']['state'].pop('metadata')
        call = opencode_dispatch.subagent_call(event)
        self.assertEqual(call['agent'], 'scout')
        self.assertEqual(call['session_id'], 'ses_s')
        self.assertIsNone(opencode_dispatch.subagent_call({'type': 'tool_use', 'part': {'tool': 'read'}}))

    def test_cap_warning_reaches_the_result_and_usage(self):
        self.write_events([self.subagent_event('helper', 'ses_h1'), self.subagent_event('helper', 'ses_h2'),
                           {'type': 'text', 'sessionID': 'ses_root',
                            'part': {'type': 'text', 'messageID': 'm1', 'text': 'done'}},
                           {'type': 'step_finish', 'sessionID': 'ses_root',
                            'part': {'type': 'step-finish', 'reason': 'stop'}}])
        rows = [self.child_row('ses_h1', time_busy=10, time_idle=None),
                self.child_row('ses_h2', time_busy=20, time_idle=None)]
        with mock.patch.object(opencode_dispatch, 'read_child_sessions', return_value=rows):
            code, _ = self.run_dispatch('recorded', extra=['--subagents'], out_dir=self.out, timeout=30)
        self.assertEqual(code, 0)
        usage = self.usage()
        self.assertEqual(usage['warnings'][0]['code'], 'CAP_EXCEEDED')
        self.assertIn('## Dispatcher warnings', (self.out / '01-smoke.result.md').read_text())
        self.assertEqual([row['agent'] for row in usage['agents']], ['main', 'helper', 'helper'])
        row = json.loads(self.usage_log.read_text().splitlines()[0])
        self.assertEqual(row['warnings'][0]['code'], 'CAP_EXCEEDED')

    def test_usage_report_prints_the_agent_split(self):
        now = opencode_dispatch.utc_now().isoformat(timespec='seconds')
        rows = [{'utc': now, 'model': 'opencode/deepseek-v4.1-flash-free', 'provider': 'opencode',
                 'steps': 2, 'tool_calls': 1, 'input': 100, 'output': 10, 'reasoning': 0, 'cache_read': 50,
                 'cache_write': 0, 'cost': 0.0, 'list_cost': 0.0,
                 'agents': [{'agent': 'main', 'model': 'opencode/deepseek-v4.1-flash-free', 'input': 100,
                             'output': 10, 'reasoning': 0, 'cache_read': 50, 'cache_write': 0, 'cost': 0.0},
                            {'agent': 'scout', 'model': 'opencode/deepseek-v4.1-flash-free', 'input': 40,
                             'output': 4, 'reasoning': 1, 'cache_read': 10, 'cache_write': 0, 'cost': 0.0}]}]
        self.usage_log.write_text(''.join(json.dumps(row) + '\n' for row in rows))
        printed = io.StringIO()
        with contextlib.redirect_stdout(printed):
            code = opencode_dispatch.main(['--usage'])
        self.assertEqual(code, 0)
        self.assertIn('agent model runs input output reasoning cache_read cache_write cost', printed.getvalue())
        self.assertIn('scout opencode/deepseek-v4.1-flash-free 1 40 4 1 10 0 0.0', printed.getvalue())
        self.assertIn('main opencode/deepseek-v4.1-flash-free 1 100 10 0 50 0 0.0', printed.getvalue())

    def test_free_aliases_and_the_disabled_scout_are_gone(self):
        document = self.document()
        handset = document['handset']
        for alias in ('nemotron', 'mimo', 'big-pickle', 'hy4-flash-free', 'hungerg-free'):
            self.assertNotIn(alias, handset['aliases'])
        self.assertNotIn('scout-hy4', handset['agents'])
        # The catalogue rows stay for discovery.
        model = document['catalogue']['models']['opencode/hy4-flash-free']
        self.assertEqual(model['context'], 1048576)
        self.assertEqual(model['price'], {'input': 0, 'cache_read': 0, 'cache_write': None, 'output': 0})


    def test_free_limit_marks_the_shared_pool_until_the_retry(self):
        reset = opencode_dispatch.mark_free_pool_exhausted(60000, OFF_PEAK_MOMENT)
        self.assertEqual(opencode_dispatch.free_pool_reset(OFF_PEAK_MOMENT), reset)
        self.assertIsNone(opencode_dispatch.free_pool_reset(OFF_PEAK_MOMENT + timedelta(seconds=61)))

    def test_forced_free_hits_free_limit_and_skips_the_next_run(self):
        code, _ = self.run_dispatch('free_limit', model='free', extra=['--slots', '10'], out_dir=self.out)
        self.assertEqual(code, 1)
        state = json.loads((self.root / 'free_pool.json').read_text())
        self.assertIn('exhausted_until', state)
        self.assertEqual(len(self.marker.read_text().splitlines()), 1)
        second_out = self.root / 'second'
        code, stderr = self.run_dispatch('success', model='free', out_dir=second_out)
        self.assertEqual(code, 2)
        self.assertIn('free pool is exhausted', stderr)
        self.assertEqual(len(self.marker.read_text().splitlines()), 1)

    def test_auto_at_peak_with_an_exhausted_free_pool_waits_and_uses_go(self):
        document = self.document()
        opencode_dispatch.mark_free_pool_exhausted(60000, PEAK_MOMENT)
        waits = []
        with mock.patch.object(opencode_dispatch, 'wait_for_peak',
                               side_effect=lambda wanted, windows=None: waits.append(wanted) or OFF_PEAK_MOMENT), \
                contextlib.redirect_stderr(io.StringIO()):
            chain, problem = opencode_dispatch.resolve_chain('auto', document, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual(waits, [False])
        self.assertEqual(chain[0]['pool'], 'go')
        self.assertEqual(chain[0]['pool_reason'], 'peak->off-peak')

    def test_queue_reresolves_and_starts_a_fresh_session_on_a_model_change(self):
        queue_directory = self.root / 'boundary'
        queue_directory.mkdir()
        header = 'Contract-Systems: none - boundary test\nreply OK\n'
        (queue_directory / '01-first.prompt').write_text(header)
        (queue_directory / '02-second.prompt').write_text(header)
        moments = iter([OFF_PEAK_MOMENT, OFF_PEAK_MOMENT, PEAK_MOMENT, PEAK_MOMENT,
                        PEAK_MOMENT, PEAK_MOMENT, PEAK_MOMENT])
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'real_time', side_effect=lambda: next(moments)), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(queue_directory), '--slots', '1',
                                           '--cwd', str(self.root), '--timeout', '10'])
        self.assertEqual(code, 0)
        first = json.loads((queue_directory / '01-first.usage.json').read_text())
        second = json.loads((queue_directory / '02-second.usage.json').read_text())
        self.assertEqual((first['pool'], first['pool_reason']), ('go', 'off-peak'))
        self.assertEqual((second['pool'], second['pool_reason']), ('free', 'peak'))
        self.assertTrue(second['fresh'])

    def test_effort_defaults_to_high_and_clamps_to_the_model(self):
        document = self.document()
        go = opencode_dispatch.resolve_chain('go', document, moment=OFF_PEAK_MOMENT)[0][0]
        self.assertEqual(go['effort'], 'high')
        hy4 = opencode_dispatch.choice_from(document, 'opencode/hy4-flash-free', 'max',
                                            pool='free', peak_bound=False)
        self.assertEqual(hy4['effort'], 'high')
        self.assertIn('using high', hy4['effort_mapping'])
        deepseek = opencode_dispatch.choice_from(document, 'opencode/deepseek-v4.1-flash-free', 'max',
                                                 pool='free', peak_bound=False)
        self.assertEqual(deepseek['effort'], 'max')

    def test_policy_training_true_is_refused_and_paid_zen_stays_refused(self):
        document = self.document()
        document['catalogue']['models']['opencode/trainer-free'] = {
            'provider': 'opencode', 'id': 'trainer-free', 'effort': ['high'], 'context': 100000,
            'price': {'input': 0, 'cache_read': 0, 'cache_write': None, 'output': 0},
            'multipliers': [], 'training': True, 'zdr': None, 'free': True}
        trainer = opencode_dispatch.choice_from(document, 'opencode/trainer-free', 'high')
        code, message = opencode_dispatch.choice_refusal(trainer, document)
        self.assertEqual(code, 'MODEL_REFUSED')
        self.assertIn('training=true', message)
        paid_zen = opencode_dispatch.choice_from(document, 'opencode/deepseek-v4.1-flash', 'high')
        self.assertEqual(opencode_dispatch.choice_refusal(paid_zen, document)[0], 'MODEL_REFUSED')
        go_free = opencode_dispatch.choice_from(document, 'opencode-go/beam-free', 'high')
        self.assertIsNone(opencode_dispatch.choice_refusal(go_free, document)[0])

    def test_pool_globs_match_and_missing_entries_are_skipped(self):
        document = self.document()
        document['handset']['pools']['free']['models'] = ['*/hy4-flash*-free']
        expanded, notes = opencode_dispatch.expand_pool(document, 'free')
        self.assertIn('opencode/hy4-flash-free', expanded)
        self.assertEqual(notes, [])
        document['handset']['pools']['free']['models'] = ['opencode/missing-free',
                                                          'opencode/deepseek-v4.1-flash-free']
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            chain, problem = opencode_dispatch.resolve_chain('free', document, moment=OFF_PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual([choice['model'] for choice in chain], ['opencode/deepseek-v4.1-flash-free'])
        self.assertIn('missing from the catalogue', stderr.getvalue())

    def test_refresh_writes_discovered_free_and_marks_removed(self):
        path = self.root / 'discovery.json'
        document = self.document()
        document['catalogue'] = {'generated': '2026-01-01T00:00:00+00:00', 'models': {}}
        document.pop('discovered_free', None)
        opencode_dispatch.write_model_profiles(document, path)
        free_item = {'id': 'alpha-free', 'limit': {'context': 200000, 'output': 32000},
                     'cost': {'text': {'input': {'price': 0}, 'output': {'price': 0}}},
                     'capabilities': {'reasoning': {'effort': ['low', 'high']}}}
        paid_item = {'id': 'beta', 'limit': {'context': 100000, 'output': 10000},
                     'cost': {'text': {'input': {'price': 1}, 'output': {'price': 2}}}}

        def fetch_alpha(url):
            return [] if 'go' in url else [free_item, paid_item]

        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            opencode_dispatch.refresh_models(path, fetch=fetch_alpha)
        refreshed = json.loads(path.read_text())
        discovered = refreshed['discovered_free']['models']['opencode/alpha-free']
        self.assertEqual((discovered['id'], discovered['provider'], discovered['status']),
                         ('alpha-free', 'opencode', 'new'))
        self.assertEqual(discovered['effort'], ['low', 'high'])
        self.assertNotIn('opencode/beta', refreshed['discovered_free']['models'])

        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            opencode_dispatch.refresh_models(path, fetch=lambda url: [] if 'go' in url else [paid_item])
        refreshed = json.loads(path.read_text())
        self.assertEqual(refreshed['discovered_free']['models']['opencode/alpha-free']['status'], 'removed')
        self.assertIn('opencode/alpha-free', refreshed['discovered_free']['removed'])

    def test_ensure_catalogue_keeps_the_old_copy_when_the_fetch_fails(self):
        path = self.root / 'stale-catalogue.json'
        document = self.document()
        document['catalogue']['generated'] = '2026-01-01T00:00:00+00:00'
        opencode_dispatch.write_model_profiles(document, path)
        stderr = io.StringIO()
        with mock.patch.object(opencode_dispatch, 'fetch_models',
                               side_effect=urllib.error.URLError('offline')), \
                contextlib.redirect_stderr(stderr):
            result = self.real_ensure_catalogue_fresh(document, path=path)
        self.assertEqual(result['catalogue']['generated'], '2026-01-01T00:00:00+00:00')
        self.assertIn('refresh failed', stderr.getvalue())

    def test_operator_login_exports_a_private_copy_and_deletes_it(self):
        source = self.root / 'operator_password.source'
        source.write_text('swordfish\n')
        document = self.document()
        document['handset']['operator_password_file'] = str(source)
        with mock.patch.object(opencode_dispatch, 'load_model_profiles', return_value=document):
            code, stderr = self.run_dispatch('success', extra=['--operator-login'], out_dir=self.out)
        self.assertEqual(code, 0)
        info = json.loads((self.root / 'operator.json').read_text())
        self.assertTrue(info['exists'])
        self.assertEqual(info['mode'], '0o600')
        self.assertEqual(info['path'], str(self.out / 'state' / 'operator_password'))
        self.assertFalse(Path(info['path']).exists())
        argv = json.loads(self.args_file.read_text())
        self.assertIn('GXB_OPERATOR_PASSWORD_FILE', argv[-1])
        self.assertNotIn('swordfish', argv[-1])
        self.assertNotIn('swordfish', stderr)
        self.assertTrue(self.usage()['operator_login'])

    def test_subagents_are_off_by_default_and_skipped_when_free_is_exhausted(self):
        code, _ = self.run_dispatch('success', out_dir=self.out)
        self.assertEqual(code, 0)
        argv = json.loads(self.args_file.read_text())
        self.assertNotIn('Subagents: call', argv[-1])

        opencode_dispatch.mark_free_pool_exhausted(60000, OFF_PEAK_MOMENT)
        skipped_out = self.root / 'skipped'
        code, stderr = self.run_dispatch('success', model='opencode-go/deepseek-v4.1-flash',
                                         extra=['--subagents'], out_dir=skipped_out)
        self.assertEqual(code, 0)
        self.assertIn('subagents not rendered', stderr)
        argv = json.loads(self.args_file.read_text())
        self.assertNotIn('Subagents: call', argv[-1])
        self.assertTrue(self.usage(skipped_out)['subagents_enabled'])
        self.assertIn('exhausted', self.usage(skipped_out)['subagents_skipped'])

    def test_worker_mcp_leaves_out_a_missing_executable(self):
        document = self.document()
        document['handset']['worker_mcp'] = {
            'ghost': {'type': 'local', 'command': ['no-such-mcp-executable-xyz']},
            'playwright': {'type': 'local', 'command': ['npx', '--version']},
        }
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            rendered = opencode_dispatch.worker_mcp(document)
        self.assertNotIn('ghost', rendered)
        self.assertIn('playwright', rendered)
        self.assertIn('not on PATH', stderr.getvalue())

    def test_usage_row_records_pool_model_and_reason(self):
        code, _ = self.run_dispatch('success', model='auto', out_dir=self.out)
        self.assertEqual(code, 0)
        usage = self.usage()
        self.assertEqual((usage['pool'], usage['pool_reason']), ('go', 'off-peak'))
        self.assertEqual(usage['model'], 'opencode-go/deepseek-v4.1-flash')
        row = json.loads(self.usage_log.read_text().splitlines()[0])
        self.assertEqual((row['pool'], row['pool_reason']), ('go', 'off-peak'))


    def test_modular_settings_and_free_model_compaction_exclusion(self):
        settings_file = self.root / 'settings.json'
        settings_file.write_text(json.dumps({
            'approved_go': ['deepseek-v4.1-flash', 'hy4-flash'],
            'models': {
                'opencode-go/deepseek-v4.1-flash': {'compaction': 'auto-compact', 'auto_compact_input': 350000, 'peak_bound': True},
                'opencode-go/hy4-flash': {'compaction': 'auto-compact', 'auto_compact_input': 300000, 'peak_bound': False},
                'opencode/hy4-flash-free': {'auto_compact_input': 999999},
            },
        }), encoding='utf-8')
        document = opencode_dispatch.load_model_profiles(self.models_file, settings_path=settings_file)
        ds = opencode_dispatch.choice_from(document, 'opencode-go/deepseek-v4.1-flash', 'high')
        self.assertEqual(ds['auto_compact_input'], 350000)
        self.assertTrue(ds['peak'])
        free = opencode_dispatch.choice_from(document, 'opencode/hy4-flash-free', 'high')
        self.assertIsNone(free['auto_compact_input'])
        self.out.mkdir(exist_ok=True)
        opencode_dispatch.run_config(self.root, self.out, free, 10, document=document)
        project = json.loads((self.root / '.opencode' / 'opencode.json').read_text())
        self.assertNotIn('providers', project)

    def test_openai_pool_and_dynamic_openai_catalogue_refresh(self):
        models_file = self.root / 'models.json'
        openai_file = self.root / 'openai_models.json'
        opencode_dispatch.write_model_profiles(self.document(), models_file)
        zen_luna = {
            'id': 'gpt-6-luna', 'limit': {'context': 1050000, 'input': 922000, 'output': 128000},
            'cost': {'text': {'input': {'price': 0.1, 'cache': {'read': 0.01, 'write': {'30m': 0.125, '12h': 0.25}}},
                              'output': {'price': 0.5}},
                     'multipliers': [{'when': {}, 'factor': {'text': 2}}]},
            'capabilities': {'reasoning': {'effort': ['none', 'low', 'medium', 'high', 'xhigh', 'max']}},
            'recommended_api': 'responses',
        }
        zen_sol = {
            'id': 'gpt-6.1-sol', 'limit': {'context': 1050000, 'input': 922000, 'output': 128000},
            'cost': {'text': {'input': {'price': 2, 'cache': {'read': 0.1, 'write': {'30m': 2.5, '12h': 5}}},
                              'output': {'price': 10}},
                     'multipliers': [{'when': {}, 'factor': {'text': 2}}]},
            'capabilities': {'reasoning': {'effort': ['low', 'medium', 'high', 'xhigh', 'max']}},
            'recommended_api': 'responses',
        }
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            opencode_dispatch.refresh_models(
                models_file,
                fetch=lambda url: [] if 'go' in url else [zen_luna, zen_sol],
                openai_path=openai_file,
                discover_openai=lambda: ['openai/gpt-6-luna', 'openai/gpt-6.1-sol', 'openai/gpt-6.2-sol'],
            )
        self.assertTrue(openai_file.is_file())
        document = opencode_dispatch.load_model_profiles(models_file, openai_path=openai_file)
        chain, problem = opencode_dispatch.resolve_chain('openai', document, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual([c['model'] for c in chain], ['openai/gpt-6-luna'])
        self.assertEqual(chain[0]['pool'], 'openai')
        self.assertFalse(chain[0]['peak'])
        self.assertEqual(chain[0]['effort'], 'xhigh')
        self.assertEqual(chain[0]['auto_compact_input'], 250000)
        self.out.mkdir(exist_ok=True)
        opencode_dispatch.run_config(self.root, self.out, chain[0], 20, document=document)
        luna_cfg = json.loads((self.root / '.opencode' / 'opencode.json').read_text())
        self.assertTrue(luna_cfg['compaction']['auto'])
        self.assertEqual(luna_cfg['providers']['openai']['models']['gpt-6-luna']['limit']['input'], 250000)
        self.assertEqual(luna_cfg['providers']['openai']['settings']['compaction'], {'type': 'native'})
        self.assertEqual(luna_cfg['agents']['compaction']['model'], 'openai/gpt-6-luna#xhigh')
        free = opencode_dispatch.choice_from(document, 'opencode/hy4-flash-free', 'high', pool='free', peak_bound=False)
        self.assertEqual(opencode_dispatch.compaction_agent(document, chain[0], free)['model'],
                         'openai/gpt-6-luna#xhigh')
        sol_chain, problem = opencode_dispatch.resolve_chain('openai/gpt-6.1-sol', document, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual(sol_chain[0]['compaction'], 'never-compact')
        self.assertIsNone(sol_chain[0]['auto_compact_input'])
        opencode_dispatch.run_config(self.root, self.out, sol_chain[0], 20, document=document)
        sol_cfg = json.loads((self.root / '.opencode' / 'opencode.json').read_text())
        self.assertFalse(sol_cfg['compaction']['auto'])
        self.assertNotIn('providers', sol_cfg)
        self.assertTrue(sol_chain[0]['native_compaction'])
        sol_compacting = dict(sol_chain[0], compaction='auto-compact')
        free = opencode_dispatch.choice_from(document, 'opencode/hy4-flash-free', 'high', pool='free', peak_bound=False)
        self.assertEqual(opencode_dispatch.compaction_agent(document, sol_compacting, free)['model'],
                         opencode_dispatch.model_specification(sol_compacting))
        opencode_dispatch.run_config(self.root, self.out, sol_compacting, 20, document=document)
        sol_cfg = json.loads((self.root / '.opencode' / 'opencode.json').read_text())
        self.assertEqual(sol_cfg['providers']['openai']['settings']['compaction'], {'type': 'native'})
        self.assertEqual(opencode_dispatch.default_pool_for_provider('openai'), 'openai')

    def test_per_model_peak_hy4_runs_at_peak_and_go_does_not_substitute_hy4(self):
        document = self.document()
        document['catalogue']['models']['opencode-go/hy4-flash'] = {
            'provider': 'opencode-go', 'id': 'hy4-flash', 'effort': ['none', 'high'],
            'context': 1048576, 'input': 983040, 'output': 65536,
            'price': {'input': 0.07, 'cache_read': 0.003, 'cache_write': None, 'output': 0.281},
            'multipliers': [], 'training': None, 'zdr': None, 'free': False,
        }
        hy4_chain, problem = opencode_dispatch.resolve_chain('opencode-go/hy4-flash', document, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertTrue(hy4_chain[0]['approved'])
        self.assertFalse(hy4_chain[0]['peak'])
        self.assertEqual(hy4_chain[0]['auto_compact_input'], 300000)
        go_chain, problem = opencode_dispatch.resolve_chain('go', document, moment=PEAK_MOMENT)
        self.assertIsNone(problem)
        self.assertEqual([c['model'] for c in go_chain], ['opencode-go/deepseek-v4.1-flash'])
        self.assertTrue(go_chain[0]['peak'])

    def test_task_message_body_prepends_worker_rules_on_fresh_and_header_on_resume(self):
        prompt = self.root / '01-check.prompt'
        prompt.write_text('Contract-Systems: none - test\nDo the work.\n', encoding='utf-8')
        fresh_msg = opencode_dispatch.task_message_body(prompt, None, fresh=True)
        self.assertIn('Rules for every worker session', fresh_msg)
        self.assertIn('Task:\n', fresh_msg)
        self.assertTrue(fresh_msg.endswith('Do the work.\n'))
        resumed_msg = opencode_dispatch.task_message_body(prompt, None, fresh=False)
        self.assertNotIn('Rules for every worker session', resumed_msg)
        self.assertTrue(resumed_msg.startswith(opencode_dispatch.fleet_queue.RESUMED_TASK_HEADER))
        self.assertTrue(resumed_msg.endswith('Do the work.\n'))

    def test_dict_price_and_multiplier_factor_handled_safely_in_list_cost(self):
        choice = {
            'free': False,
            'price': {'input': 2, 'cache_read': 0.1, 'cache_write': {'30m': 2.5, '12h': 5}, 'output': 10},
            'multipliers': [{'days': [], 'windows': [], 'factor': {'text': 2}}],
        }
        totals = {'input': 100000, 'cache_read': 100000, 'cache_write': 100000, 'output': 10000}
        self.assertEqual(opencode_dispatch.peak_multiplier(choice, PEAK_MOMENT), 1.0)
        cost = opencode_dispatch.list_cost(choice, totals, PEAK_MOMENT)
        self.assertAlmostEqual(cost, 0.56, places=6)


    def test_ensure_catalogue_fresh_preserves_settings_and_openai_catalogue(self):
        models_file = self.root / 'models.json'
        settings_file = self.root / 'settings.json'
        openai_file = self.root / 'openai_models.json'
        stale_doc = self.document()
        stale_doc['catalogue']['generated'] = '2020-01-01T00:00:00+00:00'
        stale_doc['handset']['approved_go'] = ['deepseek-v4.1-flash']
        stale_doc['handset']['models']['opencode-go/deepseek-v4.1-flash']['auto_compact_input'] = 450000
        opencode_dispatch.write_model_profiles(stale_doc, models_file)
        settings_file.write_text(json.dumps({
            'approved_go': ['deepseek-v4.1-flash', 'hy4-flash'],
            'models': {'opencode-go/deepseek-v4.1-flash': {'auto_compact_input': 350000}},
        }), encoding='utf-8')
        openai_file.write_text(json.dumps({
            'generated': '2026-12-04T00:00:00+00:00',
            'models': {'openai/gpt-6-luna': {'provider': 'openai', 'id': 'gpt-6-luna', 'effort': ['xhigh'],
                                             'context': 1050000, 'multipliers': [], 'free': False}},
        }), encoding='utf-8')
        with mock.patch.object(opencode_dispatch, 'MODEL_PROFILES', models_file), \
                mock.patch.object(opencode_dispatch, 'SETTINGS_PATH', settings_file), \
                mock.patch.object(opencode_dispatch, 'OPENAI_MODELS_PATH', openai_file), \
                mock.patch.object(opencode_dispatch, 'discover_openai_model_ids', return_value=['openai/gpt-6-luna']), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            refreshed = opencode_dispatch.ensure_catalogue_fresh(
                fetch=lambda url: [{'id': 'deepseek-v4.1-flash', 'limit': {'context': 1000000},
                                    'capabilities': {'reasoning': {'effort': ['low', 'high', 'max']}}}] if 'go' in url else [])
        self.assertEqual(refreshed['handset']['approved_go'], ['deepseek-v4.1-flash', 'hy4-flash'])
        self.assertEqual(refreshed['handset']['models']['opencode-go/deepseek-v4.1-flash']['auto_compact_input'], 350000)
        self.assertIn('openai/gpt-6-luna', refreshed['catalogue']['models'])

    def test_single_task_returns_nonzero_when_contract_compliance_fails(self):
        prompt = self.root / '01-fail.prompt'
        prompt.write_text('Contract-Systems: otabuild\nDo the task.\n', encoding='utf-8')
        manifest = {'revision': 1, 'systems': ['otabuild'], 'unresolved': 0, 'tree': str(self.root), 'base_commit': 'abc',
                    'contracts': [{'id': 'C1', 'status': 'IN_FORCE', 'review': None, 'systems': ['otabuild'],
                                   'reasons': ['MID 1'], 'document': str(self.root / 'missing.md'),
                                   'sha256': 'a' * 64, 'tier': 'binding'}]}
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'prepare_manifest', return_value=(manifest, None, None)), \
                mock.patch.object(opencode_dispatch, 'system_map_problem', return_value=None), \
                mock.patch.object(opencode_dispatch, 'enforce_contracts', return_value=('FAIL', ['missing row C1'])), \
                mock.patch.object(opencode_dispatch.contract_manifest, 'record_dispatch'), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--model', 'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--out', str(self.out), '--timeout', '10', str(prompt)])
        self.assertEqual(code, opencode_dispatch.EXIT_FAILURE)
        self.assertTrue((self.out / '01-fail.result.md').is_file())

    def test_run_prompt_does_not_publish_result_md_prematurely(self):
        prompt = self.root / '01-no-premature.prompt'
        prompt.write_text('hello\n', encoding='utf-8')
        self.out.mkdir(exist_ok=True)
        document = self.document()
        chain, _ = opencode_dispatch.resolve_chain('opencode-go/deepseek-v4.1-flash', document, moment=OFF_PEAK_MOMENT)
        args = argparse.Namespace(document=document, route=None, effort=None, ignore_peak=False, patient=False,
                                  slots=1, timeout=10, steps=10, read_only=False, compacted_before=False,
                                  subagents=False, no_subagents=True, keep_tokens=15000, operator_login=False)
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            outcome = opencode_dispatch.run_prompt(prompt, '01-no-premature', chain, self.root, '01-no-premature',
                                                   args, self.out, self.out / 'state', None, True)
        self.assertTrue(outcome['ok'])
        self.assertFalse((self.out / '01-no-premature.result.md').exists())
        self.assertTrue((self.out / '01-no-premature.usage.json').is_file())

    def test_run_config_isolates_private_config_dir_per_task_name(self):
        self.out.mkdir(exist_ok=True)
        document = self.document()
        choice = opencode_dispatch.resolve_chain('opencode-go/deepseek-v4.1-flash', document, moment=OFF_PEAK_MOMENT)[0][0]
        dir_a = opencode_dispatch.run_config(self.root, self.out, choice, 10, document=document, name='task-a')
        dir_b = opencode_dispatch.run_config(self.root, self.out, choice, 20, document=document, name='task-b')
        self.assertNotEqual(dir_a, dir_b)
        self.assertEqual(dir_a.name, 'opencode-config-task-a')
        self.assertEqual(dir_b.name, 'opencode-config-task-b')
        self.assertEqual(json.loads((dir_a / 'opencode.json').read_text())['agents']['build']['steps'], 10)
        self.assertEqual(json.loads((dir_b / 'opencode.json').read_text())['agents']['build']['steps'], 20)

    def test_review_pool_for_choice_maps_author_identities(self):
        self.assertEqual(opencode_dispatch.review_pool_for_choice({'model': 'opencode-go/deepseek-v4.1-flash', 'provider': 'opencode-go'}, 'go'), 'deepseek')
        self.assertEqual(opencode_dispatch.review_pool_for_choice({'model': 'openai/gpt-6-luna', 'provider': 'openai'}, 'openai'), 'codex')
        self.assertEqual(opencode_dispatch.review_pool_for_choice({'model': 'opencode-go/hy4-flash', 'provider': 'opencode-go'}, 'go'), 'hy4')

    def test_followup_preserves_turn1_transcript_and_does_not_double_log_usage(self):
        self.out.mkdir(exist_ok=True)
        transcript = self.out / '01-fu.transcript.jsonl'
        transcript.write_text(json.dumps({'type': 'assistant', 'message': {'content': [
            {'type': 'tool_use', 'name': 'Read', 'input': {'file_path': '/turn1/contract.md'}}]}}) + '\n', encoding='utf-8')
        document = self.document()
        choice = opencode_dispatch.resolve_chain('opencode-go/deepseek-v4.1-flash', document, moment=OFF_PEAK_MOMENT)[0][0]
        outcome = {'ok': True, 'choice': choice, 'session_id': 'ses_1', 'answer': 'first',
                   'usage': {'steps': 1, 'tool_calls': 1, 'invalid_tool_calls': 0, 'codemode_calls': 1,
                             'plain_tool_calls': 0, 'input': 100, 'output': 50, 'reasoning': 0,
                             'cache_read': 0, 'cache_write': 0, 'cost': 0.01, 'list_cost': 0.01,
                             'seconds': 1.0, 'generation_seconds': 1.0, 'context': 100, 'codemode': True,
                             'agents': [], 'warnings': []},
                   'warnings': []}
        args = argparse.Namespace(timeout=10, steps=10, read_only=False, roster=[], compaction=None,
                                  keep_tokens=15000, document=document, operator_password_path=None)
        usage_log = self.root / 'usage.jsonl'
        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'USAGE_LOG', usage_log), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            follow = opencode_dispatch.answer_with_follow_up(outcome, 'fix compliance', args, self.root,
                                                             self.out, self.out / 'state', '01-fu')
        self.assertTrue(follow['ok'])
        self.assertIn('/turn1/contract.md', transcript.read_text(encoding='utf-8'))
        self.assertFalse(usage_log.exists())


    def test_queue_prompts_excludes_generated_followup_and_message_prompts(self):
        qdir = self.root / 'q_filter'
        qdir.mkdir()
        (qdir / '01-job.prompt').write_text('done task\n', encoding='utf-8')
        (qdir / '01-job.result.md').write_text('done\n', encoding='utf-8')
        (qdir / '01-job.followup.prompt').write_text('stale followup\n', encoding='utf-8')
        (qdir / '01-job.message.prompt').write_text('stale message\n', encoding='utf-8')
        (qdir / '02-next.prompt').write_text('next task\n', encoding='utf-8')
        self.assertEqual([p.name for p in opencode_dispatch.queue_prompts(qdir)], ['02-next.prompt'])

    def test_queue_logs_merged_usage_after_followup(self):
        qdir = self.root / 'q_usage'
        qdir.mkdir()
        (qdir / '01-job.prompt').write_text('Contract-Systems: otabuild\nDo work.\n', encoding='utf-8')
        manifest = {'revision': 1, 'systems': ['otabuild'], 'unresolved': 0, 'tree': str(self.root),
                    'base_commit': 'abc', 'contracts': []}
        usage_log = self.root / 'q_usage.jsonl'

        def fake_enforce(prompt, mf, outcome, arguments, cwd, out, state_dir, name):
            follow_usage = dict(outcome['usage'])
            follow_usage['steps'] = 1
            follow_usage['input'] = 50
            follow_usage['output'] = 5
            outcome['usage'] = opencode_dispatch.merge_usage(outcome['usage'], follow_usage)
            return 'PASS', []

        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'USAGE_LOG', usage_log), \
                mock.patch.object(opencode_dispatch, 'prepare_manifest', return_value=(manifest, None, None)), \
                mock.patch.object(opencode_dispatch, 'system_map_problem', return_value=None), \
                mock.patch.object(opencode_dispatch, 'enforce_contracts', side_effect=fake_enforce), \
                mock.patch.object(opencode_dispatch.contract_manifest, 'record_dispatch'), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--queue', str(qdir), '--slots', '1', '--model',
                                           'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--timeout', '10'])
        self.assertEqual(code, 0)
        logged = json.loads(usage_log.read_text(encoding='utf-8').splitlines()[-1])
        saved = json.loads((qdir / '01-job.usage.json').read_text(encoding='utf-8'))
        self.assertEqual(logged['input'], saved['input'])
        self.assertGreaterEqual(saved['input'], 50)
        self.assertGreaterEqual(logged['steps'], 1)

    def test_hy4_author_trailer_and_review_identity_match(self):
        self.assertEqual(opencode_dispatch.contract_manifest.trailer_pool('HY4 Flash <noreply@tencent.ai>'), 'hy4')
        self.assertEqual(opencode_dispatch.review_pool_for_choice(
            {'model': 'opencode-go/hy4-flash', 'provider': 'opencode-go'}, 'go'), 'hy4')

    def test_report_status_distinguishes_held_and_failed_contract_from_done(self):
        self.out.mkdir(exist_ok=True)
        (self.out / '01-held.result.md').write_text('report\n', encoding='utf-8')
        (self.out / '01-held.held.json').write_text(json.dumps({'contract_status': 'FAIL', 'preflight': None}), encoding='utf-8')
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            opencode_dispatch.report_status(self.out, '01-held')
        self.assertIn('01-held: held', buf.getvalue())
        (self.out / '02-fail.result.md').write_text('report\n', encoding='utf-8')
        (self.out / '02-fail.usage.json').write_text(json.dumps({'contract_status': 'FAIL', 'preflight': None,
            'steps': 1, 'tool_calls': 0, 'input': 1, 'output': 1, 'reasoning': 0, 'cache_read': 0, 'cache_write': 0,
            'cache_hit_ratio': 0.0, 'cost': 0.0, 'seconds': 1.0, 'exit': 0}), encoding='utf-8')
        buf2 = io.StringIO()
        with contextlib.redirect_stdout(buf2):
            opencode_dispatch.report_status(self.out, '02-fail')
        self.assertIn('02-fail: failed (contract=FAIL', buf2.getvalue())

    def test_preflight_runs_for_contract_systems_none(self):
        prompt = self.root / '01-none-pre.prompt'
        prompt.write_text('Contract-Systems: none - test\nPost-Check: preflight --base main --database gxb_test\nDo work.\n',
                          encoding='utf-8')
        usage_log = self.root / 'usage.jsonl'
        manifest = {'systems': [], 'tree': str(self.root), 'revision': 1}
        called = []

        def fake_preflight(p, m, outcome, args, cwd, out, state_dir, name):
            called.append(name)
            outcome['answer'] += '\n\n## Queue preflight\nRED\n```\nfailed\n```\n'
            return 'RED'

        with mock.patch.dict(os.environ, self.fake_environment('success')), \
                mock.patch.object(opencode_dispatch, 'USAGE_LOG', usage_log), \
                mock.patch.object(opencode_dispatch, 'prepare_manifest', return_value=(manifest, None, None)), \
                mock.patch.object(opencode_dispatch, 'enforce_preflight', side_effect=fake_preflight), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            code = opencode_dispatch.main(['--model', 'opencode-go/deepseek-v4.1-flash', '--cwd', str(self.root),
                                           '--out', str(self.out), '--timeout', '10', str(prompt)])
        self.assertEqual(code, opencode_dispatch.EXIT_FAILURE)
        self.assertEqual(called, ['01-none-pre'])
        self.assertIn('## Queue preflight', (self.out / '01-none-pre.result.md').read_text(encoding='utf-8'))

    def test_refresh_models_preserves_provider_on_empty_fetch_and_refuses_empty_catalogue(self):
        profiles = self.root / 'profiles.json'
        seed_doc = opencode_dispatch.default_document()
        seed_doc['catalogue']['models'] = {
            'opencode-go/deepseek-v4.1-flash': {'provider': 'opencode-go', 'id': 'deepseek-v4.1-flash', 'free': False},
            'opencode/mimo-v2-pro-free': {'provider': 'opencode', 'id': 'mimo-v2-pro-free', 'free': True},
        }
        opencode_dispatch.write_model_profiles(seed_doc, profiles)

        def partial_fetch(url):
            if url == opencode_dispatch.GO_MODELS_URL:
                return []
            return [{'id': 'mimo-v2-pro-free', 'context': 262144, 'free': True}]

        err = io.StringIO()
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(err):
            code = opencode_dispatch.refresh_models(profiles, fetch=partial_fetch, discover_openai=lambda: [])
        self.assertEqual(code, 0)
        self.assertIn('preserving 1 cached entries', err.getvalue())
        reloaded = json.loads(profiles.read_text(encoding='utf-8'))
        self.assertIn('opencode-go/deepseek-v4.1-flash', reloaded['catalogue']['models'])
        self.assertIn('opencode/mimo-v2-pro-free', reloaded['catalogue']['models'])

        empty_target = self.root / 'empty_profiles.json'
        err2 = io.StringIO()
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(err2):
            code2 = opencode_dispatch.refresh_models(empty_target, fetch=lambda _url: [], discover_openai=lambda: [])
        self.assertEqual(code2, opencode_dispatch.EXIT_FAILURE)
        self.assertFalse(empty_target.exists())

    def test_load_warns_on_corrupt_json_and_writes_atomically(self):
        bad = self.root / 'corrupt.json'
        bad.write_text('{not valid json', encoding='utf-8')
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            doc = opencode_dispatch.load_model_profiles(bad)
            settings = opencode_dispatch.load_settings(bad)
            openai_models = opencode_dispatch.load_openai_models(bad)
        self.assertEqual(doc['catalogue']['models'], {})
        self.assertEqual(settings, {})
        self.assertEqual(openai_models, {})
        self.assertIn('WARNING could not read', err.getvalue())

        target = self.root / 'atomic_models.json'
        opencode_dispatch.write_model_profiles(opencode_dispatch.default_document(), target)
        opencode_dispatch.write_openai_models({'openai/gpt-6-luna': {'id': 'gpt-6-luna'}}, self.root / 'atomic_oa.json')
        self.assertEqual(list(self.root.glob('.*.tmp')), [])

    def test_free_pool_exhaustion_uses_error_time_not_start_time(self):
        import datetime as dt
        import types
        t_start = dt.datetime(2026, 12, 4, 10, 0, 0, tzinfo=dt.timezone.utc)
        t_error = dt.datetime(2026, 12, 4, 10, 15, 0, tzinfo=dt.timezone.utc)
        times = iter([t_start, t_error])
        prompt = self.root / '01-free.prompt'
        prompt.write_text('hi\n', encoding='utf-8')
        self.out.mkdir(exist_ok=True)
        recorded = []

        def fake_mark(retry_ms, moment):
            recorded.append(moment)
            return moment + dt.timedelta(milliseconds=retry_ms or 60000)

        args = types.SimpleNamespace(route='free', ignore_peak=False, effort='high', slots=None,
                                     timeout=10, steps=5, read_only=False, scratch_only=False,
                                     subagents=False, operator_password_path=None, compacted_before=False,
                                     document=opencode_dispatch.default_document())
        chain = [{'model': 'opencode/mimo-v2-pro-free', 'effort': 'high', 'provider': 'opencode', 'pool': 'free',
                  'pool_reason': 'explicit', 'training': False, 'zdr': True, 'free': True, 'peak': False}]
        fake_outcome = {'ok': False, 'error_code': 'PROVIDER_FREE_LIMIT', 'error_class': 'free-limit', 'retry_after_ms': 60000}
        with mock.patch.object(opencode_dispatch, 'real_time', side_effect=lambda: next(times, t_error)), \
                mock.patch.object(opencode_dispatch, 'run_prompt_once', return_value=fake_outcome), \
                mock.patch.object(opencode_dispatch, 'mark_free_pool_exhausted', side_effect=fake_mark), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            opencode_dispatch.run_prompt(prompt, '01-free', chain, self.root, '01-free', args, self.out, self.out / 'state', None, True)
        self.assertEqual(recorded, [t_error])

    def test_report_status_prefers_live_pid_over_stale_error_json(self):
        self.out.mkdir(exist_ok=True)
        err_path = self.out / '01-retry.error.json'
        pid_path = self.out / '01-retry.pid'
        err_path.write_text(json.dumps({'error_code': 'TIMEOUT'}), encoding='utf-8')
        old_time = time.time() - 60
        os.utime(err_path, (old_time, old_time))
        pid_path.write_text(str(os.getpid()), encoding='utf-8')
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            opencode_dispatch.report_status(self.out, '01-retry')
        self.assertIn(f'01-retry: running (pid {os.getpid()})', buf.getvalue())


if __name__ == '__main__':
    unittest.main()
