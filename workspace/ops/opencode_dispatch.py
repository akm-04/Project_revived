#!/usr/bin/env python3
"""Run prompt files through the native OpenCode CLI, headless, as the OpenCode fleet tool.

usage: opencode_dispatch.py --model <alias|provider/model[#effort]> --cwd <dir> [--effort <level>] [--read-only]
       [--session <id>] [--label <text>] [--timeout 7200] [--steps 300] [--context-cap 250000] [--out <dir>]
       [--background] [--ignore-peak] <name>.prompt
       opencode_dispatch.py --queue <dir> [--slots 2] --model ... --cwd ... [--timeout 7200] [--steps 300]
       opencode_dispatch.py --status <name> [--out <dir>]
       opencode_dispatch.py --usage [--since YYYY-MM-DD]
       opencode_dispatch.py --refresh-models
       opencode_dispatch.py --wait peak|off-peak

Parity with ops/fleet_queue.py: a fresh session's first message carries ops/FLEET_RULES_WORKER.md, a prompt with a
Contract-Systems header gets the stage registry's contract manifest rendered above its task, the answer is checked for
the Contract compliance section (one corrective follow-up in the same session), Post-Check: preflight runs
tools/gate_preflight.py, the outcome is recorded in the registry's dispatches.jsonl, and a failed task is HELD.
Queue tasks run serially in one session by default, so the prompt prefix (rules, manifest, task) stays byte-stable and
the provider's prompt cache keeps hitting; NN-name.fresh.prompt, a changed --cwd or a changed model starts a new session.

Models: ops/opencode_models.json holds a live catalogue (--refresh-models fetches the Go and Zen lists) and a hand-set
section (aliases, notes, context_cap, compaction policy, the Go approval list) that a refresh never overwrites. Only the
owner-approved Go models run; free Zen models run without a flag. --effort must be one of the model's levels. An alias
names an ordered fallback chain: a refused or failed model moves to the next one, and the model actually used is logged.

Compaction (per-run config, owner 11-29): auto-compact (DeepSeek) auto-compacts mid-task only near limit.input 450k and the
queue compacts between tasks above context_cap 250k. never-compact (Sol: one compaction costs about 10% of the 5-hour
window, and OpenAI bills cache reads higher past 270k) reuses the session below 140k and starts a new one above it.
native-compact (Luna, free models) keeps OpenCode's own auto-compaction and starts a new session between tasks above
context_cap (half the window, at most 250k);
a compaction that happens anyway is flagged. Every run sums the JSON event stream into a usage row
(tmp/opencode_usage.jsonl) with tokens, cache reads, cost from the catalogue prices, output tokens per second, tool
calls, compaction count and whether code mode was active.

Exit: 0 success, 1 task failure (TIMEOUT, EXIT_NONZERO, NO_RESULT, MODEL_REFUSED), 2 usage error.
"""
import argparse
import datetime
import email.utils
import fcntl
import hashlib
import json
import os
import queue
import re
import signal
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path

SCRIPT_DIRECTORY = Path(__file__).resolve().parent


def find_workspace(start):
    for candidate in (start, *start.parents):
        if (candidate / 'ops' / 'fleet_queue.py').is_file() and (candidate / 'work').is_dir():
            return candidate
    raise SystemExit(f'cannot find the GXB workspace (ops/fleet_queue.py) above {start}')


WORKSPACE = find_workspace(SCRIPT_DIRECTORY)
OPS_DIRECTORY = WORKSPACE / 'ops'
if str(OPS_DIRECTORY) not in sys.path:
    sys.path.insert(0, str(OPS_DIRECTORY))

import contract_index
import contract_manifest
import fleet_queue

WORKER_RULES = OPS_DIRECTORY / 'FLEET_RULES_WORKER.md'
MODEL_PROFILES = SCRIPT_DIRECTORY / 'opencode_models.json'
USAGE_LOG = WORKSPACE / 'tmp' / 'opencode_usage.jsonl'
CLOCK_URL = 'https://api.deepseek.com'
CLOCK_TIMEOUT_SECONDS = 5
PEAK_HOURS_UTC = ((1, 4), (6, 10))
PEAK_POLL_SECONDS = 120
LIMIT_POLL_SECONDS = 1200
CATALOGUE_MAX_AGE_DAYS = 7
GO_MODELS_URL = 'https://opencode.ai/inference/go/v1/models'
ZEN_MODELS_URL = 'https://opencode.ai/zen/v1/models'
CHARS_PER_TOKEN = 4
DEFAULT_TIMEOUT_SECONDS = 7200
DEFAULT_QUEUE_SLOTS = 2
DEFAULT_STEPS = 300
DEFAULT_CONTEXT_CAP = 250000
MAX_SLOTS = 10
DEFAULT_EFFORT = 'high'
TERMINAL_GRACE_SECONDS = 2
TERMINATION_GRACE_SECONDS = 5
TOOL_CALL_REASON = 'tool-calls'
EXIT_FAILURE = 1
EXIT_USAGE = 2
KEEP_PLUGINS = ['@upstash/context7-opencode']
TOOL_NAME_MAP = {'read': 'Read', 'write': 'Write', 'edit': 'Edit', 'patch': 'Patch', 'shell': 'Bash',
                 'grep': 'Grep', 'glob': 'Glob', 'webfetch': 'WebFetch', 'websearch': 'WebSearch'}
READ_CODE_RE = re.compile(r'tools\.read\(\s*\{[^}]*?(?:path|filePath)\s*:\s*["\']([^"\']+)["\']')

DEFAULT_ALIASES = {
    'flash': {'models': ['opencode-go/deepseek-v4.1-flash', 'opencode/deepseek-v4.1-flash-free',
                         'opencode/nemotron-3.5-super-vl-free'], 'effort': DEFAULT_EFFORT,
              'notes': 'owner-approved Go flash, then the same model free at 200k, then the SWE-bench free pick'},
    'flash-max': {'models': ['opencode-go/deepseek-v4.1-flash'], 'effort': 'max',
                  'notes': 'DeepSeek Flash at max effort (benchmark arm 3)'},
    'flash-free': {'models': ['opencode/deepseek-v4.1-flash-free'], 'effort': DEFAULT_EFFORT,
                   'notes': 'the approved Go model on the free Zen tier, 200k context'},
    'big-pickle': {'models': ['opencode/big-pickle'], 'notes': 'unnamed free model, heavily used, no effort levels'},
    'nemotron': {'models': ['opencode/nemotron-3.5-super-vl-free'], 'effort': DEFAULT_EFFORT,
                 'notes': 'NVIDIA reports SWE-bench Verified 71.1 in the OpenCode harness; 1M context'},
    'mimo': {'models': ['opencode/mimo-v2.6-flash-free'], 'notes': 'DeepSWE 67.9, no effort levels'},
    'beam-free': {'models': ['opencode/deepseek-v4.1-flash-free'], 'effort': DEFAULT_EFFORT,
                  'notes': 'legacy alias kept for old callers'},
}
DEFAULT_HANDSET = {
    'approved_go': ['deepseek-v4.1-flash'],
    'aliases': DEFAULT_ALIASES,
    'models': {
        'opencode-go/deepseek-v4.1-flash': {'compaction': 'auto-compact', 'context_cap': DEFAULT_CONTEXT_CAP,
                                            'auto_compact_input': 450000,
                                            'default_effort': DEFAULT_EFFORT,
                                            'notes': 'the one owner-approved Go model; default effort high'},
        'opencode-go/deepseek-v4-pro': {'compaction': 'auto-compact', 'notes': 'not owner-approved'},
        'openai/gpt-6.1-sol': {'compaction': 'never-compact', 'context_cap': 140000, 'notes': 'manual Codex/OpenCode sessions only'},
        'openai/gpt-6.1-luna': {'compaction': 'native-compact', 'notes': 'Luna arm of part B'},
    },
}


def opencode_bin():
    return os.environ.get('OPENCODE_BIN') or str(Path.home() / '.opencode' / 'bin' / 'opencode')


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc)


def real_time():
    """Peak hours are judged by the provider's Date header; the system clock may be forwarded for mode windows."""
    date_value = None
    try:
        request = urllib.request.Request(CLOCK_URL, method='HEAD', headers={'User-Agent': 'gxb-opencode-dispatch'})
        with urllib.request.urlopen(request, timeout=CLOCK_TIMEOUT_SECONDS) as response:
            date_value = response.headers.get('Date')
    except urllib.error.HTTPError as error:
        date_value = error.headers.get('Date') if error.headers else None
    except (urllib.error.URLError, OSError, ValueError):
        date_value = None
    if date_value:
        try:
            return email.utils.parsedate_to_datetime(date_value).astimezone(datetime.timezone.utc)
        except (TypeError, ValueError):
            pass
    print(f'WARNING: no Date header from {CLOCK_URL}; using the system clock, which may be forwarded', file=sys.stderr)
    return utc_now()


def in_peak(moment, windows=PEAK_HOURS_UTC):
    if moment is None or moment.weekday() >= 5:
        return False
    return any(start <= moment.hour < end for start, end in windows)


def is_peak(moment):
    return in_peak(moment)


def wait_for_peak(wanted, windows=PEAK_HOURS_UTC, clock=None, sleep=None):
    """Blocks until real time is inside (True) or outside (False) the windows; an unreadable clock keeps waiting."""
    clock = clock or real_time
    sleep = sleep or time.sleep
    while True:
        moment = clock()
        if moment is not None and in_peak(moment, windows) == wanted:
            return moment
        sleep(PEAK_POLL_SECONDS)


