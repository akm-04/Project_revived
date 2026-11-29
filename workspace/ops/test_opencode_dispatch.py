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
import subprocess
import sys
import tempfile
import time
import unittest
import urllib.error
from datetime import datetime, timezone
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

    def fake_environment(self, mode, context_tokens=None, once_file=None):
        environment = {
            'OPENCODE_BIN': str(self.fake),
            'FAKE_OPENCODE_MODE': mode,
            'FAKE_OPENCODE_MARKER': str(self.marker),
            'FAKE_CHILD_PID_FILE': str(self.child_pid_file),
            'FAKE_ARGS_FILE': str(self.args_file),
            'FAKE_EVENTS_FILE': str(self.events_file),
            'FAKE_COMPACT_MARKER': str(self.compact_marker),
            'FAKE_SESSION_ID': 'ses_fake',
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
        resolved, problem = opencode_dispatch.resolve_model('flash-max', profiles)
        self.assertIsNone(problem)
        self.assertEqual(resolved['model'], 'opencode-go/deepseek-v4.1-flash')
        self.assertEqual(resolved['variant'], 'max')
        self.assertEqual(resolved['peak'], 'deepseek')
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
            code, _ = self.run_dispatch('success', model='deepseek/deepseek-flash', out_dir=self.out, now=None)
        self.assertEqual(code, 1)
        self.assertEqual(self.error_code(), 'MODEL_REFUSED')
        self.assertFalse(self.marker.exists())

        allowed_out = self.root / 'allowed'
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='deepseek/deepseek-flash', extra=['--ignore-peak'],
                                        out_dir=allowed_out, now=None)
        self.assertEqual(code, 0)
        self.assertEqual((allowed_out / '01-smoke.result.md').read_text().strip(), 'OK')

        off_peak_out = self.root / 'off-peak'
        with mock.patch.object(opencode_dispatch, 'real_time', return_value=OFF_PEAK_MOMENT):
            code, _ = self.run_dispatch('success', model='deepseek/deepseek-flash', out_dir=off_peak_out, now=None)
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
        code, _ = self.run_dispatch('success', extra=['--background'], out_dir=self.out)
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
        self.assertIn('days old; run --refresh-models', stderr.getvalue())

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

    def test_effort_must_be_a_model_level(self):
        code, stderr = self.run_dispatch('success', extra=['--effort', 'turbo'], out_dir=self.out)
        self.assertEqual(code, 1)
        self.assertIn('low, high, max', stderr)
        self.assertEqual(self.error_code(), 'MODEL_REFUSED')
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
                         450000)
        private_settings = json.loads((private / 'opencode.json').read_text())
        self.assertEqual(private_settings['plugins'], ['@upstash/context7-opencode'])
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

if __name__ == '__main__':
    unittest.main()