def default_document():
    return {'catalogue': {'generated': None, 'models': {}},
            'handset': json.loads(json.dumps(DEFAULT_HANDSET))}


def load_model_profiles(path=None):
    """The catalogue document: {'catalogue': {generated, models}, 'handset': {approved_go, aliases, models}}."""
    path = Path(path) if path is not None else MODEL_PROFILES
    try:
        document = json.loads(path.read_text(encoding='utf-8'))
    except (OSError, ValueError):
        return default_document()
    if not isinstance(document, dict):
        return default_document()
    if 'catalogue' in document or 'handset' in document:
        return normalise_document(document)
    return migrate_legacy_profiles(document)


def normalise_document(document):
    handset = json.loads(json.dumps(DEFAULT_HANDSET))
    for key, value in (document.get('handset') or {}).items():
        if key == 'aliases' and isinstance(value, dict):
            handset['aliases'].update(value)
        elif key == 'models' and isinstance(value, dict):
            for full_id, policy in value.items():
                handset['models'][full_id] = {**handset['models'].get(full_id, {}), **policy}
        else:
            handset[key] = value
    catalogue = document.get('catalogue') or {}
    return {'catalogue': {'generated': catalogue.get('generated'), 'models': catalogue.get('models') or {}},
            'handset': handset}


def migrate_legacy_profiles(document):
    """The pre-catalogue file was one flat alias map; keep its aliases and start a catalogue from the known fields."""
    handset = json.loads(json.dumps(DEFAULT_HANDSET))
    models = {}
    for alias, profile in document.items():
        if not isinstance(profile, dict) or not profile.get('model'):
            continue
        model = profile['model']
        handset['aliases'][alias] = {'models': [model], 'effort': profile.get('variant'),
                                     'notes': profile.get('notes') or ''}
        provider, _, identifier = model.partition('/')
        models.setdefault(model, {'provider': provider, 'id': identifier, 'effort': None,
                                  'context': profile.get('context_tokens'), 'input': None, 'output': None,
                                  'price': {'input': None, 'cache_read': None, 'cache_write': None, 'output': None},
                                  'multipliers': [], 'training': None, 'zdr': None, 'recommended_api': None,
                                  'free': bool(profile.get('free'))})
    return {'catalogue': {'generated': None, 'models': models}, 'handset': handset}


def write_model_profiles(document, path=None):
    path = Path(path) if path is not None else MODEL_PROFILES
    path.write_text(json.dumps(document, indent=1, sort_keys=True) + '\n', encoding='utf-8')


def catalogue_age_days(path=None):
    path = Path(path) if path is not None else MODEL_PROFILES
    try:
        age = utc_now().timestamp() - path.stat().st_mtime
    except OSError:
        return None
    return age / 86400


def warn_if_stale(path=None):
    age = catalogue_age_days(path)
    if age is None or age <= CATALOGUE_MAX_AGE_DAYS:
        return
    print(f'WARNING: {Path(path or MODEL_PROFILES).name} is {age:.1f} days old; run --refresh-models', file=sys.stderr)


def model_identity(full_id):
    provider, _, identifier = full_id.partition('/')
    return provider, identifier


def model_free(entry):
    if entry.get('free'):
        return True
    price = entry.get('price') or {}
    if price.get('input') is None and price.get('output') is None:
        return entry['id'].endswith('-free') or entry['id'] == 'big-pickle'
    return (price.get('input') or 0) == 0 and (price.get('output') or 0) == 0


def find_entry(document, full_id):
    return (document['catalogue']['models'] or {}).get(full_id)


def choice_from(document, full_id, effort, alias=None):
    provider, identifier = model_identity(full_id)
    entry = find_entry(document, full_id) or {}
    handset_model = (document['handset'].get('models') or {}).get(full_id) or {}
    identifier = entry.get('id') or identifier
    price = entry.get('price') or {'input': None, 'cache_read': None, 'cache_write': None, 'output': None}
    free = model_free(entry) if entry else (identifier.endswith('-free') or identifier == 'big-pickle')
    return {
        'alias': alias,
        'model': full_id,
        'provider': provider,
        'id': identifier,
        'effort': effort or None,
        'effort_levels': entry.get('effort') or [],
        'free': free,
        'peak': 'deepseek' if 'deepseek' in full_id.lower() else None,
        'context': entry.get('context'),
        'output': entry.get('output'),
        'price': price,
        'multipliers': entry.get('multipliers') or [],
        'training': entry.get('training'),
        'zdr': entry.get('zdr'),
        'recommended_api': entry.get('recommended_api'),
        'compaction': handset_model.get('compaction') or default_compaction(provider),
        'context_cap': handset_model.get('context_cap') or default_context_cap(entry.get('context')),
        'auto_compact_input': handset_model.get('auto_compact_input'),
        'approved': identifier in (document['handset'].get('approved_go') or []) if provider == 'opencode-go' else None,
        'notes': handset_model.get('notes') or '',
    }


def default_compaction(provider):
    if provider == 'opencode-go':
        return 'auto-compact'
    if provider == 'openai':
        return 'never-compact'
    return 'native-compact'


def default_context_cap(context):
    # Half the window leaves room for the next task; a 200k free model gets 100k.
    return min(DEFAULT_CONTEXT_CAP, context // 2) if context else DEFAULT_CONTEXT_CAP


def split_effort(specification):
    model, _, effort = specification.partition('#')
    return model, effort or None


def default_effort(document, full_id):
    policy = (document['handset'].get('models') or {}).get(full_id) or {}
    return policy.get('default_effort')


def resolve_chain(specification, document, effort=None):
    """(ordered model choices, problem). An alias names a chain; a raw provider/model[#effort] is a chain of one."""
    if '/' in specification:
        model, spec_effort = split_effort(specification)
        if effort and spec_effort and effort != spec_effort:
            return None, f'--effort {effort} conflicts with #{spec_effort} in {specification}'
        return [choice_from(document, model, effort or spec_effort or default_effort(document, model))], None
    alias = (document['handset'].get('aliases') or {}).get(specification)
    if not isinstance(alias, dict) or not alias.get('models'):
        return None, (f'unknown model alias: {specification}; use an alias from {MODEL_PROFILES.name} or a '
                      'provider/model[#effort] id')
    alias_effort = effort or alias.get('effort')
    chain = []
    for full_id in alias['models']:
        model, spec_effort = split_effort(full_id)
        chain.append(choice_from(document, model, alias_effort or spec_effort or default_effort(document, model),
                                 alias=specification))
    return chain, None


def resolve_model(specification, document, effort=None):
    """The first choice of a chain, for callers that only need the primary model."""
    chain, problem = resolve_chain(specification, document, effort)
    if problem:
        return None, problem
    first = chain[0]
    return {'alias': first['alias'], 'model': first['model'], 'variant': first['effort'], 'free': first['free'],
            'peak': first['peak'], 'context_tokens': first['context'], 'notes': first['notes'],
            'provider': first['provider'], 'id': first['id']}, None


def effort_problem(choice, effort):
    if not effort:
        return None
    levels = choice.get('effort_levels') or []
    if not levels:
        return f'{choice["model"]} has no effort levels; omit --effort or pick another model'
    if effort in levels:
        return None
    return f'{effort} is not an effort level of {choice["model"]}; valid levels: {", ".join(levels)}'


def choice_refusal(choice, document):
    """(error code, reason) for a model policy refusal, or (None, warning)."""
    if 'contributor' in choice['model'].lower():
        return 'MODEL_REFUSED', ('model id contains "contributor": these models train on prompts, so project source '
                                 'must never be sent')
    if choice['provider'] == 'opencode-go' and not choice['approved']:
        approved = ', '.join(document['handset'].get('approved_go') or [])
        return 'MODEL_REFUSED', f'{choice["model"]} is a Go model that is not owner-approved; approved: {approved}'
    if choice['provider'] == 'opencode' and not choice['free']:
        return 'MODEL_REFUSED', f'{choice["model"]} is a paid Zen model; only free Zen models run without owner approval'
    if choice['training'] or choice['zdr'] is False:
        return None, f'NOTE: {choice["model"]} training={choice["training"]} zdr={choice["zdr"]}'
    return None, None


def task_name(prompt):
    name = prompt.name
    for suffix in ('.prompt', '.fresh'):
        if name.endswith(suffix):
            name = name[:-len(suffix)]
    return name


def resolve_cwd(raw):
    path = Path(raw).expanduser().resolve()
    if not path.is_dir():
        return None, f'--cwd is not a directory: {path}'
    try:
        path.relative_to(WORKSPACE)
    except ValueError:
        return None, f'--cwd must be inside {WORKSPACE}: {path}'
    return path, None


def iter_events(events_text):
    for line in events_text.splitlines():
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            continue
        if isinstance(event, dict):
            yield event


def final_text(events):
    """The last assistant message that has text parts, joined; intermediate narration is ignored."""
    messages, order = {}, []
    for event in iter_events(events):
        part = event.get('part') or {}
        if part.get('type') != 'text' or not part.get('text'):
            continue
        key = part.get('messageID') or f'line-{len(order)}'
        if key not in messages:
            messages[key] = []
            order.append(key)
        messages[key].append(part['text'])
    if not order:
        return ''
    return '\n'.join(messages[order[-1]]).strip()


def is_terminal_event(line):
    try:
        event = json.loads(line)
    except json.JSONDecodeError:
        return False
    part = event.get('part') or {}
    if event.get('type') != 'step_finish' and part.get('type') != 'step-finish':
        return False
    return part.get('reason') != TOOL_CALL_REASON


def error_event(events):
    for event in iter_events(events):
        if event.get('type') == 'error':
            return event.get('error') or {}
    return None


def error_class(error, stderr=''):
    lowered = (json.dumps(error or {}) + ' ' + (stderr or '')).lower()
    if any(word in lowered for word in ('usage limit', 'usage window', 'quota', 'rate limit', 'rate_limit',
                                        'too many requests', ' 429', '"429"')):
        return 'usage'
    if any(word in lowered for word in ('no-route', 'not found', 'unavailable', 'unknown model', 'unknown provider')):
        return 'unavailable'
    return 'provider'


def write_error(out, name, code, message, **details):
    payload = {'error_code': code, 'error_msg': message, 'name': name, 'at': utc_now().isoformat(timespec='seconds')}
    payload.update(details)
    (out / f'{name}.error.json').write_text(json.dumps(payload, indent=2, ensure_ascii=False) + '\n')


def write_pid(out, name, pid):
    (out / f'{name}.pid').write_text(f'{pid}\n')


def process_alive(pid):
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    return True


def usage_from_events(events_text, choice, started, exit_code, moment=None):
    steps = tool_calls = invalid_tool_calls = 0
    codemode_calls = plain_tool_calls = 0
    totals = {'input': 0, 'output': 0, 'reasoning': 0, 'cache_read': 0, 'cache_write': 0}
    provider_cost = 0.0
    generation_ms = 0
    step_started = None
    first_step_start = first_content = None
    context = 0
    for event in iter_events(events_text):
        kind = event.get('type')
        part = event.get('part') or {}
        stamp = event.get('timestamp')
        if kind == 'step_start':
            step_started = stamp
            if first_step_start is None:
                first_step_start = stamp
            continue
        if kind == 'tool_use':
            tool_calls += 1
            if part.get('tool') == 'execute':
                codemode_calls += 1
            else:
                plain_tool_calls += 1
            if (part.get('state') or {}).get('status') == 'error':
                invalid_tool_calls += 1
            if first_content is None:
                first_content = stamp
            continue
        if kind == 'text':
            if first_content is None:
                first_content = stamp
            continue
        if kind != 'step_finish':
            continue
        steps += 1
        tokens = part.get('tokens') or {}
        cache = tokens.get('cache') or {}
        totals['input'] += int(tokens.get('input') or 0)
        totals['output'] += int(tokens.get('output') or 0)
        totals['reasoning'] += int(tokens.get('reasoning') or 0)
        totals['cache_read'] += int(cache.get('read') or 0)
        totals['cache_write'] += int(cache.get('write') or 0)
        context = int(tokens.get('input') or 0) + int(cache.get('read') or 0) + int(cache.get('write') or 0)
        provider_cost += float(part.get('cost') or 0)
        if step_started is not None and stamp is not None:
            generation_ms += max(0, int(stamp) - int(step_started))
        step_started = None
    denominator = totals['cache_read'] + totals['input']
    cache_hit_ratio = round(totals['cache_read'] / denominator, 4) if denominator else 0.0
    generation_seconds = generation_ms / 1000 if generation_ms else 0.0
    output_tokens = totals['output'] + totals['reasoning']
    tokens_per_second = round(output_tokens / generation_seconds, 2) if generation_seconds else 0.0
    time_to_first_token = int(first_content) - int(first_step_start) if first_content and first_step_start else None
    return {'model': choice['model'], 'provider': choice['provider'], 'effort': choice['effort'],
            'variant': choice['effort'], 'free': choice['free'], 'steps': steps, 'tool_calls': tool_calls,
            'invalid_tool_calls': invalid_tool_calls, 'codemode': codemode_calls > 0,
            'codemode_observed': tool_calls > 0, 'codemode_calls': codemode_calls,
            'plain_tool_calls': plain_tool_calls,
            'input': totals['input'], 'output': totals['output'], 'reasoning': totals['reasoning'],
            'cache_read': totals['cache_read'], 'cache_write': totals['cache_write'],
            'cache_hit_ratio': cache_hit_ratio, 'context': context, 'cost': round(provider_cost, 6),
            'list_cost': list_cost(choice, totals, moment), 'seconds': round(time.monotonic() - started, 3),
            'generation_seconds': round(generation_seconds, 3), 'time_to_first_token_ms': time_to_first_token,
            'output_tokens_per_second': tokens_per_second, 'exit': exit_code}


def parse_windows(windows):
    parsed = []
    for window in windows:
        try:
            start, end = window
            parsed.append((int(str(start).split(':')[0]), int(str(end).split(':')[0])))
        except (TypeError, ValueError):
            continue
    return parsed


def peak_windows(choice):
    windows = []
    for multiplier in choice.get('multipliers') or []:
        windows += parse_windows(multiplier.get('windows') or [])
    return tuple(windows) or PEAK_HOURS_UTC


def peak_multiplier(choice, moment):
    if moment is None:
        moment = utc_now()
    weekday = ('mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun')[moment.weekday()]
    for multiplier in choice.get('multipliers') or []:
        days = multiplier.get('days') or []
        if days and weekday not in days:
            continue
        windows = parse_windows(multiplier.get('windows') or [])
        if windows and not in_peak(moment, windows):
            continue
        return float(multiplier.get('factor') or 1)
    return 1.0


def list_cost(choice, totals, moment=None):
    price = choice.get('price') or {}
    if choice.get('free') or all(price.get(key) is None for key in ('input', 'cache_read', 'cache_write', 'output')):
        return 0.0
    multiplier = peak_multiplier(choice, moment)
    amount = (totals['input'] * (price.get('input') or 0)
              + totals['cache_read'] * (price.get('cache_read') or 0)
              + totals['cache_write'] * (price.get('cache_write') or 0)
              + totals['output'] * (price.get('output') or 0))
    return round(amount / 1_000_000 * multiplier, 6)


def usage_summary(usage):
    return (f'steps={usage["steps"]} tool_calls={usage["tool_calls"]} input={usage["input"]} '
            f'output={usage["output"]} reasoning={usage["reasoning"]} cache_read={usage["cache_read"]} '
            f'cache_write={usage["cache_write"]} cache_hit_ratio={usage["cache_hit_ratio"]} '
            f'cost={usage["cost"]} list_cost={usage.get("list_cost", 0)} seconds={usage["seconds"]} exit={usage["exit"]}')


def write_usage(out, name, usage):
    (out / f'{name}.usage.json').write_text(json.dumps(usage, indent=2) + '\n', encoding='utf-8')


def append_usage_log(usage, prompt, label):
    row = dict(usage)
    row['utc'] = utc_now().isoformat(timespec='seconds')
    row['prompt'] = str(prompt)
    row['label'] = label
    USAGE_LOG.parent.mkdir(parents=True, exist_ok=True)
    with USAGE_LOG.open('a', encoding='utf-8') as log:
        fcntl.flock(log, fcntl.LOCK_EX)
        try:
            log.write(json.dumps(row, ensure_ascii=False) + '\n')
            log.flush()
        finally:
            fcntl.flock(log, fcntl.LOCK_UN)


def report_status(out, name):
    error_path = out / f'{name}.error.json'
    result_path = out / f'{name}.result.md'
    finished = []
    if error_path.is_file():
        try:
            code = json.loads(error_path.read_text()).get('error_code', 'UNKNOWN')
        except (OSError, ValueError):
            code = 'UNKNOWN'
        finished.append((error_path.stat().st_mtime, 'failed', code))
    if result_path.is_file():
        finished.append((result_path.stat().st_mtime, 'done', None))
    if finished:
        _, state, code = max(finished, key=lambda item: item[0])
        print(f'{name}: {state}' + (f' ({code})' if code else ''))
    else:
        pid_path = out / f'{name}.pid'
        if not pid_path.is_file():
            print(f'{name}: unknown (no pid, result or error in {out})')
            return 1
        try:
            pid = int(pid_path.read_text().strip())
        except (OSError, ValueError):
            pid = None
        if pid is not None and process_alive(pid):
            print(f'{name}: running (pid {pid})')
        else:
            print(f'{name}: failed (process is gone and no result or error was written)')
    usage_path = out / f'{name}.usage.json'
    if usage_path.is_file():
        try:
            print(f'  usage: {usage_summary(json.loads(usage_path.read_text()))}')
        except (OSError, ValueError):
            pass
    return 0


def terminate_process_group(process, signal_number):
    try:
        os.killpg(process.pid, signal_number)
    except ProcessLookupError:
        pass


def wait_for_exit(process):
    try:
        process.wait(timeout=TERMINATION_GRACE_SECONDS)
        return
    except subprocess.TimeoutExpired:
        pass
    terminate_process_group(process, signal.SIGKILL)
    try:
        process.wait(timeout=TERMINATION_GRACE_SECONDS)
    except subprocess.TimeoutExpired:
        pass


def stop_process(process):
    """SIGTERM, then SIGKILL, for a run whose session already finished."""
    if process.poll() is not None:
        return
    terminate_process_group(process, signal.SIGTERM)
    try:
        process.wait(timeout=TERMINATION_GRACE_SECONDS)
        return
    except subprocess.TimeoutExpired:
        pass
    terminate_process_group(process, signal.SIGKILL)
    wait_for_exit(process)


def stream_events(process, events_path, timeout):
    """Read stdout line by line into the queue and the events file; stop at timeout or after the terminal step."""
    lines = queue.Queue()
    stderr_parts = []

    def pump_stdout():
        try:
            with open(events_path, 'w', encoding='utf-8') as events_file:
                for line in process.stdout:
                    events_file.write(line)
                    events_file.flush()
                    lines.put(line)
        finally:
            lines.put(None)

    def pump_stderr():
        for line in process.stderr:
            stderr_parts.append(line)

    stdout_thread = threading.Thread(target=pump_stdout, daemon=True)
    stderr_thread = threading.Thread(target=pump_stderr, daemon=True)
    stdout_thread.start()
    stderr_thread.start()

    started = time.monotonic()
    terminal = False
    grace_deadline = None
    timed_out = False
    while True:
        now = time.monotonic()
        if terminal:
            wait = grace_deadline - now
            if wait <= 0:
                break
        else:
            wait = started + timeout - now
            if wait <= 0:
                timed_out = True
                break
        try:
            line = lines.get(timeout=min(wait, 0.5))
        except queue.Empty:
            if terminal and process.poll() is not None:
                break
            continue
        if line is None:
            break
        if not terminal and is_terminal_event(line):
            terminal = True
            grace_deadline = time.monotonic() + TERMINAL_GRACE_SECONDS
    return {'timed_out': timed_out, 'terminal': terminal, 'stdout_thread': stdout_thread,
            'stderr_thread': stderr_thread, 'stderr': stderr_parts}


PROTECTED_PATHS = ('test_harness', 'preserve', 'runtime/state', 'player_db.json', 'player.json', 'accounts.txt',
                   'operator_password', '/etc/cloudflared', '.local/share/opencode/auth.json')


def protected_path_permissions():
    """Workers never read these (RULES.md); enforced by OpenCode so a prompt that forgets the rule is still safe."""
    path_rules = {'*': 'allow'}
    shell_rules = {'*': 'allow'}
    for name in PROTECTED_PATHS:
        for prefix in ('', '**/', f'{WORKSPACE}/', f'{Path.home()}/'):
            path_rules[f'{prefix}{name}'] = 'deny'
            path_rules[f'{prefix}{name}/**'] = 'deny'
        shell_rules[f'*{name}*'] = 'deny'
    return {'read': path_rules, 'edit': path_rules, 'external_directory': path_rules, 'bash': shell_rules}


def run_config(cwd, state_directory, choice, steps):
    """The per-run project config and the private config directory that drops the owner's global plugins."""
    settings = {
        '$schema': 'https://opencode.ai/config.json',
        'model': f'{choice["model"]}#{choice["effort"]}' if choice.get('effort') else choice['model'],
        'compaction': {'auto': choice.get('compaction') != 'never-compact'},
        'experimental': {'full_codemode': True},
        'agents': {'build': {'steps': steps}},
        'permission': protected_path_permissions(),
    }
    if choice.get('auto_compact_input'):
        # OpenCode auto-compacts near limit.input; set high for DeepSeek, whose mid-task compaction loses details.
        settings['providers'] = {choice['provider']: {'models': {choice['id']: {'limit': {'input': choice['auto_compact_input']}}}}}
    project_config = cwd / '.opencode' / 'opencode.json'
    project_config.parent.mkdir(parents=True, exist_ok=True)
    project_config.write_text(json.dumps(settings, indent=1) + '\n', encoding='utf-8')
    exclude_path(cwd, '.opencode/')
    private_directory = state_directory / 'opencode-config'
    private_directory.mkdir(parents=True, exist_ok=True)
    private_settings = dict(settings)
    private_settings['plugins'] = list(KEEP_PLUGINS)
    (private_directory / 'opencode.json').write_text(json.dumps(private_settings, indent=1) + '\n', encoding='utf-8')
    return private_directory


def exclude_path(cwd, pattern):
    try:
        common = subprocess.run(['git', '-C', str(cwd), 'rev-parse', '--git-common-dir'], capture_output=True, text=True)
    except OSError:
        return
    if common.returncode != 0:
        return
    exclude = Path(common.stdout.strip())
    exclude = exclude if exclude.is_absolute() else cwd / exclude
    exclude = exclude / 'info' / 'exclude'
    if not exclude.is_file():
        return
    lines = exclude.read_text(encoding='utf-8').splitlines()
    if pattern in lines:
        return
    exclude.write_text('\n'.join([*lines, pattern]) + '\n', encoding='utf-8')


SYSTEM_MAP_CACHE = {}


def system_map_problem(tree):
    tree = Path(tree).resolve()
    if tree in SYSTEM_MAP_CACHE:
        return SYSTEM_MAP_CACHE[tree]
    if not (tree / 'docs' / 'architecture' / 'system_map').is_dir():
        SYSTEM_MAP_CACHE[tree] = f'{tree} has no docs/architecture/system_map; the rules tell the worker to read one'
        return SYSTEM_MAP_CACHE[tree]
    tool = tree / 'tools' / 'system_map.py'
    if not tool.is_file():
        return None
    try:
        completed = subprocess.run([str(WORKSPACE / '.toolchain/bin/python3'), '-B', str(tool), '--check'], cwd=tree,
                                   capture_output=True, text=True, timeout=240)
    except (OSError, subprocess.TimeoutExpired) as error:
        SYSTEM_MAP_CACHE[tree] = f'system map check did not run: {error}'
        return SYSTEM_MAP_CACHE[tree]
    SYSTEM_MAP_CACHE[tree] = None if completed.returncode == 0 else (
        f'system map is stale: {(completed.stdout or completed.stderr).strip()[-400:]}')
    return SYSTEM_MAP_CACHE[tree]


def refresh_contract_index():
    """The worker's grep index is regenerated before every task, as fleet_queue does."""
    try:
        contract_index.write()
    except (OSError, ValueError, KeyError, SystemExit) as error:
        print(f'WARNING contract index not refreshed: {error}', file=sys.stderr)


def message_body(prompt_path, manifest):
    body = prompt_path.read_text(encoding='utf-8')
    if manifest and manifest.get('systems'):
        return contract_manifest.render_manifest(manifest) + '\n' + body
    return body


def prepare_manifest(prompt_path, strict):
    """(manifest, refusal, warning). Queue tasks fail closed without a Contract-Systems header; one-shot prompts warn."""
    body = prompt_path.read_text(encoding='utf-8')
    systems, _, _ = contract_manifest.task_header(body)
    if systems is None:
        if strict:
            return None, {'ok': False, 'error_code': 'CONTRACT_HEADER_MISSING',
                          'error_msg': 'the prompt needs a Contract-Systems: <system>, ... or '
                                       'Contract-Systems: none - <why> line'}, None
        return None, None, 'WARNING: no Contract-Systems header; no contract manifest or compliance check'
    manifest, refusal = fleet_queue.contract_manifest_for(prompt_path)
    if refusal:
        return None, refusal, None
    tree = Path(manifest['tree'])
    if not tree.is_dir():
        return None, {'ok': False, 'error_code': 'CONTRACT_TREE_MISSING',
                      'error_msg': f'the manifest tree does not exist: {tree}'}, None
    return manifest, None, None


def write_transcript(path, events_text, cwd, append=False):
    """OpenCode events in cc-fleet's transcript shape, so contract_manifest sees which tools ran and what they opened."""
    records = []
    for event in iter_events(events_text):
        if event.get('type') != 'tool_use':
            continue
        part = event.get('part') or {}
        state = part.get('state') or {}
        calls = ((state.get('metadata') or {}).get('metadata') or {}).get('toolCalls') or []
        if not calls and part.get('tool') == 'execute':
            code = (state.get('input') or {}).get('code') or ''
            calls = [{'tool': 'read', 'input': {'path': found}} for found in READ_CODE_RE.findall(code)]
        if not calls:
            calls = [{'tool': part.get('tool'), 'input': state.get('input') or {}}]
        for call in calls:
            name = TOOL_NAME_MAP.get(call.get('tool'), call.get('tool'))
            payload = dict(call.get('input') or {})
            if name == 'Read' and 'file_path' not in payload:
                found = payload.get('path') or payload.get('filePath')
                if found:
                    payload['file_path'] = found if Path(found).is_absolute() else str((cwd / found).resolve())
            records.append({'type': 'assistant', 'message': {'content': [
                {'type': 'tool_use', 'name': name, 'input': payload}]}})
    with path.open('a' if append else 'w', encoding='utf-8') as handle:
        for record in records:
            handle.write(json.dumps(record, ensure_ascii=False) + '\n')


def compact_session(session_id, cwd):
    try:
        completed = subprocess.run([opencode_bin(), 'api', 'post', f'/api/session/{session_id}/compact',
                                    '--data', '{}'], cwd=cwd, capture_output=True, text=True, timeout=120)
    except (OSError, subprocess.TimeoutExpired):
        return False
    return completed.returncode == 0


def session_compactions(session_id, cwd):
    try:
        completed = subprocess.run([opencode_bin(), 'api', 'get',
                                    f'/api/session/{session_id}/message?type=compaction&limit=200&order=asc'],
                                   cwd=cwd, capture_output=True, text=True, timeout=120)
        if completed.returncode != 0:
            return None
        messages = json.loads(completed.stdout).get('data') or []
        return sum(1 for message in messages if message.get('status') != 'failed')
    except (OSError, subprocess.TimeoutExpired, ValueError):
        return None


def run_prompt_once(prompt_path, name, choice, cwd, label, timeout, out, state_directory, steps, read_only, session):
    """One OpenCode process; (outcome dict). Writes events, transcript and error files under the task name."""
    private_directory = run_config(cwd, state_directory, choice, steps)
    model_argument = choice['model']
    if choice.get('effort'):
        model_argument += '#' + choice['effort']
    command = [opencode_bin(), 'run', '--model', model_argument, '--format', 'json', '--archived', '--standalone',
               '--title', label, '--auto']
    if read_only:
        command += ['--agent', 'plan']
    if session:
        command += ['--session', session]
    command.append(prompt_path.read_text(encoding='utf-8'))
    started = time.monotonic()
    # OpenCode takes its project directory from PWD, not the process cwd.
    environment = {**os.environ, 'OPENCODE_CONFIG_DIR': str(private_directory), 'PWD': str(cwd)}
    try:
        process = subprocess.Popen(command, cwd=str(cwd), stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, text=True, bufsize=1, start_new_session=True,
                                   env=environment)
    except OSError as error:
        write_error(out, name, 'EXIT_NONZERO', f'could not start {opencode_bin()}: {error}', returncode=None)
        return {'ok': False, 'error_code': 'EXIT_NONZERO', 'error_class': 'provider', 'session_id': None,
                'events': '', 'stderr': str(error), 'usage': None, 'answer': ''}

    events_path = out / f'{name}.events.jsonl'
    stream = stream_events(process, events_path, timeout)
    if stream['timed_out']:
        terminate_process_group(process, signal.SIGKILL)
        wait_for_exit(process)
    else:
        stop_process(process)
    stream['stdout_thread'].join(TERMINATION_GRACE_SECONDS + 1)
    stream['stderr_thread'].join(TERMINATION_GRACE_SECONDS + 1)
    events_text = events_path.read_text(encoding='utf-8', errors='replace') if events_path.is_file() else ''
    stderr = ''.join(stream['stderr'])
    session_id = next((event.get('sessionID') for event in iter_events(events_text) if event.get('sessionID')), None)
    write_transcript(out / f'{name}.transcript.jsonl', events_text, cwd)

    failure = error_event(events_text)
    exit_code = 0
    outcome = {'ok': True, 'error_code': None, 'error_class': None, 'session_id': session_id, 'events': events_text,
               'answer': '', 'stderr': stderr}
    if stream['timed_out']:
        write_error(out, name, 'TIMEOUT', f'killed the process group after {timeout}s', timeout_seconds=timeout,
                    session_id=session_id)
        print(f'{name}: TIMEOUT after {timeout}s', file=sys.stderr)
        exit_code = EXIT_FAILURE
        outcome.update(ok=False, error_code='TIMEOUT', error_class='timeout')
    elif failure is not None:
        code = str(failure.get('type') or 'PROVIDER_ERROR')
        write_error(out, name, 'EXIT_NONZERO', str(failure.get('message') or code), provider_error=code,
                    returncode=process.returncode, session_id=session_id, stderr=stderr[-4000:])
        print(f'{name}: provider error {code}', file=sys.stderr)
        exit_code = EXIT_FAILURE
        outcome.update(ok=False, error_code='EXIT_NONZERO', error_class=error_class(failure, stderr))
    elif not stream['terminal'] and process.returncode != 0:
        write_error(out, name, 'EXIT_NONZERO', f'opencode exited {process.returncode}',
                    returncode=process.returncode, session_id=session_id, stderr=stderr[-4000:])
        print(f'{name}: opencode exited {process.returncode}', file=sys.stderr)
        exit_code = EXIT_FAILURE
        outcome.update(ok=False, error_code='EXIT_NONZERO', error_class=error_class(None, stderr))
    else:
        text = final_text(events_text)
        if not text:
            write_error(out, name, 'NO_RESULT', 'opencode produced no assistant text', session_id=session_id,
                        stderr=stderr[-4000:])
            print(f'{name}: no assistant text', file=sys.stderr)
            exit_code = EXIT_FAILURE
            outcome.update(ok=False, error_code='NO_RESULT', error_class='no-result')
        else:
            outcome['answer'] = text

    usage = usage_from_events(events_text, choice, started, exit_code)
    usage['session_id'] = session_id
    if usage['tool_calls'] and not usage['codemode']:
        print(f'{name}: WARNING code mode was not used: every tool call was a direct tool, not execute',
              file=sys.stderr)
    write_usage(out, name, usage)
    outcome['usage'] = usage
    return outcome


def fits_context(choice, message_bytes):
    context = choice.get('context')
    if not context:
        return True
    return (message_bytes / CHARS_PER_TOKEN) * 2 <= context


def peak_blocked(choice, moment=None):
    return in_peak(moment or real_time(), peak_windows(choice))


def merge_usage(first, second):
    if not first:
        return second
    if not second:
        return first
    merged = dict(first)
    for key in ('steps', 'tool_calls', 'invalid_tool_calls', 'codemode_calls', 'plain_tool_calls', 'input', 'output',
                'reasoning', 'cache_read', 'cache_write', 'cost', 'list_cost', 'seconds', 'generation_seconds'):
        merged[key] = round((first.get(key) or 0) + (second.get(key) or 0), 6)
    denominator = merged['cache_read'] + merged['input']
    merged['cache_hit_ratio'] = round(merged['cache_read'] / denominator, 4) if denominator else 0.0
    merged['context'] = second.get('context') or first.get('context')
    merged['output_tokens_per_second'] = (round((merged['output'] + merged['reasoning'])
                                                / merged['generation_seconds'], 2)
                                          if merged['generation_seconds'] else 0.0)
    merged['codemode'] = bool(first.get('codemode') or second.get('codemode'))
    return merged


def run_prompt(prompt_path, name, chain, cwd, label, arguments, out, state_directory, session, fresh):
    """One dispatch along the chain; (outcome). Writes the result, usage and error files."""
    fallbacks = []
    last_failure = None
    waited_peak = False
    for position, choice in enumerate(chain):
        code, notice = choice_refusal(choice, arguments.document)
        if notice:
            print(notice, file=sys.stderr)
        if code:
            fallbacks.append(f'{choice["model"]}: {notice}')
            print(f'{name}: {choice["model"]} refused: {notice}', file=sys.stderr)
            continue
        problem = effort_problem(choice, choice.get('effort'))
        if problem:
            fallbacks.append(f'{choice["model"]}: {problem}')
            print(f'{name}: {problem}', file=sys.stderr)
            continue
        if not fits_context(choice, prompt_path.stat().st_size):
            fallbacks.append(f'{choice["model"]}: prompt exceeds 50% of its {choice["context"]}-token context')
            print(f'{name}: {choice["model"]} skipped: prompt too large for its context', file=sys.stderr)
            continue
        if choice['peak'] and not arguments.ignore_peak and peak_blocked(choice):
            if any(later['peak'] is None for later in chain[position + 1:]):
                fallbacks.append(f'{choice["model"]}: DeepSeek peak hours')
                print(f'{name}: {choice["model"]} refused: DeepSeek peak hours, trying the next model', file=sys.stderr)
                continue
            if not arguments.patient:
                fallbacks.append(f'{choice["model"]}: DeepSeek peak hours')
                print(f'{name}: {choice["model"]} refused: DeepSeek peak hours', file=sys.stderr)
                continue
            if not waited_peak:
                print(f'{name}: DeepSeek peak hours; waiting for off-peak', file=sys.stderr)
                wait_for_peak(False, peak_windows(choice))
                waited_peak = True
                continue
        attempt = 0
        while True:
            pool = 'go' if choice['provider'] == 'opencode-go' else 'free'
            with fleet_queue.acquire_worker_slot(pool, arguments.slots):
                outcome = run_prompt_once(prompt_path, name, choice, cwd, label, arguments.timeout, out,
                                          state_directory, arguments.steps, arguments.read_only, session)
            if outcome['ok']:
                outcome.update(choice=choice, position=position, fallbacks=fallbacks, fresh=fresh,
                               compacted_before=arguments.compacted_before, pool=pool)
                write_result(name, outcome, out)
                return outcome
            if outcome['error_class'] == 'timeout':
                outcome.update(choice=choice, position=position, fallbacks=fallbacks, fresh=fresh, pool=pool)
                return outcome
            if attempt == 0 and outcome['error_class'] == 'usage':
                print(f'{name}: usage window spent; retrying {choice["model"]} in {LIMIT_POLL_SECONDS}s',
                      file=sys.stderr)
                time.sleep(LIMIT_POLL_SECONDS)
                attempt += 1
                continue
            if attempt == 0 and outcome['error_class'] == 'provider':
                print(f'{name}: provider error; retrying {choice["model"]} once', file=sys.stderr)
                attempt += 1
                continue
            fallbacks.append(f'{choice["model"]}: {outcome["error_code"]} ({outcome["error_class"]})')
            outcome.update(choice=choice, position=position, fallbacks=fallbacks[:], fresh=fresh, pool=pool)
            last_failure = outcome
            break
        print(f'{name}: {choice["model"]} failed; trying the next model', file=sys.stderr)
    if last_failure is not None:
        last_failure['fallbacks'] = fallbacks
        return last_failure
    write_error(out, name, 'MODEL_REFUSED', 'every model in the chain was refused or failed', model_chain=[
        choice['model'] for choice in chain], fallbacks=fallbacks)
    return {'ok': False, 'error_code': 'MODEL_REFUSED', 'error_class': 'refused', 'session_id': None, 'events': '',
            'answer': '', 'stderr': '', 'usage': None, 'choice': chain[0], 'position': 0, 'fallbacks': fallbacks,
            'fresh': fresh, 'pool': 'go' if chain[0]['provider'] == 'opencode-go' else 'free'}


def write_result(name, outcome, out):
    (out / f'{name}.result.md').write_text(outcome['answer'] + '\n', encoding='utf-8')
    usage = outcome.get('usage') or {}
    usage['model_used'] = outcome['choice']['model']
    usage['fallback_position'] = outcome['position']
    usage['fallbacks'] = outcome['fallbacks']
    usage['fresh'] = outcome['fresh']
    usage['session_id'] = outcome.get('session_id')
    write_usage(out, name, usage)
    print(f'{name}: done ({len(outcome["answer"])} chars) model={outcome["choice"]["model"]}')
    print(f'{name}: {usage_summary(usage)}')


def answer_with_follow_up(outcome, message, arguments, cwd, out, state_directory, name):
    """One corrective or preflight follow-up in the same session; the answer and usage are merged into the outcome."""
    follow_path = out / f'{name}.followup.prompt'
    follow_path.write_text(message, encoding='utf-8')
    follow = run_prompt_once(follow_path, name, outcome['choice'], cwd, name + '-followup', arguments.timeout,
                             out, state_directory, arguments.steps, arguments.read_only, outcome['session_id'])
    write_transcript(out / f'{name}.transcript.jsonl', follow.get('events') or '', cwd, append=True)
    if follow.get('usage'):
        append_usage_log(follow['usage'], follow_path, name + '-followup')
    if not follow.get('ok'):
        return follow
    outcome['answer'] += '\n\n' + follow['answer']
    outcome['session_id'] = follow.get('session_id') or outcome['session_id']
    outcome['usage'] = merge_usage(outcome.get('usage'), follow.get('usage'))
    return follow


def enforce_contracts(prompt_path, manifest, outcome, arguments, cwd, out, state_directory, name):
    """Checks the compliance section; one corrective follow-up in the same session. Returns (status, problems)."""
    transcript = out / f'{name}.transcript.jsonl'
    problems = contract_manifest.verify(manifest, outcome['answer'], transcript)
    if problems:
        follow = answer_with_follow_up(
            outcome,
            fleet_queue.RESUMED_TASK_HEADER + (
                'The contract compliance check failed:\n- ' + '\n- '.join(problems[:60]) + '\n\nOpen every contract '
                'document you mark APPLIED or CONFLICT with the Read tool, fix your work if a contract requires it, and '
                f'reply with the complete corrected {contract_manifest.COMPLIANCE_HEADING} section covering every '
                'manifest row.'),
            arguments, cwd, out, state_directory, name)
        if follow.get('ok'):
            problems = contract_manifest.verify(manifest, outcome['answer'], transcript)
        else:
            problems = problems + [f'the corrective follow-up failed: {follow.get("error_code")}']
    status = contract_manifest.outcome(manifest, outcome['answer'], problems)
    return status, problems or contract_manifest.conflict_rows(outcome['answer'])


def enforce_preflight(prompt_path, manifest, outcome, arguments, cwd, out, state_directory, name):
    """Runs the prompt's Post-Check; RED gets one follow-up and a second run. Returns the verdict or None."""
    check = fleet_queue.post_check(prompt_path)
    if check is None:
        return None
    tree = Path(manifest['tree'])
    log_path = prompt_path.with_name(name + '.preflight.log')
    verdict, lines = fleet_queue.run_preflight(tree, *check, log_path)
    if verdict != 'GREEN':
        follow = answer_with_follow_up(
            outcome,
            fleet_queue.RESUMED_TASK_HEADER + (
                f'The queue ran the preflight on your branch ({log_path}); it ended {verdict}:\n' + '\n'.join(lines) +
                '\n\nFix what your branch broke, commit, and reply with what you changed. Do not start the preflight '
                'yourself; the queue runs it again after your reply.'),
            arguments, cwd, out, state_directory, name)
        if follow.get('ok'):
            verdict, lines = fleet_queue.run_preflight(tree, *check, log_path.with_name(name + '.preflight2.log'))
    outcome['answer'] += f'\n\n## Queue preflight\n{verdict}\n' + chr(96) * 3 + '\n' + '\n'.join(lines) + '\n' + chr(96) * 3 + '\n'
    return verdict


def tree_head(tree):
    try:
        return contract_manifest.tree_head(tree)
    except (OSError, subprocess.SubprocessError):
        return ''


def write_task_error(prompt_path, outcome):
    record = {'error_code': outcome.get('error_code'), 'error_class': outcome.get('error_class'),
              'fallbacks': outcome.get('fallbacks'), 'session_id': outcome.get('session_id')}
    prompt_path.with_name(task_name(prompt_path) + '.error.json').write_text(json.dumps(record, indent=1) + '\n')


def record_failed_task(prompt_path, outcome, cwd, start_head, state, state_file):
    end_head = tree_head(cwd)
    commits = []
    if start_head and end_head and start_head != end_head:
        commits = subprocess.run(['git', '-C', str(cwd), 'log', '--format=%h %s', f'{start_head}..{end_head}'],
                                 capture_output=True, text=True).stdout.splitlines()
    dirty = subprocess.run(['git', '-C', str(cwd), 'status', '--porcelain', '--untracked-files=normal'],
                           capture_output=True, text=True).stdout.splitlines() if start_head else []
    record = {'error_code': outcome.get('error_code'), 'error_class': outcome.get('error_class'),
              'fallbacks': outcome.get('fallbacks'), 'session_id': outcome.get('session_id'), 'commits': commits,
              'uncommitted': dirty[:50]}
    prompt_path.with_name(task_name(prompt_path) + '.error.json').write_text(json.dumps(record, indent=1) + '\n')
    if outcome.get('session_id'):
        save_state(state_file, {**state, 'session_id': outcome['session_id'],
                                'model': outcome['choice']['model'], 'effort': outcome['choice']['effort'],
                                'tree': str(cwd), 'context': 0, 'compactions': 0})
    print(f'{task_name(prompt_path)} failed: {outcome.get("error_code")}; session '
          f'{outcome.get("session_id") or "not found"}; {len(commits)} commits, {len(dirty)} uncommitted files',
          flush=True)


def save_state(path, state):
    path.write_text(json.dumps(state) + '\n', encoding='utf-8')


def read_state(path):
    try:
        return json.loads(path.read_text(encoding='utf-8'))
    except (OSError, ValueError):
        return {}


def queue_prompts(queue_directory):
    return [prompt for prompt in sorted(queue_directory.glob('*.prompt'))
            if not (queue_directory / f'{task_name(prompt)}.result.md').exists()]


def run_queue(queue_directory, chain, cwd, arguments):
    prompts = queue_prompts(queue_directory)
    if not prompts:
        print(f'{queue_directory}: nothing to run (every *.prompt already has a .result.md)')
        return 0
    print(f'{queue_directory}: {len(prompts)} prompt(s), {arguments.slots} slot(s), chain '
          f'{" -> ".join(choice["model"] for choice in chain)}')
    state_file = queue_directory / 'session.json'
    state = read_state(state_file)
    failures = 0
    with (queue_directory / 'queue.log').open('a', encoding='utf-8') as log:
        for prompt in prompts:
            fresh = fresh_task(prompt, state, cwd, arguments, chain)
            if fresh:
                state = {}
            before = session_compactions(state['session_id'], cwd) if state.get('session_id') else 0
            if not fresh and should_compact(state, arguments, chain):
                if compact_session(state['session_id'], cwd):
                    print(f'{task_name(prompt)}: compacting the session before this task '
                          f'(context {state.get("context")} > {context_cap(chain, arguments)})')
                    arguments.compacted_before = True
                else:
                    print(f'{task_name(prompt)}: WARNING could not request compaction', file=sys.stderr)
            start_head = tree_head(cwd)
            refresh_contract_index()
            manifest, refusal, warning = prepare_manifest(prompt, strict=True)
            if warning:
                print(warning, file=sys.stderr)
            if refusal:
                write_task_error(prompt, refusal)
                print(f'{prompt.name} refused: {refusal["error_code"]}: {refusal["error_msg"]}')
                return EXIT_FAILURE
            if manifest:
                fleet_queue.manifest_path(prompt).write_text(json.dumps(manifest, indent=1) + '\n', encoding='utf-8')
            if manifest and manifest['systems']:
                problem = system_map_problem(Path(manifest['tree']))
                if problem:
                    print(f'{task_name(prompt)}: WARNING {problem}', file=sys.stderr)
            message_path = queue_directory / f'{task_name(prompt)}.message.prompt'
            message_path.write_text(message_body(prompt, manifest), encoding='utf-8')
            session = arguments.session if fresh else state.get('session_id')
            outcome = run_prompt(message_path, task_name(prompt), chain, cwd, task_name(prompt), arguments,
                                 queue_directory, queue_directory / 'state', session, fresh)
            message_path.unlink(missing_ok=True)
            if not outcome.get('ok'):
                record_failed_task(prompt, outcome, cwd, start_head, state, state_file)
                log.write(f'{prompt.name}: exit={EXIT_FAILURE} error={outcome.get("error_code")} '
                          f'fallbacks={outcome.get("fallbacks")}\n')
                log.flush()
                return EXIT_FAILURE
            session_id = outcome.get('session_id')
            compactions = session_compactions(session_id, cwd) if session_id else None
            usage = outcome.get('usage') or {}
            usage['compactions'] = (compactions - before) if compactions is not None and before is not None else 0
            usage['compacted_between_tasks'] = bool(outcome.get('compacted_before'))
            outcome['usage'] = usage
            if outcome['choice'].get('compaction') == 'never-compact' and usage['compactions']:
                print(f'{task_name(prompt)}: WARNING a never-compact model compacted {usage["compactions"]} time(s)',
                      file=sys.stderr)
            answer = outcome['answer']
            contract_status = 'NONE_DECLARED'
            problems = []
            preflight = None
            if manifest and manifest['systems']:
                contract_status, problems = enforce_contracts(prompt, manifest, outcome, arguments, cwd,
                                                              queue_directory, queue_directory / 'state',
                                                              task_name(prompt))
                if contract_status == 'PASS':
                    preflight = enforce_preflight(prompt, manifest, outcome, arguments, cwd, queue_directory,
                                                  queue_directory / 'state', task_name(prompt))
                if preflight not in (None, 'GREEN') and contract_status == 'PASS':
                    contract_status, problems = 'FAIL', problems + [f'queue preflight {preflight}']
                contract_manifest.record_dispatch(manifest, fleet_queue.manifest_path(prompt), contract_status,
                                                  problems, outcome.get('session_id'), outcome['pool'],
                                                  outcome['choice']['model'])
                answer = outcome['answer']
            usage.update(contract_systems=manifest['systems'] if manifest else [],
                         contract_revision=manifest.get('revision') if manifest else None,
                         contract_status=contract_status, preflight=preflight,
                         rules_sha256=hashlib.sha256(WORKER_RULES.read_bytes()).hexdigest()[:12])
            write_usage(queue_directory, task_name(prompt), usage)
            (queue_directory / f'{task_name(prompt)}.result.md').write_text(answer, encoding='utf-8')
            append_usage_log(usage, prompt, task_name(prompt))
            state = {'session_id': outcome.get('session_id'), 'model': outcome['choice']['model'],
                     'effort': outcome['choice']['effort'], 'tree': str(cwd), 'context': usage.get('context') or 0,
                     'compactions': (before or 0) + (usage.get('compactions') or 0)}
            save_state(state_file, state)
            log.write(f'{prompt.name}: exit=0 model={usage.get("model_used")} effort={usage.get("effort")} '
                      f'steps={usage.get("steps")} input={usage.get("input")} cache_read={usage.get("cache_read")} '
                      f'output={usage.get("output")} cost={usage.get("cost")} list_cost={usage.get("list_cost")} '
                      f'seconds={usage.get("seconds")} session={usage.get("session_id")} '
                      f'contract={contract_status} preflight={preflight}\n')
            log.flush()
            print(f'{prompt.name}: done model={usage.get("model_used")} contract={contract_status} '
                  f'preflight={preflight}')
            if (manifest and manifest['systems'] and contract_status != 'PASS') or preflight not in (None, 'GREEN'):
                fleet_queue.held_path(prompt).write_text(json.dumps(
                    {'contract_status': contract_status, 'preflight': preflight, 'problems': problems[:20]},
                    indent=1) + '\n')
                print(f'{prompt.name}: HELD (contract {contract_status}, preflight {preflight})', flush=True)
                failures += 1
    return EXIT_FAILURE if failures else 0


def fresh_task(prompt, state, cwd, arguments, chain):
    if not state.get('session_id'):
        return True
    if chain[0].get('compaction') in ('never-compact', 'native-compact') and (state.get('context') or 0) > context_cap(chain, arguments):
        return True
    if prompt.name.endswith('.fresh.prompt'):
        return True
    if state.get('tree') != str(cwd):
        return True
    if arguments.session and arguments.session != state.get('session_id'):
        return True
    return bool(state.get('model') and state['model'] != chain[0]['model'])


def context_cap(chain, arguments):
    return arguments.context_cap or chain[0].get('context_cap') or DEFAULT_CONTEXT_CAP


def should_compact(state, arguments, chain):
    if chain[0].get('compaction') != 'auto-compact':
        return False
    return (state.get('context') or 0) > context_cap(chain, arguments)


def usage_report(since):
    if not USAGE_LOG.is_file():
        print(f'no usage recorded in {USAGE_LOG}')
        return 0
    totals = {}
    month = utc_now().strftime('%Y-%m')
    go_pool = {'runs': 0, 'input': 0, 'cache_read': 0, 'output': 0, 'list_cost': 0.0}
    for line in USAGE_LOG.read_text(encoding='utf-8', errors='replace').splitlines():
        try:
            row = json.loads(line)
        except json.JSONDecodeError:
            continue
        if since and str(row.get('utc', ''))[:10] < since:
            continue
        key = row.get('model') or 'UNKNOWN'
        if row.get('effort'):
            key = f'{key}#{row["effort"]}'
        aggregate = totals.setdefault(key, {'runs': 0, 'steps': 0, 'tool_calls': 0, 'input': 0, 'output': 0,
                                            'reasoning': 0, 'cache_read': 0, 'cache_write': 0, 'cost': 0.0,
                                            'list_cost': 0.0})
        aggregate['runs'] += 1
        for field in ('steps', 'tool_calls', 'input', 'output', 'reasoning', 'cache_read', 'cache_write'):
            aggregate[field] += int(row.get(field) or 0)
        aggregate['cost'] += float(row.get('cost') or 0)
        aggregate['list_cost'] += float(row.get('list_cost') or 0)
        if row.get('provider') == 'opencode-go' and str(row.get('utc', ''))[:7] == month:
            go_pool['runs'] += 1
            go_pool['input'] += int(row.get('input') or 0)
            go_pool['cache_read'] += int(row.get('cache_read') or 0)
            go_pool['output'] += int(row.get('output') or 0)
            go_pool['list_cost'] += float(row.get('list_cost') or 0)
    if not totals:
        print('no usage rows' + (f' since {since}' if since else ''))
        return 0
    print('model runs steps tool_calls input output reasoning cache_read cache_write cost list_cost')
    for model in sorted(totals):
        aggregate = totals[model]
        print(f'{model} {aggregate["runs"]} {aggregate["steps"]} {aggregate["tool_calls"]} '
              f'{aggregate["input"]} {aggregate["output"]} {aggregate["reasoning"]} '
              f'{aggregate["cache_read"]} {aggregate["cache_write"]} {round(aggregate["cost"], 6)} '
              f'{round(aggregate["list_cost"], 6)}')
    print(f'go-pool {month} runs={go_pool["runs"]} input={go_pool["input"]} cache_read={go_pool["cache_read"]} '
          f'output={go_pool["output"]} list_cost={round(go_pool["list_cost"], 6)}')
    return 0


def fetch_models(url):
    request = urllib.request.Request(url, headers={'User-Agent': 'gxb-opencode-dispatch'})
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.loads(response.read().decode('utf-8')).get('data') or []


def normalise_catalogue_model(item, provider):
    identifier = item.get('id') or ''
    if not identifier:
        return None
    capabilities = item.get('capabilities') or {}
    reasoning = capabilities.get('reasoning') or {}
    limits = item.get('limit') or {}
    cost = ((item.get('cost') or {}).get('text') or {})
    input_cost = cost.get('input') or {}
    cache = input_cost.get('cache') or {}
    go = item.get('go') or {}
    entry = {
        'provider': provider,
        'id': identifier,
        'effort': reasoning.get('effort') or None,
        'context': limits.get('context'),
        'input': limits.get('input'),
        'output': limits.get('output'),
        'price': {'input': input_cost.get('price'), 'cache_read': cache.get('read'),
                  'cache_write': cache.get('write'), 'output': (cost.get('output') or {}).get('price')},
        'multipliers': normalise_multipliers((item.get('cost') or {}).get('multipliers') or []),
        'training': go.get('training'),
        'zdr': go.get('zdr'),
        'recommended_api': item.get('recommended_api'),
        'free': False,
    }
    entry['free'] = model_free(entry)
    return f'{provider}/{identifier}', entry


def normalise_multipliers(multipliers):
    normalised = []
    for multiplier in multipliers:
        when = multiplier.get('when') or {}
        days = ((when.get('utc_days') or {}).get('in') or [])
        windows = []
        blocks = when.get('any') or []
        if when.get('all'):
            blocks = [{'all': when['all']}]
        for block in blocks:
            window = {}
            for condition in block.get('all') or []:
                hours = condition.get('utc_hours') or {}
                if 'gte' in hours:
                    window['start'] = hours['gte']
                if 'lt' in hours:
                    window['end'] = hours['lt']
            if 'start' in window and 'end' in window:
                windows.append([window['start'], window['end']])
        normalised.append({'days': days, 'windows': windows, 'factor': multiplier.get('factor')})
    return normalised


def refresh_models(path=None, fetch=fetch_models):
    path = Path(path) if path is not None else MODEL_PROFILES
    document = load_model_profiles(path)
    old_models = document['catalogue']['models']
    models = {}
    for provider, url in (('opencode-go', GO_MODELS_URL), ('opencode', ZEN_MODELS_URL)):
        for item in fetch(url):
            pair = normalise_catalogue_model(item, provider)
            if pair:
                models[pair[0]] = pair[1]
    added = sorted(set(models) - set(old_models))
    removed = sorted(set(old_models) - set(models))
    changed = sorted(identifier for identifier in set(models) & set(old_models)
                     if models[identifier] != old_models[identifier])
    document['catalogue'] = {'generated': utc_now().isoformat(timespec='seconds'), 'models': models}
    document['handset']['aliases'] = {**document['handset']['aliases'], **DEFAULT_ALIASES}
    for alias, profile in document['handset']['aliases'].items():
        missing = [model for model in profile.get('models') or [] if model not in models]
        if missing:
            print(f'WARNING alias {alias} names models missing from the new catalogue: {", ".join(missing)}',
                  file=sys.stderr)
    write_model_profiles(document, path)
    print(f'catalogue: {len(models)} models from {GO_MODELS_URL} and {ZEN_MODELS_URL}')
    print(f'added {len(added)}: {" ".join(added) if added else "-"}')
    print(f'removed {len(removed)}: {" ".join(removed) if removed else "-"}')
    print(f'changed {len(changed)}: {" ".join(changed) if changed else "-"}')
    print(f'wrote {path}')
    return 0


def missing_catalogue_models(document):
    return sorted(model for alias in document['handset']['aliases'].values()
                  for model in alias.get('models') or [] if model not in document['catalogue']['models'])


def build_parser():
    parser = argparse.ArgumentParser(description='Run prompt files through the native OpenCode CLI.')
    parser.add_argument('prompt', nargs='?', help='prompt file to send')
    parser.add_argument('--model', help='alias from ops/opencode_models.json or provider/model[#effort]')
    parser.add_argument('--effort', help='reasoning effort level; must be one of the model levels')
    parser.add_argument('--cwd', help='working directory for opencode (required; must be inside the workspace)')
    parser.add_argument('--label', help='session title (default: the task name)')
    parser.add_argument('--timeout', type=int, default=DEFAULT_TIMEOUT_SECONDS,
                        help='wall-clock seconds (default 7200)')
    parser.add_argument('--steps', type=int, default=DEFAULT_STEPS, help='model steps per prompt (default 300, as cc-fleet build leaves)')
    parser.add_argument('--context-cap', type=int, help='compact between tasks above this session context '
                                                       f'(default: the model policy, {DEFAULT_CONTEXT_CAP})')
    parser.add_argument('--out', help='output directory (default: beside the prompt)')
    parser.add_argument('--queue', metavar='DIR', help='run every DIR/*.prompt that has no .result.md, in one session')
    parser.add_argument('--slots', type=int, default=DEFAULT_QUEUE_SLOTS, choices=range(1, MAX_SLOTS + 1),
                        metavar=f'1..{MAX_SLOTS}', help='pool slots this queue may take (default 2)')
    parser.add_argument('--session', help='session id to resume (or create); queue state is kept in DIR/session.json')
    parser.add_argument('--read-only', action='store_true', help='run with --agent plan: edit tools are denied')
    parser.add_argument('--background', action='store_true', help='detach, write <name>.pid and return')
    parser.add_argument('--status', metavar='NAME', help='report running, done or failed for NAME')
    parser.add_argument('--usage', action='store_true', help='print usage totals per model and effort')
    parser.add_argument('--since', metavar='YYYY-MM-DD', help='--usage: rows on or after this date')
    parser.add_argument('--refresh-models', action='store_true', help='rebuild the catalogue from the Go and Zen lists')
    parser.add_argument('--wait', choices=('peak', 'off-peak'), help='block until then and exit, without running')
    parser.add_argument('--allow-free', action='store_true', help='deprecated no-op: free models run without it')
    parser.add_argument('--ignore-peak', action='store_true', help='run a DeepSeek model during peak hours')
    return parser


def main(argv=None):
    arguments_list = list(sys.argv[1:] if argv is None else argv)
    parser = build_parser()
    parsed = parser.parse_args(arguments_list)

    if parsed.refresh_models:
        return refresh_models()

    if parsed.wait:
        wait_for_peak(parsed.wait == 'peak')
        return 0

    if parsed.usage:
        since = None
        if parsed.since:
            try:
                since = datetime.date.fromisoformat(parsed.since).isoformat()
            except ValueError:
                print(f'--since must be YYYY-MM-DD: {parsed.since}', file=sys.stderr)
                return EXIT_USAGE
        return usage_report(since)

    if parsed.status:
        out = Path(parsed.out).expanduser().resolve() if parsed.out else Path.cwd()
        return report_status(out, parsed.status)

    document = load_model_profiles()
    warn_if_stale()
    if parsed.queue:
        return queue_entry(parsed, document)

    if not parsed.prompt:
        parser.error('a prompt file is required')
    if not parsed.model:
        parser.error('--model is required')
    if not parsed.cwd:
        parser.error('--cwd is required')
    if parsed.timeout <= 0:
        parser.error('--timeout must be positive')
    if parsed.steps <= 0:
        parser.error('--steps must be positive')

    prompt_path = Path(parsed.prompt).expanduser().resolve()
    if not prompt_path.is_file():
        parser.error(f'prompt file not found: {prompt_path}')
    cwd, problem = resolve_cwd(parsed.cwd)
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    name = task_name(prompt_path)
    if not name:
        parser.error('the prompt file name must not be empty after removing .prompt/.fresh')
    chain, problem = resolve_chain(parsed.model, document, parsed.effort)
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    parsed.document = document
    parsed.compacted_before = False
    parsed.resume_session = parsed.session
    parsed.patient = False
    parsed.fresh = parsed.session is None or prompt_path.name.endswith('.fresh.prompt')
    out = Path(parsed.out).expanduser().resolve() if parsed.out else prompt_path.parent
    out.mkdir(parents=True, exist_ok=True)

    refresh_contract_index()
    manifest, refusal, warning = prepare_manifest(prompt_path, strict=False)
    if warning:
        print(warning, file=sys.stderr)
    if refusal:
        write_task_error(prompt_path, refusal)
        print(f'{name}: {refusal["error_code"]}', file=sys.stderr)
        return EXIT_FAILURE
    if manifest:
        fleet_queue.manifest_path(prompt_path).write_text(json.dumps(manifest, indent=1) + '\n', encoding='utf-8')
    if manifest and manifest['systems']:
        problem = system_map_problem(Path(manifest['tree']))
        if problem:
            print(f'{name}: WARNING {problem}', file=sys.stderr)
    message_path = out / f'{name}.message.prompt'
    message_path.write_text(message_body(prompt_path, manifest), encoding='utf-8')

    if parsed.background:
        return launch_background(out, name, arguments_list)
    label = parsed.label or name
    state_directory = out / 'state'
    state_directory.mkdir(parents=True, exist_ok=True)
    outcome = run_prompt(message_path, name, chain, cwd, label, parsed, out, state_directory, parsed.session,
                         parsed.fresh)
    message_path.unlink(missing_ok=True)
    if not outcome.get('ok'):
        write_task_error(prompt_path, outcome)
        print(f'{name}: {outcome.get("error_code")}', file=sys.stderr)
        return EXIT_FAILURE
    status = 'NONE_DECLARED'
    problems = []
    preflight = None
    if manifest and manifest['systems']:
        status, problems = enforce_contracts(prompt_path, manifest, outcome, parsed, cwd, out, state_directory, name)
        if status == 'PASS':
            preflight = enforce_preflight(prompt_path, manifest, outcome, parsed, cwd, out, state_directory, name)
        if preflight not in (None, 'GREEN') and status == 'PASS':
            status, problems = 'FAIL', problems + [f'queue preflight {preflight}']
        contract_manifest.record_dispatch(manifest, fleet_queue.manifest_path(prompt_path), status, problems,
                                          outcome.get('session_id'), outcome['pool'], outcome['choice']['model'])
        print(f'{name}: contract {status} preflight {preflight}')
    answer = outcome['answer']
    session_id = outcome.get('session_id')
    compactions = session_compactions(session_id, cwd) if session_id else None
    usage = outcome.get('usage') or {}
    usage['compactions'] = compactions or 0
    usage['compacted_between_tasks'] = False
    usage.update(contract_systems=manifest['systems'] if manifest else [],
                 contract_revision=manifest.get('revision') if manifest else None, contract_status=status,
                 preflight=preflight, rules_sha256=hashlib.sha256(WORKER_RULES.read_bytes()).hexdigest()[:12])
    write_usage(out, name, usage)
    (out / f'{name}.result.md').write_text(answer, encoding='utf-8')
    append_usage_log(usage, prompt_path, label)
    return 0


def queue_entry(parsed, document):
    if not parsed.model:
        print('--model is required with --queue', file=sys.stderr)
        return EXIT_USAGE
    if not parsed.cwd:
        print('--cwd is required with --queue', file=sys.stderr)
        return EXIT_USAGE
    if parsed.timeout <= 0:
        print('--timeout must be positive', file=sys.stderr)
        return EXIT_USAGE
    if parsed.steps <= 0:
        print('--steps must be positive', file=sys.stderr)
        return EXIT_USAGE
    queue_directory = Path(parsed.queue).expanduser().resolve()
    if not queue_directory.is_dir():
        print(f'--queue is not a directory: {queue_directory}', file=sys.stderr)
        return EXIT_USAGE
    cwd, problem = resolve_cwd(parsed.cwd)
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    chain, problem = resolve_chain(parsed.model, document, parsed.effort)
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    parsed.document = document
    parsed.compacted_before = False
    parsed.resume_session = parsed.session
    parsed.patient = True
    missing = missing_catalogue_models(document)
    if missing:
        print(f'WARNING the catalogue has no entry for: {", ".join(missing)}; run --refresh-models', file=sys.stderr)
    return run_queue(queue_directory, chain, cwd, parsed)


def launch_background(out, name, arguments):
    command = [sys.executable, '-B', str(Path(__file__).resolve())]
    command += [argument for argument in arguments if argument != '--background']
    process = subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL, start_new_session=True, close_fds=True)
    write_pid(out, name, process.pid)
    print(f'started {name} in the background (pid {process.pid})')
    return 0


if __name__ == '__main__':
    sys.exit(main())
