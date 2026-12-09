#!/usr/bin/env python3
"""Run prompt files through the native OpenCode CLI, headless, as the OpenCode fleet tool.

usage: opencode_dispatch.py [--model auto|go|free|<alias>|provider/model[#effort]] --cwd <dir>
       [--effort <level>] [--read-only] [--subagents|--no-subagents] [--operator-login] [--session <id>]
       [--label <text>] [--timeout 7200] [--steps 300] [--context-cap 250000] [--out <dir>] [--background]
       [--ignore-peak] <name>.prompt
       opencode_dispatch.py --queue <dir> [--slots 2] [--model ...] --cwd ... [--timeout 7200] [--steps 300]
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

Models and pools (owner 2026-12-01): ops/opencode_models.json holds a live catalogue and a hand-set section that a
refresh never overwrites. The handset keeps two ordered pools: go (peak-bound) and free (never peak-bound). --model
defaults to auto: the go pool off-peak and the free pool at peak. go/free force one pool, an alias or explicit
provider/model[#effort] still works, and flash/flash-max route to auto (flash-max at max) while flash-free/beam-free
route to free. The model is resolved once per task at the start; a queue re-resolves before each task, so a queue that
crosses a peak boundary moves between pools and starts a new session on the model change. A refused or failed model
falls to the next model in its pool.

Peak: only a peak-bound pool pauses, using the catalogue cost multiplier windows (fallback PEAK_HOURS_UTC); free models
never pause. A forced go pool waits for off-peak in a queue and is refused at peak otherwise unless --ignore-peak.

Free quota: a provider.free-limit error (HTTP 429 with retryAfterMs) means the whole Zen free tier is exhausted. The
dispatcher records the reset in the shared tmp/opencode_free_pool.json, skips the free pool until then, and under auto
at peak waits for off-peak and runs the go pool instead. The pool, model and reason (off-peak, peak, fallback) appear in
the run output and the usage row.

Effort: high is the default for every model; max only when asked (--effort max or flash-max). A level the model lacks
maps to the highest level it supports that is not above the request, else its lowest level, and the mapping is logged.

Discovery: before a model resolution the dispatcher refreshes a catalogue older than handset refresh_max_age_hours
(default 6) under a lock; a failed fetch keeps the old copy and warns. Pool entries may be globs over the live
catalogue, a missing entry is skipped with a note, and every refresh writes a handset-independent discovered_free
section with each free model's id, provider, context, effort levels and new/removed status.

Subagents: the roster is off unless handset subagents_enabled is true or --subagents is passed (--no-subagents stays
the explicit off). scout (read-only, no parallel cap) and helper (scratch-only, max_parallel 1) both use the first
allowed free model, never peak-bound, at one effort step below the main agent (high -> medium, max -> xhigh) mapped to
the model's levels. An exhausted free pool suppresses the roster with a note. The compaction agent uses the first
available free model, else the run's own model.

Compaction (per-run config, owner 11-29): auto-compact (DeepSeek) auto-compacts mid-task only near limit.input 450k and the
queue compacts between tasks above context_cap 250k. never-compact (Sol: one compaction costs about 10% of the 5-hour
window, and OpenAI bills cache reads higher past 270k) reuses the session below 140k and starts a new one above it.
native-compact (Luna, free models) keeps OpenCode's own auto-compaction and starts a new session between tasks above
context_cap (half the window, at most 250k);
a compaction that happens anyway is flagged. Every run sums the JSON event stream into a usage row
(tmp/opencode_usage.jsonl) with tokens, cache reads, cost from the catalogue prices, output tokens per second, tool
calls, compaction count, pool/reason and whether code mode was active. The private config directory takes the handset
worker_plugins, worker_mcp (a server whose executable is not on PATH is left out with a note) and worker_websearch.
--operator-login copies the harness operator password file into <out>/state/operator_password (0600), exports
GXB_OPERATOR_PASSWORD_FILE and deletes it after the run; the value never enters a prompt, log, usage row or transcript.

Exit: 0 success, 1 task failure (TIMEOUT, EXIT_NONZERO, NO_RESULT, MODEL_REFUSED), 2 usage error.
"""
import argparse
import tempfile
import datetime
import email.utils
import fcntl
import fnmatch
import hashlib
import json
import os
import queue
import re
import shutil
import signal
import sqlite3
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
MODEL_PROFILES = Path(os.environ.get('OPENCODE_MODELS_PATH') or SCRIPT_DIRECTORY / 'opencode_models.json')
SETTINGS_PATH = Path(os.environ.get('OPENCODE_SETTINGS_PATH') or SCRIPT_DIRECTORY / 'opencode_settings.json')
OPENAI_MODELS_PATH = Path(os.environ.get('OPENCODE_OPENAI_MODELS_PATH') or SCRIPT_DIRECTORY / 'opencode_openai_models.json')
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
EFFORT_LADDER = ('none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max')
DEFAULT_REFRESH_MAX_AGE_HOURS = 6
DEFAULT_FREE_POOL_RETRY_MS = 3600000
FREE_POOL_STATE = WORKSPACE / 'tmp' / 'opencode_free_pool.json'
DEFAULT_OPERATOR_PASSWORD_FILE = 'test_harness/runtime/state/operator_password'
TERMINAL_GRACE_SECONDS = 2
TERMINATION_GRACE_SECONDS = 5
TOOL_CALL_REASON = 'tool-calls'
EXIT_FAILURE = 1
EXIT_USAGE = 2
DEFAULT_FREE_DISK_FLOOR_GB = 50
POOL_NAMES = ('auto', 'go', 'free', 'openai')
DEFAULT_POOLS = {
    'go': {'models': ['opencode-go/deepseek-v4.1-flash'], 'peak_bound': None,
           'notes': 'owner-approved DeepSeek Go default; peak is per-model; HY4-Flash is explicit-only'},
    'free': {'models': ['opencode/hy4-flash-free', 'opencode/deepseek-v4.1-flash-free'], 'peak_bound': False,
             'notes': 'first allowed free model wins; never peak-bound'},
    'openai': {'models': ['openai/gpt-6-luna'], 'peak_bound': False,
               'notes': 'OpenAI ChatGPT/Codex pool (separate slot pool); Luna only for pool routing, Sol explicit-only'},
}
DEFAULT_WORKER_PLUGINS = ['@upstash/context7-opencode', '@dietrichgebert/ponytail']
DEFAULT_WORKER_MCP = {
    'gopls': {'type': 'local', 'command': [str(OPS_DIRECTORY / 'gopls_mcp.sh')]},
    'playwright': {'type': 'local', 'command': ['npx', '-y', '@playwright/mcp@latest', '--headless', '--isolated']},
}
DEFAULT_WORKER_WEBSEARCH = {'provider': 'random'}
TOOL_NAME_MAP = {'read': 'Read', 'write': 'Write', 'edit': 'Edit', 'patch': 'Patch', 'shell': 'Bash',
                 'grep': 'Grep', 'glob': 'Glob', 'webfetch': 'WebFetch', 'websearch': 'WebSearch'}
READ_CODE_RE = re.compile(r'tools\.read\(\s*\{[^}]*?(?:path|filePath)\s*:\s*["\']([^"\']+)["\']')

DEFAULT_ALIASES = {
    'flash': {'pool': 'auto', 'effort': DEFAULT_EFFORT,
              'notes': 'legacy alias: auto routing (Go off-peak, free at peak)'},
    'flash-max': {'pool': 'auto', 'effort': 'max',
                  'notes': 'legacy alias: auto routing at max effort (benchmark arm 3)'},
    'flash-free': {'pool': 'free', 'effort': DEFAULT_EFFORT,
                   'notes': 'legacy alias: the free pool'},
    'beam-free': {'pool': 'free', 'effort': DEFAULT_EFFORT,
                  'notes': 'legacy alias kept for old callers: the free pool'},
    'hy4-flash': {'models': ['opencode-go/hy4-flash'], 'effort': DEFAULT_EFFORT,
                  'notes': 'explicit Go HY4-Flash; no peak hours; rigorous review required for implementation'},
    'luna': {'pool': 'openai', 'effort': 'xhigh',
             'notes': 'OpenAI GPT-6 Luna at xhigh (bounded audits, reviews, design)'},
    'sol': {'models': ['openai/gpt-6.1-sol'], 'effort': DEFAULT_EFFORT,
            'notes': 'explicit GPT-6.1 Sol (preferred over 6.2 Sol); manual/hard design only'},
}
# The subagent roster is data: the handset boolean subagents_enabled decides whether it is rendered at all.
# Both agents default to the free pool's first allowed model and are never peak-bound. scout is read-only with no
# parallel cap; helper may edit only its scratch folder with max_parallel 1.
DEFAULT_AGENTS = {
    'scout': {
        'description': 'Use for searches and file reading. A free subagent: prefer it over the main agent for reads. '
                       'Read-only: no edits and no shell; run several in parallel and ask for paths, lines and quotes '
                       'in the final report.',
        'pool': 'free',
        'mode': 'subagent',
        'permission': 'read-only',
        'max_parallel': 0,
        'notes': 'free pool; read-only; reports inline',
    },
    'helper': {
        'description': 'Use to write or edit files. A free subagent: prefer it for small writes. It may edit only '
                       'inside its own scratch folder and cannot run shell commands; run at most one helper at a time '
                       'and wait for its report.',
        'pool': 'free',
        'mode': 'subagent',
        'permission': 'scratch',
        'max_parallel': 1,
        'notes': 'free pool; edits only under out/sub/helper-<n>',
    },
}
DEFAULT_COMPACTION_KEEP_TOKENS = 15000
DEFAULT_AGENT_SLOTS = 1
MAX_AGENT_SLOTS = 8
CHILD_POLL_SECONDS = 1.0
CAP_WARNING_CODE = 'CAP_EXCEEDED'
SUBAGENT_TOOL_NAMES = ('subagent', 'task')
SUBAGENT_HINT_WORDS = 120

DEFAULT_HANDSET = {
    'approved_go': ['deepseek-v4.1-flash', 'hy4-flash'],
    'agents': DEFAULT_AGENTS,
    'pools': DEFAULT_POOLS,
    'refresh_max_age_hours': DEFAULT_REFRESH_MAX_AGE_HOURS,
    'subagents_enabled': False,
    'worker_plugins': DEFAULT_WORKER_PLUGINS,
    'worker_mcp': DEFAULT_WORKER_MCP,
    'worker_websearch': DEFAULT_WORKER_WEBSEARCH,
    'operator_password_file': DEFAULT_OPERATOR_PASSWORD_FILE,
    'compaction_keep_tokens': DEFAULT_COMPACTION_KEEP_TOKENS,
    'aliases': DEFAULT_ALIASES,
    'models': {
        'opencode-go/deepseek-v4.1-flash': {'compaction': 'auto-compact', 'context_cap': DEFAULT_CONTEXT_CAP,
                                            'auto_compact_input': 350000,
                                            'default_effort': DEFAULT_EFFORT, 'peak_bound': True,
                                            'notes': 'primary Go implementer; 350k autocompact sweet spot'},
        'opencode-go/hy4-flash': {'compaction': 'auto-compact', 'context_cap': 220000,
                                  'auto_compact_input': 300000,
                                  'default_effort': DEFAULT_EFFORT, 'peak_bound': False,
                                  'notes': 'owner-approved Go HY4-Flash; no peak hours; explicit dispatch only'},
        'opencode-go/deepseek-v4-pro': {'compaction': 'auto-compact', 'auto_compact_input': 350000,
                                        'peak_bound': True, 'notes': 'not owner-approved'},
        'openai/gpt-6-luna': {'compaction': 'auto-compact', 'context_cap': 200000,
                              'auto_compact_input': 250000, 'default_effort': 'xhigh',
                              'peak_bound': False, 'native_compaction': True,
                              'effort': ['none', 'low', 'medium', 'high', 'xhigh', 'max'],
                              'context': 1050000,
                              'notes': 'OpenAI Luna; 250k autocompact below 272k pricing cliff'},
        'openai/gpt-6.1-sol': {'compaction': 'never-compact', 'auto_compact_input': None,
                               'context_cap': 140000, 'default_effort': DEFAULT_EFFORT,
                               'peak_bound': False,
                               'effort': ['low', 'medium', 'high', 'xhigh', 'max'],
                               'context': 1050000,
                               'notes': 'preferred Sol; autocompact disabled; manual/hard design only'},
        'openai/gpt-6.2-sol': {'compaction': 'never-compact', 'auto_compact_input': None,
                               'context_cap': 140000, 'default_effort': DEFAULT_EFFORT,
                               'peak_bound': False,
                               'effort': ['low', 'medium', 'high', 'xhigh', 'max'],
                               'context': 1050000,
                               'notes': 'discouraged (halting/guardrail issues & higher burn than 6.1-sol)'},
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


def load_settings(path=None):
    """Modular dispatcher execution settings (pools, approved_go, compaction thresholds, per-model peak)."""
    target = Path(path) if path is not None else SETTINGS_PATH
    try:
        data = json.loads(target.read_text(encoding='utf-8'))
    except FileNotFoundError:
        return {}
    except (OSError, ValueError) as problem:
        print(f'WARNING could not read {target}: {problem}', file=sys.stderr)
        return {}
    return data if isinstance(data, dict) else {}


def load_openai_models(path=None):
    """Dynamically refreshed OpenAI provider catalogue (separate from opencode_models.json)."""
    target = Path(path) if path is not None else OPENAI_MODELS_PATH
    try:
        data = json.loads(target.read_text(encoding='utf-8'))
    except FileNotFoundError:
        return {}
    except (OSError, ValueError) as problem:
        print(f'WARNING could not read {target}: {problem}', file=sys.stderr)
        return {}
    if not isinstance(data, dict):
        return {}
    models = data.get('models')
    return models if isinstance(models, dict) else {}


def merge_handset(base, overlay):
    merged = json.loads(json.dumps(base))
    for key, value in (overlay or {}).items():
        if key == 'aliases' and isinstance(value, dict):
            merged['aliases'].update(value)
        elif key == 'agents' and isinstance(value, dict):
            merged['agents'] = normalise_agents(value)
        elif key == 'models' and isinstance(value, dict):
            for full_id, policy in value.items():
                merged['models'][full_id] = {**merged['models'].get(full_id, {}), **policy}
        elif key == 'pools' and isinstance(value, dict):
            for pool_name, profile in value.items():
                merged['pools'][pool_name] = {**merged['pools'].get(pool_name, {}), **(profile or {})}
        elif key in ('worker_mcp', 'worker_websearch') and isinstance(value, dict):
            merged[key] = {**(merged.get(key) or {}), **value}
        else:
            merged[key] = value
    return merged


def is_default_models_path(path):
    if path is None:
        return True
    try:
        return Path(path).resolve() == MODEL_PROFILES.resolve()
    except OSError:
        return Path(path) == MODEL_PROFILES


def load_model_profiles(path=None, settings_path=None, openai_path=None):
    """The catalogue document merged with modular settings (opencode_settings.json) and OpenAI catalogue."""
    default_target = is_default_models_path(path)
    target = Path(path) if path is not None else MODEL_PROFILES
    try:
        document = json.loads(target.read_text(encoding='utf-8'))
    except FileNotFoundError:
        document = default_document()
    except (OSError, ValueError) as problem:
        print(f'WARNING could not read {target}: {problem}', file=sys.stderr)
        document = default_document()
    if not isinstance(document, dict):
        document = default_document()
    elif 'catalogue' in document or 'handset' in document:
        document = normalise_document(document)
    else:
        document = migrate_legacy_profiles(document)
    if default_target or settings_path is not None or os.environ.get('OPENCODE_SETTINGS_PATH'):
        settings = load_settings(settings_path)
        if settings:
            document['handset'] = merge_handset(document['handset'], settings)
    if default_target or openai_path is not None or os.environ.get('OPENCODE_OPENAI_MODELS_PATH'):
        openai_models = load_openai_models(openai_path)
        if openai_models:
            catalogue_models = document['catalogue']['models']
            for full_id, entry in openai_models.items():
                catalogue_models.setdefault(full_id, entry)
    return document


def normalise_agents(value):
    agents = json.loads(json.dumps(DEFAULT_AGENTS))
    for name, profile in (value or {}).items():
        if not isinstance(profile, dict):
            continue
        agents[name] = {**agents.get(name, {}), **profile}
    return agents


def normalise_document(document):
    handset = merge_handset(DEFAULT_HANDSET, document.get('handset') or {})
    catalogue = document.get('catalogue') or {}
    result = {'catalogue': {'generated': catalogue.get('generated'), 'models': catalogue.get('models') or {}},
              'handset': handset}
    if isinstance(document.get('discovered_free'), dict):
        result['discovered_free'] = document['discovered_free']
    return result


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


def atomic_write_text(path, text):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temp_name = tempfile.mkstemp(dir=path.parent, prefix=f'.{path.name}.', suffix='.tmp')
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as handle:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temp_name, path)
    except BaseException:
        try:
            os.unlink(temp_name)
        except OSError:
            pass
        raise


def write_model_profiles(document, path=None):
    path = Path(path) if path is not None else MODEL_PROFILES
    atomic_write_text(path, json.dumps(document, indent=1, sort_keys=True) + '\n')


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
    print(f'WARNING: {Path(path or MODEL_PROFILES).name} is {age:.1f} days old; --refresh-models runs automatically',
          file=sys.stderr)


def refresh_max_age_hours(document):
    value = (document.get('handset') or {}).get('refresh_max_age_hours')
    try:
        return float(value) if value is not None else DEFAULT_REFRESH_MAX_AGE_HOURS
    except (TypeError, ValueError):
        return DEFAULT_REFRESH_MAX_AGE_HOURS


def catalogue_age_hours(document):
    generated = (document.get('catalogue') or {}).get('generated')
    if not generated:
        return None
    try:
        stamp = datetime.datetime.fromisoformat(generated)
    except (TypeError, ValueError):
        return None
    return (utc_now() - stamp).total_seconds() / 3600


def ensure_catalogue_fresh(document=None, path=None, fetch=None):
    """Refresh the catalogue before a model resolution when it is older than the handset limit.

    One process refreshes at a time under a lock; a failed fetch keeps the old catalogue and only warns.
    """
    path = Path(path) if path is not None else MODEL_PROFILES
    document = document or load_model_profiles(path)
    age = catalogue_age_hours(document)
    if age is not None and age <= refresh_max_age_hours(document):
        return document
    lock_path = path.with_name(path.name + '.lock')
    try:
        lock_handle = lock_path.open('a+', encoding='utf-8')
    except OSError as error:
        print(f'WARNING catalogue refresh lock unavailable: {error}', file=sys.stderr)
        return document
    with lock_handle:
        try:
            fcntl.flock(lock_handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            print('WARNING another dispatcher is refreshing the catalogue; using the current copy', file=sys.stderr)
            return load_model_profiles(path)
        try:
            document = load_model_profiles(path)
            age = catalogue_age_hours(document)
            if age is not None and age <= refresh_max_age_hours(document):
                return document
            refresh_models(path, fetch=fetch or fetch_models)
            return load_model_profiles(path)
        except (OSError, ValueError, urllib.error.URLError) as error:
            print(f'WARNING catalogue refresh failed ({error}); using the current copy', file=sys.stderr)
            return document
        finally:
            fcntl.flock(lock_handle, fcntl.LOCK_UN)


def model_identity(full_id):
    provider, _, identifier = full_id.partition('/')
    return provider, identifier


def model_free(entry):
    """A model is free when its catalogue prices are all zero or its id ends in -free."""
    if entry.get('free'):
        return True
    if str(entry.get('id') or '').endswith('-free'):
        return True
    price = entry.get('price') or {}
    values = [value for value in price.values() if value is not None]
    return bool(values) and all(value == 0 for value in values)


def find_entry(document, full_id):
    return (document['catalogue']['models'] or {}).get(full_id)


def effort_position(level):
    try:
        return EFFORT_LADDER.index(level)
    except ValueError:
        return None


def map_effort(levels, requested):
    """(level, mapping note): the nearest supported level not above the request, else the lowest one."""
    levels = list(levels or [])
    if not requested:
        return None, None
    if not levels:
        return None, f'{requested} requested; the model has no effort levels, running without one'
    if requested in levels:
        return requested, None
    position = effort_position(requested)
    supported = sorted(levels, key=lambda level: (effort_position(level) is None, effort_position(level) or -1))
    candidates = [level for level in supported
                  if effort_position(level) is not None and effort_position(level) <= (position if position is not None else 0)]
    chosen = candidates[-1] if candidates else supported[0]
    return chosen, f'{requested} is not a level of the model; using {chosen}'


def has_peak_windows(entry):
    return any(bool(multiplier.get('windows')) for multiplier in (entry.get('multipliers') or []))


def default_pool_for_provider(provider):
    if provider == 'opencode-go':
        return 'go'
    if provider == 'openai':
        return 'openai'
    return 'free'


def review_pool_for_choice(choice, fallback_pool=None):
    """Author/review identity for contract_manifest.record_dispatch (matches contract_manifest.AUTHOR_POOLS)."""
    model_id = str((choice or {}).get('model') or '').lower()
    provider = str((choice or {}).get('provider') or '').lower()
    if 'deepseek' in model_id:
        return 'deepseek'
    if provider == 'openai' or 'gpt-' in model_id:
        return 'codex'
    if 'hy4' in model_id:
        return 'hy4'
    return fallback_pool or default_pool_for_provider(provider)


def choice_from(document, full_id, effort, alias=None, pool=None, peak_bound=None, pool_reason=None):
    provider, identifier = model_identity(full_id)
    entry = find_entry(document, full_id) or {}
    handset_model = (document['handset'].get('models') or {}).get(full_id) or {}
    identifier = entry.get('id') or identifier
    price = entry.get('price') or {'input': None, 'cache_read': None, 'cache_write': None, 'output': None}
    free = model_free(entry) if entry else identifier.endswith('-free')
    has_effort_meta = ('effort' in entry) or ('effort' in handset_model)
    if effort and not has_effort_meta and not free:
        raise SystemExit(
            f'ERROR: Model {full_id} does not have registered reasoning effort metadata.\n'
            f'Requested effort: {effort}\n'
            f'Dispatch aborted.'
        )
    levels = entry.get('effort') or handset_model.get('effort') or []
    chosen_effort, effort_mapping = map_effort(levels, effort)
    if free:
        peak = False
    elif 'peak_bound' in handset_model and handset_model['peak_bound'] is not None:
        peak = bool(handset_model['peak_bound'])
    elif peak_bound is not None:
        peak = bool(peak_bound)
    else:
        peak = has_peak_windows(entry)
    context_tokens = entry.get('context') if entry.get('context') is not None else handset_model.get('context')
    auto_compact_input = None if free else handset_model.get('auto_compact_input')
    return {
        'alias': alias,
        'model': full_id,
        'provider': provider,
        'id': identifier,
        'effort': chosen_effort,
        'requested_effort': effort or None,
        'effort_mapping': effort_mapping,
        'effort_levels': levels,
        'free': free,
        'peak': peak,
        'pool': pool,
        'pool_reason': pool_reason,
        'context': context_tokens,
        'output': entry.get('output'),
        'price': price,
        'multipliers': entry.get('multipliers') or [],
        'training': entry.get('training'),
        'zdr': entry.get('zdr'),
        'recommended_api': entry.get('recommended_api'),
        'compaction': handset_model.get('compaction') or default_compaction(provider),
        'context_cap': handset_model.get('context_cap') or default_context_cap(context_tokens),
        'auto_compact_input': auto_compact_input,
        # Owner 2026-12-05: every OpenAI-pool model compacts natively unless its handset entry says otherwise.
        'native_compaction': bool(handset_model.get('native_compaction', provider == 'openai')),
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
    return policy.get('default_effort') or DEFAULT_EFFORT


def is_glob(pattern):
    return any(character in pattern for character in '*?[')


def expand_pool(document, name):
    """(full ids in pool order, notes). A missing entry is skipped with a note; globs match the live catalogue."""
    profile = (document['handset'].get('pools') or {}).get(name) or {}
    catalogue = document['catalogue']['models'] or {}
    expanded, notes = [], []
    for pattern in profile.get('models') or []:
        if is_glob(pattern):
            matches = [full_id for full_id in catalogue if fnmatch.fnmatchcase(full_id, pattern)]
            if not matches:
                notes.append(f'pool {name}: {pattern} matches no catalogue model; skipped')
            for full_id in matches:
                if full_id not in expanded:
                    expanded.append(full_id)
            continue
        if pattern not in catalogue:
            notes.append(f'pool {name}: {pattern} is missing from the catalogue; skipped')
            continue
        if pattern not in expanded:
            expanded.append(pattern)
    return expanded, notes


def free_state_path(path=None):
    return Path(path) if path is not None else FREE_POOL_STATE


def read_free_state(path=None):
    path = free_state_path(path)
    try:
        with path.open('r', encoding='utf-8') as handle:
            fcntl.flock(handle, fcntl.LOCK_SH)
            try:
                return json.loads(handle.read() or '{}')
            finally:
                fcntl.flock(handle, fcntl.LOCK_UN)
    except (OSError, ValueError):
        return {}


def free_pool_reset(moment=None, path=None):
    """The reset moment while the Zen free tier is exhausted, else None."""
    until = read_free_state(path).get('exhausted_until')
    if not until:
        return None
    try:
        reset = datetime.datetime.fromisoformat(until)
    except (TypeError, ValueError):
        return None
    return reset if reset > (moment or utc_now()) else None


def mark_free_pool_exhausted(retry_after_ms, moment=None, path=None):
    """Record now + retryAfterMs in the shared state file; returns the reset moment."""
    moment = moment or utc_now()
    delay_ms = int(retry_after_ms or DEFAULT_FREE_POOL_RETRY_MS)
    reset = moment + datetime.timedelta(milliseconds=delay_ms)
    path = free_state_path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open('a+', encoding='utf-8') as handle:
        fcntl.flock(handle, fcntl.LOCK_EX)
        try:
            handle.seek(0)
            try:
                state = json.loads(handle.read() or '{}')
            except ValueError:
                state = {}
            state.update({'exhausted_until': reset.isoformat(timespec='seconds'),
                          'retry_after_ms': delay_ms, 'recorded_at': moment.isoformat(timespec='seconds')})
            handle.seek(0)
            handle.truncate()
            handle.write(json.dumps(state, indent=1) + '\n')
            handle.flush()
        finally:
            fcntl.flock(handle, fcntl.LOCK_UN)
    return reset


def resolve_pool_chain(document, pool_name, effort, alias, moment):
    """(chain, problem). auto is go off-peak and free at peak; an exhausted free pool waits for off-peak."""
    chosen, reason = pool_name, f'forced {pool_name}'
    if pool_name == 'auto':
        chosen = 'free' if is_peak(moment) else 'go'
        reason = 'peak' if chosen == 'free' else 'off-peak'
    if chosen == 'free':
        reset = free_pool_reset(moment)
        if reset is not None and pool_name == 'auto':
            print(f'free pool exhausted until {reset.isoformat(timespec="seconds")}; waiting for off-peak and using go',
                  file=sys.stderr)
            moment = wait_for_peak(False)
            chosen, reason = 'go', 'peak->off-peak'
        elif reset is not None:
            return None, (f'the free pool is exhausted until {reset.isoformat(timespec="seconds")}; '
                          'wait for off-peak or force the go pool')
    profile = (document['handset'].get('pools') or {}).get(chosen) or {}
    expanded, notes = expand_pool(document, chosen)
    for note in notes:
        print(f'WARNING {note}', file=sys.stderr)
    peak_bound = profile.get('peak_bound')
    chain = [choice_from(document, full_id, effort or default_effort(document, full_id), alias=alias,
                         pool=chosen, peak_bound=peak_bound, pool_reason=reason)
             for full_id in expanded]
    if not chain:
        return None, f'the {chosen} pool has no catalogue models'
    return chain, None


def resolve_chain(specification, document, effort=None, moment=None):
    """(ordered model choices, problem). Pools route automatically; an alias or provider/model is a fixed chain."""
    if effort and effort not in EFFORT_LADDER:
        return None, f'unknown effort level: {effort}; valid levels: {", ".join(EFFORT_LADDER)}'
    moment = moment or real_time()
    if specification in POOL_NAMES:
        return resolve_pool_chain(document, specification, effort, specification, moment)
    alias = (document['handset'].get('aliases') or {}).get(specification)
    if isinstance(alias, dict) and alias.get('pool') in POOL_NAMES:
        return resolve_pool_chain(document, alias['pool'], effort or alias.get('effort'), specification, moment)
    if '/' in specification:
        model, spec_effort = split_effort(specification)
        if effort and spec_effort and effort != spec_effort:
            return None, f'--effort {effort} conflicts with #{spec_effort} in {specification}'
        return [choice_from(document, model, effort or spec_effort or default_effort(document, model))], None
    if not isinstance(alias, dict) or not alias.get('models'):
        return None, (f'unknown model alias: {specification}; use auto, go, free, an alias from '
                      f'{MODEL_PROFILES.name} or a provider/model[#effort] id')
    alias_effort = effort or alias.get('effort')
    chain = []
    for full_id in alias['models']:
        model, spec_effort = split_effort(full_id)
        chain.append(choice_from(document, model, alias_effort or spec_effort or default_effort(document, model),
                                 alias=specification))
    return chain, None


def model_spec_problem(specification, document, effort=None):
    """A fast validation before any run; the full resolution happens per task."""
    if effort and effort not in EFFORT_LADDER:
        return f'unknown effort level: {effort}; valid levels: {", ".join(EFFORT_LADDER)}'
    if specification in POOL_NAMES or '/' in specification:
        return None
    alias = (document['handset'].get('aliases') or {}).get(specification)
    if isinstance(alias, dict) and (alias.get('pool') in POOL_NAMES or alias.get('models')):
        return None
    return (f'unknown model alias: {specification}; use auto, go, free, an alias from {MODEL_PROFILES.name} or a '
            'provider/model[#effort] id')


def resolve_model(specification, document, effort=None, moment=None):
    """The first choice of a chain, for callers that only need the primary model."""
    chain, problem = resolve_chain(specification, document, effort, moment)
    if problem:
        return None, problem
    first = chain[0]
    return {'alias': first['alias'], 'model': first['model'], 'variant': first['effort'], 'free': first['free'],
            'peak': first['peak'], 'pool': first['pool'], 'context_tokens': first['context'],
            'notes': first['notes'], 'provider': first['provider'], 'id': first['id']}, None


def choice_refusal(choice, document):
    """(error code, reason) for a model policy refusal, or (None, warning)."""
    if 'contributor' in choice['model'].lower():
        return 'MODEL_REFUSED', ('model id contains "contributor": these models train on prompts, so project source '
                                 'must never be sent')
    if choice.get('training') is True:
        return 'MODEL_REFUSED', f'{choice["model"]} trains on prompts (catalogue training=true); never send project source'
    notice = None
    if choice['training'] or choice['zdr'] is False:
        notice = f'NOTE: {choice["model"]} training={choice["training"]} zdr={choice["zdr"]}'
    if choice['free']:
        return None, notice
    if choice['provider'] == 'opencode-go' and not choice['approved']:
        approved = ', '.join(document['handset'].get('approved_go') or [])
        return 'MODEL_REFUSED', f'{choice["model"]} is a Go model that is not owner-approved; approved: {approved}'
    if choice['provider'] == 'opencode':
        return 'MODEL_REFUSED', f'{choice["model"]} is a paid Zen model; only free Zen models run without owner approval'
    return None, notice


class RosterRefused(ValueError):
    """A configured agent names a model that model policy refuses."""


def model_specification(choice):
    return f'{choice["model"]}#{choice["effort"]}' if choice.get('effort') else choice['model']


def step_down_effort(level):
    position = effort_position(level)
    if position is None:
        return level
    return EFFORT_LADDER[max(0, position - 1)]


def pool_choice(document, name, effort, moment=None, path=None):
    """The first allowed model of a pool, with the effort mapped to it, or None."""
    if name == 'free' and free_pool_reset(moment, path):
        return None
    profile = (document['handset'].get('pools') or {}).get(name) or {}
    expanded, _ = expand_pool(document, name)
    for full_id in expanded:
        choice = choice_from(document, full_id, effort, pool=name, peak_bound=profile.get('peak_bound'))
        code, _ = choice_refusal(choice, document)
        if code:
            continue
        return choice
    return None


def subagent_choice(document, main_effort, moment=None, path=None):
    """Both default agents run the first allowed free model one ladder step below the main effort."""
    return pool_choice(document, 'free', step_down_effort(main_effort or DEFAULT_EFFORT), moment, path)


def agent_choice(document, profile, main_effort, moment=None, path=None):
    """The handset agent's model: a pool, or provider/model[#effort]; its effort is one step below the main one."""
    pool = profile.get('pool')
    specification = profile.get('model')
    if not specification or specification in POOL_NAMES:
        return pool_choice(document, pool or 'free', step_down_effort(main_effort or DEFAULT_EFFORT), moment, path)
    model, embedded = split_effort(specification)
    if '/' not in model:
        raise RosterRefused(f'agent model must be provider/model[#effort]: {specification!r}')
    requested = embedded or step_down_effort(main_effort or DEFAULT_EFFORT)
    choice = choice_from(document, model, requested)
    code, notice = choice_refusal(choice, document)
    if code:
        raise RosterRefused(f'{specification}: {notice}')
    return choice


def resolve_roster(document, enabled, main_effort=DEFAULT_EFFORT, moment=None, path=None):
    """The roster is rendered only when subagents_enabled/--subagents asks for it and a free model is available."""
    if not enabled:
        return []
    resolved = []
    for name, profile in (document['handset'].get('agents') or {}).items():
        profile = {**DEFAULT_AGENTS.get(name, {}), **profile}
        if profile.get('disabled'):
            continue
        choice = agent_choice(document, profile, main_effort, moment, path)
        if choice is None:
            continue
        resolved.append({'name': name, 'choice': choice,
                         'description': profile.get('description') or '',
                         'mode': profile.get('mode') or 'subagent',
                         'permission': profile.get('permission') or 'read-only',
                         'max_parallel': int(profile.get('max_parallel') or 0)})
    return resolved


def default_roster():
    return []


COMPACTION_GO_MODEL = 'opencode-go/hy4-flash'


def go_compaction_choice(document, effort):
    """Go HY4-Flash (never peak-bound) when the catalogue knows it and the owner approved it, else None."""
    if not find_entry(document, COMPACTION_GO_MODEL):
        return None
    choice = choice_from(document, COMPACTION_GO_MODEL, effort, pool='go', peak_bound=False)
    code, _ = choice_refusal(choice, document)
    return None if code else choice


def compaction_agent(document, main_choice=None, free_choice=None, moment=None):
    """Go HY4-Flash, else the first available free model, else the run's own model.

    Owner 2026-12-05: the free pool is unreliable, so it is only the fallback for compaction.

    A run model with provider-native compaction compacts on itself: a free-pool agent would bypass the native
    compaction and a free-limit refusal would abort the run (Luna, 2026-12-05).
    """
    run = main_choice or {}
    if run.get('native_compaction') and run.get('compaction') != 'never-compact':
        return {'model': model_specification(run), 'choice': run}
    main_effort = (main_choice or {}).get('effort') or DEFAULT_EFFORT
    choice = go_compaction_choice(document, main_effort)
    choice = choice or free_choice or pool_choice(document, 'free', main_effort, moment)
    choice = choice or main_choice
    if choice is None:
        entries = ((document['handset'].get('pools') or {}).get('free') or {}).get('models') or []
        if not entries:
            raise RosterRefused('no free or run model is available for compaction')
        choice = choice_from(document, entries[0], DEFAULT_EFFORT, pool='free', peak_bound=False)
    return {'model': model_specification(choice), 'choice': choice}


def compaction_keep_tokens(document):
    value = document['handset'].get('compaction_keep_tokens')
    if value is None:
        return DEFAULT_COMPACTION_KEEP_TOKENS
    return max(0, int(value))


def agent_caps(roster):
    return {entry['name']: entry['max_parallel'] for entry in roster or [] if entry.get('max_parallel')}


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


def opencode_database_path():
    override = os.environ.get('OPENCODE_DB_PATH')
    if override:
        return Path(override)
    data_home = os.environ.get('XDG_DATA_HOME') or str(Path.home() / '.local' / 'share')
    return Path(data_home) / 'opencode' / 'opencode.db'


def read_child_sessions(root_session_id, since_milliseconds, database=None):
    """Child sessions of this run from OpenCode's session table; None when the table cannot be read.

    opencode run --format json drops child session events (packages/cli/src/run/noninteractive.ts:172), so the
    call itself comes from the stream and the child's liveness and usage come from session_v2.
    """
    if not root_session_id:
        return []
    path = Path(database) if database is not None else opencode_database_path()
    if not path.is_file():
        return None
    rows = None
    try:
        connection = sqlite3.connect(f'file:{path}?mode=ro', uri=True, timeout=1)
        try:
            connection.execute('PRAGMA busy_timeout = 250')
            rows = connection.execute(
                'select id, agent, model, cost, tokens_input, tokens_output, tokens_reasoning, '
                'tokens_cache_read, tokens_cache_write, time_busy, time_idle from session_v2 '
                'where parent_id = ? and coalesce(time_busy, 0) >= ? order by time_created',
                (root_session_id, int(since_milliseconds))).fetchall()
        finally:
            connection.close()
    except sqlite3.Error:
        return None
    return [{'session_id': row[0], 'agent': row[1], 'model': row[2], 'cost': row[3] or 0.0,
             'input': row[4] or 0, 'output': row[5] or 0, 'reasoning': row[6] or 0,
             'cache_read': row[7] or 0, 'cache_write': row[8] or 0,
             'time_busy': row[9], 'time_idle': row[10]} for row in rows]


def session_model_specification(raw):
    try:
        payload = json.loads(raw or '{}')
    except (TypeError, ValueError):
        return raw or None
    provider, identifier, variant = payload.get('providerID'), payload.get('id'), payload.get('variant')
    if not provider or not identifier:
        return raw or None
    model = f'{provider}/{identifier}'
    return f'{model}#{variant}' if variant else model


def child_usage_row(row):
    return {'agent': row.get('agent') or 'subagent', 'model': session_model_specification(row.get('model')),
            'session_id': row.get('session_id'), 'input': int(row.get('input') or 0),
            'output': int(row.get('output') or 0), 'reasoning': int(row.get('reasoning') or 0),
            'cache_read': int(row.get('cache_read') or 0), 'cache_write': int(row.get('cache_write') or 0),
            'cost': round(float(row.get('cost') or 0), 6)}


def child_usage_rows(root_session_id, since_milliseconds, database=None):
    rows = read_child_sessions(root_session_id, since_milliseconds, database)
    return [child_usage_row(row) for row in rows or []]


def child_session_running(row):
    idle = row.get('time_idle')
    return idle is None or int(row.get('time_busy') or 0) > int(idle)


def subagent_call(event):
    """The agent and child session of a subagent/task tool call, from a JSON event."""
    part = event.get('part') or {}
    if part.get('type') != 'tool' or part.get('tool') not in SUBAGENT_TOOL_NAMES:
        return None
    state = part.get('state') or {}
    inputs = state.get('input') or {}
    agent = inputs.get('agent') or inputs.get('subagent_type')
    if not agent:
        return None
    metadata = (state.get('metadata') or {}).get('metadata') or state.get('metadata') or {}
    session_id = metadata.get('sessionID') or inputs.get('sessionID')
    if not session_id:
        output = state.get('output') or state.get('content') or ''
        found = re.search(r'sessionID[^A-Za-z0-9]+(ses_[A-Za-z0-9]+)', str(output))
        session_id = found.group(1) if found else None
    return {'agent': str(agent), 'session_id': session_id}


class ChildSessionMonitor:
    """Warns when an agent starts more children than its max_parallel while earlier ones still run.

    The run stream only carries the parent session (noninteractive.ts:172), so calls come from the stream and
    liveness from session_v2. When the table cannot be read every seen child stays active, which errs on warning.
    """

    def __init__(self, caps, read_states, started_milliseconds, clock=time.monotonic, poll_seconds=CHILD_POLL_SECONDS):
        self.caps = dict(caps or {})
        self.read_states = read_states
        self.started_milliseconds = started_milliseconds
        self.clock = clock
        self.poll_seconds = poll_seconds
        self.root_session_id = None
        self.calls = []
        self.active = {}
        self.warnings = []
        self.last_poll = None

    def observe(self, line):
        try:
            event = json.loads(line)
        except (TypeError, ValueError):
            return
        if not isinstance(event, dict):
            return
        if not self.root_session_id and event.get('sessionID'):
            self.root_session_id = event.get('sessionID')
        call = subagent_call(event)
        if call:
            self.record(call)
        self.poll()

    def poll(self, force=False):
        now = self.clock()
        if not force and self.last_poll is not None and now - self.last_poll < self.poll_seconds:
            return
        self.last_poll = now
        if not self.root_session_id:
            return
        rows = self.read_states(self.root_session_id, self.started_milliseconds)
        if rows is None:
            return
        for row in rows:
            session_id = row.get('session_id')
            if not session_id:
                continue
            if child_session_running(row):
                self.active[session_id] = row.get('agent') or 'subagent'
            else:
                self.active.pop(session_id, None)

    def record(self, call):
        self.calls.append(call)
        self.poll(force=True)
        cap = self.caps.get(call['agent'])
        if cap:
            running = [session_id for session_id, agent in self.active.items()
                       if agent == call['agent'] and session_id != call.get('session_id')]
            if len(running) >= cap:
                self.warnings.append({
                    'code': CAP_WARNING_CODE, 'agent': call['agent'],
                    'message': (f'{call["agent"]} started {call.get("session_id") or "a child"} while '
                                f'{", ".join(running)} was still running (max_parallel {cap}); the dispatcher has '
                                'no per-child stop for a private --standalone server'),
                })
        if call.get('session_id'):
            self.active[call['session_id']] = call['agent']


def usage_from_events(events_text, choice, started, exit_code, moment=None, children=None):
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
    main_totals = dict(totals)
    main_cost = provider_cost
    agent_rows = [{'agent': 'main', 'model': choice['model'], 'effort': choice['effort'],
                   **{key: main_totals[key] for key in ('input', 'output', 'reasoning', 'cache_read', 'cache_write')},
                   'cost': round(main_cost, 6)}]
    for child in children or []:
        agent = child_usage_row(child)
        for key in ('input', 'output', 'reasoning', 'cache_read', 'cache_write'):
            totals[key] += agent[key]
        provider_cost += agent['cost']
        agent_rows.append(agent)
    denominator = totals['cache_read'] + totals['input']
    cache_hit_ratio = round(totals['cache_read'] / denominator, 4) if denominator else 0.0
    generation_seconds = generation_ms / 1000 if generation_ms else 0.0
    output_tokens = main_totals['output'] + main_totals['reasoning']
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
            'list_cost': list_cost(choice, main_totals, moment), 'seconds': round(time.monotonic() - started, 3),
            'generation_seconds': round(generation_seconds, 3), 'time_to_first_token_ms': time_to_first_token,
            'output_tokens_per_second': tokens_per_second, 'exit': exit_code,
            'agents': agent_rows}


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


def numeric_value(value, default=0.0):
    if value is None:
        return default
    if isinstance(value, (int, float)):
        return float(value)
    if isinstance(value, dict):
        for preferred in ('text', '30m', '5m', '1h', '12h'):
            if isinstance(value.get(preferred), (int, float)):
                return float(value[preferred])
        for item in value.values():
            if isinstance(item, (int, float)):
                return float(item)
        return default
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


def peak_multiplier(choice, moment):
    if moment is None:
        moment = utc_now()
    weekday = ('mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun')[moment.weekday()]
    for multiplier in choice.get('multipliers') or []:
        days = multiplier.get('days') or []
        if days and weekday not in days:
            continue
        windows = parse_windows(multiplier.get('windows') or [])
        if not windows:
            continue
        if not in_peak(moment, windows):
            continue
        return numeric_value(multiplier.get('factor'), 1.0)
    return 1.0


def list_cost(choice, totals, moment=None):
    price = choice.get('price') or {}
    if choice.get('free') or all(price.get(key) is None for key in ('input', 'cache_read', 'cache_write', 'output')):
        return 0.0
    multiplier = peak_multiplier(choice, moment)
    amount = (totals['input'] * numeric_value(price.get('input'), 0.0)
              + totals['cache_read'] * numeric_value(price.get('cache_read'), 0.0)
              + totals['cache_write'] * numeric_value(price.get('cache_write'), 0.0)
              + totals['output'] * numeric_value(price.get('output'), 0.0))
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
    held_path = out / f'{name}.held.json'
    usage_path = out / f'{name}.usage.json'
    finished = []
    if error_path.is_file():
        try:
            code = json.loads(error_path.read_text()).get('error_code', 'UNKNOWN')
        except (OSError, ValueError):
            code = 'UNKNOWN'
        finished.append((error_path.stat().st_mtime, 'failed', code))
    if held_path.is_file():
        try:
            held = json.loads(held_path.read_text())
            code = f'contract={held.get("contract_status")}, preflight={held.get("preflight")}'
        except (OSError, ValueError):
            code = 'HELD'
        finished.append((held_path.stat().st_mtime, 'held', code))
    elif result_path.is_file():
        state, code = 'done', None
        if usage_path.is_file():
            try:
                usage_data = json.loads(usage_path.read_text())
                contract_status = usage_data.get('contract_status')
                preflight = usage_data.get('preflight')
                if (contract_status and contract_status not in ('PASS', 'NONE_DECLARED')) or preflight not in (None, 'GREEN'):
                    state, code = 'failed', f'contract={contract_status}, preflight={preflight}'
            except (OSError, ValueError):
                pass
        finished.append((result_path.stat().st_mtime, state, code))
    pid_path = out / f'{name}.pid'
    live_pid = None
    live_mtime = None
    if pid_path.is_file():
        try:
            candidate = int(pid_path.read_text().strip())
            if process_alive(candidate):
                live_pid = candidate
                live_mtime = pid_path.stat().st_mtime
        except (OSError, ValueError):
            pass
    if live_pid is not None and (not finished or live_mtime >= max(item[0] for item in finished)):
        print(f'{name}: running (pid {live_pid})')
    elif finished:
        _, state, code = max(finished, key=lambda item: item[0])
        print(f'{name}: {state}' + (f' ({code})' if code else ''))
    else:
        if not pid_path.is_file():
            print(f'{name}: unknown (no pid, result or error in {out})')
            return 1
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


def stream_events(process, events_path, timeout, monitor=None):
    """Read stdout line by line into the queue and the events file; stop at timeout or after the terminal step.

    The optional monitor sees every line while the run is live: a subagent call appears as soon as its tool returns,
    and the monitor watches the child sessions from OpenCode's session table (the run stream itself drops child events).
    """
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
            if monitor is not None:
                monitor.poll()
            if terminal and process.poll() is not None:
                break
            continue
        if line is None:
            break
        if monitor is not None:
            monitor.observe(line)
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


def protected_agent_permission_rules():
    """The same protected rules as protected_path_permissions, in the ordered ruleset an agent entry takes.

    OpenCode's V2 ruleset action for shell commands is "shell"; the last matching rule wins, so an agent's own
    permissions are followed by these denies and cannot re-allow a protected path.
    """
    permissions = protected_path_permissions()
    rules = []
    for action in ('read', 'edit', 'external_directory'):
        for resource, effect in permissions[action].items():
            if effect != 'allow':
                rules.append({'action': action, 'resource': resource, 'effect': effect})
    for resource, effect in permissions['bash'].items():
        if effect != 'allow':
            rules.append({'action': 'shell', 'resource': resource, 'effect': effect})
    return rules


def merged_agent_permission(rules, base=None):
    """Global legacy rules plus an agent ruleset as action -> resource -> effect, for auditing one agent."""
    merged = {action: dict(value) for action, value in (base or protected_path_permissions()).items()}
    for rule in rules:
        action = 'bash' if rule['action'] == 'shell' else rule['action']
        merged.setdefault(action, {})[rule['resource']] = rule['effect']
    return merged


def agent_permission_rules(name, entry, out):
    """read-only scouts deny edit and shell; helpers may edit only <out>/sub/<name>-<n>; protected denies come last."""
    rules = [{'action': 'read', 'resource': '*', 'effect': 'allow'}]
    rules.append({'action': 'edit', 'resource': '*', 'effect': 'deny'})
    if entry.get('permission') == 'scratch':
        rules.append({'action': 'edit', 'resource': str(Path(out) / 'sub' / f'{name}-*' / '**'), 'effect': 'allow'})
    rules.append({'action': 'shell', 'resource': '*', 'effect': 'deny'})
    return rules + protected_agent_permission_rules()


def agent_settings(entry, out):
    return {'description': entry['description'], 'mode': entry['mode'], 'model': model_specification(entry['choice']),
            'permissions': agent_permission_rules(entry['name'], entry, out)}


def scratch_slots(entry):
    return range(1, min(entry['max_parallel'] or DEFAULT_AGENT_SLOTS, MAX_AGENT_SLOTS) + 1)


def subagent_hint(out, roster):
    """The paragraph prepended to the task, like the contract manifest; under SUBAGENT_HINT_WORDS words."""
    entries = roster or []
    if not entries:
        return ''
    roles = ', '.join(f'{entry["name"]} for '
                      + ('reading and searching only' if entry.get('permission') == 'read-only'
                         else 'writing in its own scratch folder')
                      for entry in entries)
    folders = ', '.join(str(Path(out) / 'sub' / f'{entry["name"]}-<n>') for entry in entries)
    return (f'Subagents: call {roles}. Run at most one helper at a time and wait for its report before starting '
            f'another. Subagents write notes only under {folders}; helper-1 is the helper scratch folder. Give each '
            'subagent full context in its prompt, then work on non-overlapping tasks.')


def worker_plugins(document):
    return list(document['handset'].get('worker_plugins') or DEFAULT_WORKER_PLUGINS)


def executable_available(command):
    if not command:
        return False
    executable = str(command[0])
    if os.path.isabs(executable) or '/' in executable:
        return Path(executable).is_file() and os.access(executable, os.X_OK)
    return shutil.which(executable) is not None


def worker_mcp(document):
    """The handset MCP servers; one whose executable is not on PATH is left out with a note."""
    rendered = {}
    for name, server in (document['handset'].get('worker_mcp') or DEFAULT_WORKER_MCP).items():
        server = json.loads(json.dumps(server or {}))
        command = [str(part).replace('<workspace>', str(WORKSPACE)) for part in server.get('command') or []]
        if command:
            server['command'] = command
        if command and not executable_available(command):
            print(f'NOTE: MCP server {name} left out: {command[0]} is not on PATH', file=sys.stderr)
            continue
        rendered[name] = server
    return rendered


def run_config(cwd, state_directory, choice, steps, out=None, roster=None, compaction=None, keep_tokens=None,
               document=None, name=None):
    """The per-run project config and the private config directory that drops the owner's global plugins."""
    out = (Path(out) if out is not None else Path(state_directory)).expanduser().resolve()
    document = document or load_model_profiles()
    roster = default_roster() if roster is None else roster
    compaction = compaction or compaction_agent(document, choice)
    keep = DEFAULT_COMPACTION_KEEP_TOKENS if keep_tokens is None else keep_tokens
    settings = {
        '$schema': 'https://opencode.ai/config.json',
        'model': f'{choice["model"]}#{choice["effort"]}' if choice.get('effort') else choice['model'],
        'compaction': {'auto': choice.get('compaction') != 'never-compact', 'keep': {'tokens': keep}},
        'experimental': {'full_codemode': True},
        'agents': {'build': {'steps': steps}, 'explore': {'disabled': True}, 'general': {'disabled': True},
                   'compaction': {'model': compaction['model']}},
        'permission': protected_path_permissions(),
    }
    for entry in roster:
        settings['agents'][entry['name']] = agent_settings(entry, out)
        for number in scratch_slots(entry):
            (out / 'sub' / f'{entry["name"]}-{number}').mkdir(parents=True, exist_ok=True)
    provider_cfg = {}
    if choice.get('auto_compact_input') and not choice.get('free'):
        # OpenCode auto-compacts near limit.input; free models keep their provider-enforced context limits.
        provider_cfg['models'] = {choice['id']: {'limit': {'input': choice['auto_compact_input']}}}
    if choice.get('native_compaction') and choice.get('compaction') != 'never-compact':
        provider_cfg['settings'] = {'compaction': {'type': 'native'}}
    if provider_cfg:
        settings['providers'] = {choice['provider']: provider_cfg}
    project_config = cwd / '.opencode' / 'opencode.json'
    project_config.parent.mkdir(parents=True, exist_ok=True)
    project_config.write_text(json.dumps(settings, indent=1) + '\n', encoding='utf-8')
    exclude_path(cwd, '.opencode/')
    config_dir_name = f'opencode-config-{name}' if name else 'opencode-config'
    private_directory = state_directory / config_dir_name
    private_directory.mkdir(parents=True, exist_ok=True)
    private_settings = dict(settings)
    private_settings['plugins'] = worker_plugins(document)
    private_settings['mcp'] = {'servers': worker_mcp(document)}
    private_settings['websearch'] = dict(document['handset'].get('worker_websearch') or DEFAULT_WORKER_WEBSEARCH)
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


def task_message_body(prompt_path, manifest, fresh):
    """Prepend ops/FLEET_RULES_WORKER.md on fresh sessions and RESUMED_TASK_HEADER on resumes (fleet_queue parity)."""
    body = message_body(prompt_path, manifest)
    rules = WORKER_RULES.read_text(encoding='utf-8') if WORKER_RULES.is_file() else ''
    return fleet_queue.task_message(body, fresh, rules)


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
                if isinstance(found, str) and found:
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


def retry_after_milliseconds(payload):
    if isinstance(payload, dict):
        for key, value in payload.items():
            if str(key).lower().replace('_', '') == 'retryafterms':
                try:
                    return int(value)
                except (TypeError, ValueError):
                    return None
            found = retry_after_milliseconds(value)
            if found is not None:
                return found
    if isinstance(payload, list):
        for item in payload:
            found = retry_after_milliseconds(item)
            if found is not None:
                return found
    return None


def free_limit_retry_ms(error):
    """retryAfterMs when the provider error is the Zen free tier's account-wide quota."""
    if not error:
        return None
    text = json.dumps(error).lower()
    if 'free-limit' not in text and 'free limit' not in text:
        return None
    return retry_after_milliseconds(error)


def operator_hint():
    return ('Operator login: the operator password is in the file named by GXB_OPERATOR_PASSWORD_FILE. Type it only '
            'into the login form or pipe it to stdin (for example with a command that reads the file); never echo '
            'it, print it, or put its value in a prompt, a log or a report.')


def run_prompt_once(prompt_path, name, choice, cwd, label, timeout, out, state_directory, steps, read_only,
                    session, roster=None, hint='', compaction=None, keep_tokens=None, document=None,
                    operator_password=None, append_transcript=False):
    """One OpenCode process; (outcome dict). Writes events, transcript and error files under the task name."""
    roster = default_roster() if roster is None else roster
    private_directory = run_config(cwd, state_directory, choice, steps, out=out, roster=roster,
                                   compaction=compaction, keep_tokens=keep_tokens, document=document, name=name)
    model_argument = choice['model']
    if choice.get('effort'):
        model_argument += '#' + choice['effort']
    command = [opencode_bin(), 'run', '--model', model_argument, '--format', 'json', '--archived', '--standalone',
               '--title', label, '--auto']
    if read_only:
        command += ['--agent', 'plan']
    if session:
        command += ['--session', session]
    body = prompt_path.read_text(encoding='utf-8')
    command.append(f'{hint}\n\n{body}' if hint else body)
    started = time.monotonic()
    started_milliseconds = int(time.time() * 1000)
    # OpenCode takes its project directory from PWD, not the process cwd.
    # Strip dispatcher-only env vars (OPENCODE_MODELS_PATH is also read by OpenCode CLI itself).
    environment = {**os.environ, 'OPENCODE_CONFIG_DIR': str(private_directory), 'PWD': str(cwd)}
    for dispatcher_env in ('OPENCODE_MODELS_PATH', 'OPENCODE_SETTINGS_PATH', 'OPENCODE_OPENAI_MODELS_PATH'):
        environment.pop(dispatcher_env, None)
    if operator_password:
        environment['GXB_OPERATOR_PASSWORD_FILE'] = str(operator_password)
    try:
        process = subprocess.Popen(command, cwd=str(cwd), stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, text=True, bufsize=1, start_new_session=True,
                                   env=environment)
    except OSError as error:
        write_error(out, name, 'EXIT_NONZERO', f'could not start {opencode_bin()}: {error}', returncode=None)
        return {'ok': False, 'error_code': 'EXIT_NONZERO', 'error_class': 'provider', 'session_id': None,
                'events': '', 'stderr': str(error), 'usage': None, 'answer': ''}

    events_path = out / f'{name}.events.jsonl'
    monitor = ChildSessionMonitor(agent_caps(roster),
                                  lambda root, since: read_child_sessions(root, since), started_milliseconds)
    stream = stream_events(process, events_path, timeout, monitor)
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
    write_transcript(out / f'{name}.transcript.jsonl', events_text, cwd, append=append_transcript)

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
        retry_ms = free_limit_retry_ms(failure)
        write_error(out, name, 'EXIT_NONZERO', str(failure.get('message') or code), provider_error=code,
                    returncode=process.returncode, session_id=session_id, stderr=stderr[-4000:])
        print(f'{name}: provider error {code}', file=sys.stderr)
        exit_code = EXIT_FAILURE
        outcome.update(ok=False, error_code='EXIT_NONZERO',
                       error_class='free-limit' if retry_ms is not None else error_class(failure, stderr))
        outcome['retry_after_ms'] = retry_ms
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

    children = child_usage_rows(session_id, started_milliseconds)
    usage = usage_from_events(events_text, choice, started, exit_code, children=children)
    usage['session_id'] = session_id
    usage['warnings'] = monitor.warnings
    outcome['warnings'] = monitor.warnings
    if usage['tool_calls'] and not usage['codemode']:
        print(f'{name}: WARNING code mode was not used: every tool call was a direct tool, not execute',
              file=sys.stderr)
    for warning in monitor.warnings:
        print(f'{name}: WARNING {warning["code"]}: {warning["message"]}', file=sys.stderr)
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


def merge_agent_rows(first, second):
    rows, order = {}, []
    for row in (first or []) + (second or []):
        key = (row.get('agent'), row.get('model'), row.get('session_id'))
        if key not in rows:
            rows[key] = dict(row)
            order.append(key)
            continue
        for field in ('input', 'output', 'reasoning', 'cache_read', 'cache_write', 'cost'):
            rows[key][field] = round((rows[key].get(field) or 0) + (row.get(field) or 0), 6)
    return [rows[key] for key in order]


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
    merged['agents'] = merge_agent_rows(first.get('agents'), second.get('agents'))
    merged['warnings'] = list(first.get('warnings') or []) + list(second.get('warnings') or [])
    return merged


def run_prompt(prompt_path, name, chain, cwd, label, arguments, out, state_directory, session, fresh):
    """One dispatch along the chain; (outcome). Writes the result, usage and error files.

    The chain is resolved once per task by the caller; a running task is never interrupted. The roster and the
    compaction model follow the chosen model and effort, and a free-limit error marks the whole free pool.
    """
    fallbacks = []
    last_failure = None
    document = arguments.document
    moment = real_time()
    main_choice = chain[0]
    main_effort = main_choice.get('effort') or DEFAULT_EFFORT
    subagents_skipped = None
    if roster_enabled(arguments, document):
        free_choice = subagent_choice(document, main_effort, moment)
        arguments.roster = resolve_roster(document, True, main_effort, moment) if free_choice else []
        if free_choice is None:
            subagents_skipped = 'the free pool is exhausted or empty'
            print(f'{name}: subagents not rendered: {subagents_skipped}', file=sys.stderr)
    else:
        arguments.roster = []
        free_choice = None
    compaction_free = pool_choice(document, 'free', main_effort, moment) if free_choice else None
    arguments.compaction = compaction_agent(document, main_choice, compaction_free or free_choice, moment)
    operator_password = getattr(arguments, 'operator_password_path', None)
    hint = subagent_hint(out, arguments.roster)
    if fresh and operator_password:
        hint = f'{operator_hint()}\n\n{hint}' if hint else operator_hint()
    effective_chain = list(chain)
    waited_peak = False
    position = 0
    while position < len(effective_chain):
        choice = effective_chain[position]
        code, notice = choice_refusal(choice, document)
        if notice:
            print(notice, file=sys.stderr)
        if code:
            fallbacks.append(f'{choice["model"]}: {notice}')
            print(f'{name}: {choice["model"]} refused: {notice}', file=sys.stderr)
            position += 1
            continue
        if choice.get('effort_mapping'):
            print(f'{name}: effort {choice["requested_effort"]} -> {choice["effort"]}: {choice["effort_mapping"]}',
                  file=sys.stderr)
        if choice.get('pool') == 'free' and free_pool_reset(moment) is not None:
            fallbacks.append(f'{choice["model"]}: the free pool is exhausted')
            print(f'{name}: {choice["model"]} skipped: the free pool is exhausted', file=sys.stderr)
            position += 1
            continue
        if not fits_context(choice, prompt_path.stat().st_size):
            fallbacks.append(f'{choice["model"]}: prompt exceeds 50% of its {choice["context"]}-token context')
            print(f'{name}: {choice["model"]} skipped: prompt too large for its context', file=sys.stderr)
            position += 1
            continue
        if choice['peak'] and not arguments.ignore_peak and peak_blocked(choice, moment):
            if any(not later['peak'] for later in effective_chain[position + 1:]):
                fallbacks.append(f'{choice["model"]}: peak hours')
                print(f'{name}: {choice["model"]} refused: peak hours, trying the next model', file=sys.stderr)
                position += 1
                continue
            if not arguments.patient:
                fallbacks.append(f'{choice["model"]}: peak hours')
                print(f'{name}: {choice["model"]} refused: peak hours', file=sys.stderr)
                position += 1
                continue
            if not waited_peak:
                print(f'{name}: peak hours; waiting for off-peak', file=sys.stderr)
                moment = wait_for_peak(False, peak_windows(choice))
                waited_peak = True
                continue
        pool = choice.get('pool') or default_pool_for_provider(choice['provider'])
        print(f'{name}: pool {pool} reason {choice.get("pool_reason") or "explicit"} model {choice["model"]} '
              f'effort {choice.get("effort") or "none"}', file=sys.stderr)
        attempt = 0
        while True:
            with fleet_queue.acquire_worker_slot(pool, arguments.slots):
                outcome = run_prompt_once(prompt_path, name, choice, cwd, label, arguments.timeout, out,
                                          state_directory, arguments.steps, arguments.read_only, session,
                                          roster=getattr(arguments, 'roster', None), hint=hint,
                                          compaction=getattr(arguments, 'compaction', None),
                                          keep_tokens=getattr(arguments, 'keep_tokens', None),
                                          document=document, operator_password=operator_password)
            if outcome['ok']:
                outcome.update(choice=choice, position=position, fallbacks=fallbacks, fresh=fresh,
                               compacted_before=arguments.compacted_before, pool=pool,
                               pool_reason=choice.get('pool_reason'),
                               subagents_enabled=roster_enabled(arguments, document),
                               subagents_skipped=subagents_skipped,
                               operator_login=bool(getattr(arguments, 'operator_login', False)))
                write_result(name, outcome, out, publish_result=False)
                return outcome
            if outcome['error_class'] == 'timeout':
                outcome.update(choice=choice, position=position, fallbacks=fallbacks, fresh=fresh, pool=pool,
                               pool_reason=choice.get('pool_reason'))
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
            if outcome['error_class'] == 'free-limit':
                moment = real_time()
                reset = mark_free_pool_exhausted(outcome.get('retry_after_ms'), moment)
                outcome['free_pool_reset'] = reset.isoformat(timespec='seconds')
                print(f'{name}: free pool exhausted until {outcome["free_pool_reset"]} '
                      f'(provider.free-limit, retryAfterMs {outcome.get("retry_after_ms")})', file=sys.stderr)
                fallbacks.append(f'{choice["model"]}: free pool exhausted until {outcome["free_pool_reset"]}')
                if arguments.route == 'auto' and is_peak(moment) and not arguments.ignore_peak:
                    print(f'{name}: free pool exhausted at peak; waiting for off-peak and using go', file=sys.stderr)
                    moment = wait_for_peak(False)
                    go_chain, problem = resolve_chain('go', document, arguments.effort, moment)
                    if go_chain:
                        effective_chain.extend(go_chain)
                    else:
                        print(f'{name}: the go pool is unavailable: {problem}', file=sys.stderr)
                outcome.update(choice=choice, position=position, fallbacks=fallbacks[:], fresh=fresh, pool=pool,
                               pool_reason=choice.get('pool_reason'))
                last_failure = outcome
                break
            fallbacks.append(f'{choice["model"]}: {outcome["error_code"]} ({outcome["error_class"]})')
            outcome.update(choice=choice, position=position, fallbacks=fallbacks[:], fresh=fresh, pool=pool,
                           pool_reason=choice.get('pool_reason'))
            last_failure = outcome
            break
        print(f'{name}: {choice["model"]} failed; trying the next model', file=sys.stderr)
        position += 1
    if last_failure is not None:
        last_failure['fallbacks'] = fallbacks
        last_failure['subagents_enabled'] = roster_enabled(arguments, document)
        last_failure['subagents_skipped'] = subagents_skipped
        usage = last_failure.get('usage') or {}
        usage.update(model_used=last_failure.get('choice', {}).get('model'),
                     pool=last_failure.get('pool'), pool_reason=last_failure.get('pool_reason'),
                     free_pool_reset=last_failure.get('free_pool_reset'),
                     fallbacks=fallbacks, subagents_enabled=last_failure['subagents_enabled'],
                     subagents_skipped=subagents_skipped)
        write_usage(out, name, usage)
        return last_failure
    write_error(out, name, 'MODEL_REFUSED', 'every model in the chain was refused or failed', model_chain=[
        choice['model'] for choice in effective_chain], fallbacks=fallbacks)
    return {'ok': False, 'error_code': 'MODEL_REFUSED', 'error_class': 'refused', 'session_id': None, 'events': '',
            'answer': '', 'stderr': '', 'usage': None, 'choice': chain[0], 'position': 0, 'fallbacks': fallbacks,
            'fresh': fresh, 'pool': chain[0].get('pool') or default_pool_for_provider(chain[0]['provider']),
            'subagents_enabled': roster_enabled(arguments, document), 'subagents_skipped': subagents_skipped}


def warnings_section(warnings):
    if not warnings:
        return ''
    lines = '\n'.join(f'- {warning["code"]}: {warning["message"]}' for warning in warnings)
    return f'\n\n## Dispatcher warnings\n{lines}\n'


def write_result(name, outcome, out, publish_result=True):
    if publish_result:
        (out / f'{name}.result.md').write_text(outcome['answer'] + warnings_section(outcome.get('warnings')) + '\n',
                                               encoding='utf-8')
    usage = outcome.get('usage') or {}
    usage['model_used'] = outcome['choice']['model']
    usage['fallback_position'] = outcome['position']
    usage['fallbacks'] = outcome['fallbacks']
    usage['fresh'] = outcome['fresh']
    usage['session_id'] = outcome.get('session_id')
    usage['warnings'] = outcome.get('warnings') or []
    usage['pool'] = outcome.get('pool')
    usage['pool_reason'] = outcome.get('pool_reason')
    usage['effort_mapping'] = outcome['choice'].get('effort_mapping')
    usage['free_pool_reset'] = outcome.get('free_pool_reset')
    usage['subagents_enabled'] = bool(outcome.get('subagents_enabled'))
    usage['subagents_skipped'] = outcome.get('subagents_skipped')
    usage['operator_login'] = bool(outcome.get('operator_login'))
    write_usage(out, name, usage)
    print(f'{name}: done ({len(outcome["answer"])} chars) model={outcome["choice"]["model"]} '
          f'pool={outcome.get("pool")} reason={outcome.get("pool_reason")}')
    print(f'{name}: {usage_summary(usage)}')


def answer_with_follow_up(outcome, message, arguments, cwd, out, state_directory, name):
    """One corrective or preflight follow-up in the same session; the answer and usage are merged into the outcome."""
    follow_path = out / f'{name}.followup.prompt'
    follow_path.write_text(message, encoding='utf-8')
    follow = run_prompt_once(follow_path, name, outcome['choice'], cwd, name + '-followup', arguments.timeout,
                             out, state_directory, arguments.steps, arguments.read_only, outcome['session_id'],
                             roster=getattr(arguments, 'roster', None),
                             compaction=getattr(arguments, 'compaction', None),
                             keep_tokens=getattr(arguments, 'keep_tokens', None),
                             document=getattr(arguments, 'document', None),
                             operator_password=getattr(arguments, 'operator_password_path', None),
                             append_transcript=True)
    if not follow.get('ok'):
        if follow.get('usage'):
            append_usage_log(follow['usage'], follow_path, name + '-followup')
        return follow
    outcome['answer'] += '\n\n' + follow['answer']
    outcome['session_id'] = follow.get('session_id') or outcome['session_id']
    outcome['usage'] = merge_usage(outcome.get('usage'), follow.get('usage'))
    outcome['warnings'] = (outcome.get('warnings') or []) + (follow.get('warnings') or [])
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
    tree = Path(manifest['tree']) if (manifest and manifest.get('tree')) else cwd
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
              'fallbacks': outcome.get('fallbacks'), 'session_id': outcome.get('session_id'),
              'pool': outcome.get('pool'), 'pool_reason': outcome.get('pool_reason'),
              'free_pool_reset': outcome.get('free_pool_reset')}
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
              'uncommitted': dirty[:50], 'pool': outcome.get('pool'),
              'pool_reason': outcome.get('pool_reason'), 'free_pool_reset': outcome.get('free_pool_reset')}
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


GENERATED_PROMPT_SUFFIXES = ('.followup.prompt', '.message.prompt')


def queue_prompts(queue_directory):
    return [prompt for prompt in sorted(queue_directory.glob('*.prompt'))
            if not prompt.name.endswith(GENERATED_PROMPT_SUFFIXES)
            and not (queue_directory / f'{task_name(prompt)}.result.md').exists()]


def run_queue(queue_directory, specification, cwd, arguments):
    prompts = queue_prompts(queue_directory)
    if not prompts:
        print(f'{queue_directory}: nothing to run (every *.prompt already has a .result.md)')
        return 0
    print(f'{queue_directory}: {len(prompts)} prompt(s), {arguments.slots} slot(s), model {specification}')
    state_file = queue_directory / 'session.json'
    state = read_state(state_file)
    failures = 0
    with (queue_directory / 'queue.log').open('a', encoding='utf-8') as log:
        for prompt in prompts:
            document = ensure_catalogue_fresh(arguments.document)
            arguments.document = document
            chain, problem = resolve_chain(specification, document, arguments.effort, real_time())
            if problem:
                write_task_error(prompt, {'error_code': 'MODEL_REFUSED', 'error_class': 'refused',
                                          'fallbacks': [problem], 'session_id': None})
                print(f'{prompt.name}: {problem}', file=sys.stderr)
                return EXIT_FAILURE
            arguments.compacted_before = False
            print(f'{task_name(prompt)}: model {chain[0]["model"]} pool {chain[0].get("pool")} '
                  f'reason {chain[0].get("pool_reason")}')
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
            message_path.write_text(task_message_body(prompt, manifest, fresh), encoding='utf-8')
            (queue_directory / f'{task_name(prompt)}.error.json').unlink(missing_ok=True)
            (queue_directory / f'{task_name(prompt)}.held.json').unlink(missing_ok=True)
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
                                                  problems, outcome.get('session_id'),
                                                  review_pool_for_choice(outcome['choice'], outcome['pool']),
                                                  outcome['choice']['model'])
            else:
                preflight = enforce_preflight(prompt, manifest, outcome, arguments, cwd, queue_directory,
                                              queue_directory / 'state', task_name(prompt))
                if preflight not in (None, 'GREEN'):
                    contract_status, problems = 'FAIL', problems + [f'queue preflight {preflight}']
            answer = outcome['answer']
            usage = outcome.get('usage') or {}
            usage.update(contract_systems=manifest['systems'] if manifest else [],
                         contract_revision=manifest.get('revision') if manifest else None,
                         contract_status=contract_status, preflight=preflight,
                         rules_sha256=hashlib.sha256(WORKER_RULES.read_bytes()).hexdigest()[:12])
            write_usage(queue_directory, task_name(prompt), usage)
            (queue_directory / f'{task_name(prompt)}.result.md').write_text(
                answer + warnings_section(outcome.get('warnings')), encoding='utf-8')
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
    agent_totals = {}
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
        for agent_row in row.get('agents') or []:
            agent_key = (agent_row.get('agent') or 'unknown', agent_row.get('model') or 'UNKNOWN')
            agent = agent_totals.setdefault(agent_key, {'runs': 0, 'input': 0, 'output': 0, 'reasoning': 0,
                                                        'cache_read': 0, 'cache_write': 0, 'cost': 0.0})
            agent['runs'] += 1
            for field in ('input', 'output', 'reasoning', 'cache_read', 'cache_write'):
                agent[field] += int(agent_row.get(field) or 0)
            agent['cost'] += float(agent_row.get('cost') or 0)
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
    if agent_totals:
        print('agent model runs input output reasoning cache_read cache_write cost')
        for (agent_name, model), aggregate in sorted(agent_totals.items()):
            print(f'{agent_name} {model} {aggregate["runs"]} {aggregate["input"]} {aggregate["output"]} '
                  f'{aggregate["reasoning"]} {aggregate["cache_read"]} {aggregate["cache_write"]} '
                  f'{round(aggregate["cost"], 6)}')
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


def build_discovered_free(models, previous=None):
    """Every free catalogue model with its fields, new/known/removed against the previous refresh."""
    previous_models = ((previous or {}).get('models') or {})
    discovered = {}
    for full_id, entry in models.items():
        if not model_free(entry):
            continue
        provider, identifier = model_identity(full_id)
        was_removed = (previous_models.get(full_id) or {}).get('status') == 'removed'
        discovered[full_id] = {'id': entry.get('id') or identifier, 'provider': entry.get('provider') or provider,
                               'context': entry.get('context'), 'effort': entry.get('effort') or [],
                               'status': 'new' if full_id not in previous_models or was_removed else 'known'}
    for full_id, entry in previous_models.items():
        if full_id in discovered:
            continue
        discovered[full_id] = {'id': entry.get('id'), 'provider': entry.get('provider'),
                               'context': entry.get('context'), 'effort': entry.get('effort') or [],
                               'status': 'removed'}
    result = {'generated': utc_now().isoformat(timespec='seconds'), 'models': dict(sorted(discovered.items()))}
    result['added'] = sorted(full_id for full_id, entry in discovered.items() if entry['status'] == 'new')
    result['removed'] = sorted(full_id for full_id, entry in discovered.items() if entry['status'] == 'removed')
    return result


def discover_openai_model_ids(binary=None):
    """Discover openai/* model IDs available from the local OpenCode CLI."""
    try:
        completed = subprocess.run([binary or opencode_bin(), 'models'], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        return []
    if completed.returncode != 0:
        return []
    found = []
    for line in completed.stdout.splitlines():
        token = line.strip()
        if token.startswith('openai/') and token not in found:
            found.append(token)
    return sorted(found)


def build_openai_catalogue(zen_models, model_ids):
    """Enrich discovered openai/* models with matching Zen catalogue metadata (no peak windows)."""
    catalogue = {}
    for full_id in sorted(set(model_ids or [])):
        provider, identifier = model_identity(full_id)
        if provider != 'openai' or not identifier:
            continue
        base_id = identifier[:-5] if identifier.endswith('-fast') else identifier
        zen = zen_models.get(f'opencode/{identifier}') or zen_models.get(f'opencode/{base_id}') or {}
        is_gpt6 = base_id.startswith('gpt-6')
        effort = zen.get('effort')
        if effort is None and is_gpt6:
            effort = ['low', 'medium', 'high', 'xhigh', 'max']
        catalogue[full_id] = {
            'provider': 'openai',
            'id': identifier,
            'effort': effort,
            'context': zen.get('context') if zen.get('context') is not None else (1050000 if is_gpt6 else None),
            'input': zen.get('input') if zen.get('input') is not None else (922000 if is_gpt6 else None),
            'output': zen.get('output') if zen.get('output') is not None else (128000 if is_gpt6 else None),
            'price': zen.get('price') or {'input': None, 'cache_read': None, 'cache_write': None, 'output': None},
            'multipliers': [],
            'training': None,
            'zdr': None,
            'recommended_api': zen.get('recommended_api') or ('responses' if is_gpt6 else None),
            'free': False,
        }
    return catalogue


def write_openai_models(models, path=None):
    target = Path(path) if path is not None else OPENAI_MODELS_PATH
    payload = {'generated': utc_now().isoformat(timespec='seconds'),
               'source': 'opencode models + zen metadata',
               'models': dict(sorted(models.items()))}
    atomic_write_text(target, json.dumps(payload, indent=1, sort_keys=True) + '\n')


def refresh_models(path=None, fetch=fetch_models, openai_path=None, discover_openai=None):
    default_target = is_default_models_path(path)
    path = Path(path) if path is not None else MODEL_PROFILES
    document = load_model_profiles(path)
    old_models = {identifier: entry for identifier, entry in document['catalogue']['models'].items()
                  if not identifier.startswith('openai/')}
    previous_discovered = document.get('discovered_free') or {}
    models = {}
    any_fetched = False
    for provider, url in (('opencode-go', GO_MODELS_URL), ('opencode', ZEN_MODELS_URL)):
        provider_models = {}
        try:
            items = fetch(url)
        except Exception as problem:
            print(f'WARNING refresh failed for {provider} ({url}): {problem}; keeping previous entries',
                  file=sys.stderr)
            items = []
        for item in (items or []):
            pair = normalise_catalogue_model(item, provider)
            if pair:
                provider_models[pair[0]] = pair[1]
        if not provider_models:
            preserved = {identifier: entry for identifier, entry in old_models.items()
                         if identifier.startswith(f'{provider}/')}
            if preserved:
                print(f'WARNING {provider} refresh returned no valid models; preserving {len(preserved)} cached entries',
                      file=sys.stderr)
                models.update(preserved)
            else:
                print(f'WARNING {provider} refresh returned no valid models', file=sys.stderr)
        else:
            any_fetched = True
            models.update(provider_models)
    if not models or not any_fetched:
        print(f'WARNING refresh produced no fresh models; refusing to overwrite {path}', file=sys.stderr)
        return EXIT_FAILURE
    added = sorted(set(models) - set(old_models))
    removed = sorted(set(old_models) - set(models))
    changed = sorted(identifier for identifier in set(models) & set(old_models)
                     if models[identifier] != old_models[identifier])
    document['catalogue'] = {'generated': utc_now().isoformat(timespec='seconds'), 'models': models}
    document['discovered_free'] = build_discovered_free(models, previous_discovered)
    for alias, profile in document['handset']['aliases'].items():
        missing = [model for model in profile.get('models') or []
                   if model not in models and not model.startswith('openai/') and not is_glob(model)]
        if missing:
            print(f'WARNING alias {alias} names models missing from the new catalogue: {", ".join(missing)}',
                  file=sys.stderr)
    write_model_profiles(document, path)
    if discover_openai is not None or default_target or openai_path is not None:
        finder = discover_openai or discover_openai_model_ids
        openai_ids = finder()
        if openai_ids:
            openai_models = build_openai_catalogue(models, openai_ids)
            target_openai = Path(openai_path) if openai_path is not None else OPENAI_MODELS_PATH
            write_openai_models(openai_models, target_openai)
            print(f'openai catalogue: {len(openai_models)} models -> {target_openai}')
    print(f'catalogue: {len(models)} models from {GO_MODELS_URL} and {ZEN_MODELS_URL}')
    print(f'added {len(added)}: {" ".join(added) if added else "-"}')
    print(f'removed {len(removed)}: {" ".join(removed) if removed else "-"}')
    print(f'changed {len(changed)}: {" ".join(changed) if changed else "-"}')
    discovered = document['discovered_free']
    print(f'discovered free: {len(discovered["models"])} ({len(discovered["added"])} new, '
          f'{len(discovered["removed"])} removed)')
    print(f'wrote {path}')
    return 0


def missing_catalogue_models(document):
    models = document['catalogue']['models']
    aliases = [model for alias in document['handset']['aliases'].values()
               for model in alias.get('models') or [] if model not in models and not is_glob(model)]
    pools = [model for pool in (document['handset'].get('pools') or {}).values()
             for model in pool.get('models') or [] if model not in models and not is_glob(model)]
    return sorted(set(aliases) | set(pools))


def roster_enabled(parsed, document):
    if getattr(parsed, 'no_subagents', False):
        return False
    if getattr(parsed, 'subagents', False):
        return True
    return bool(document['handset'].get('subagents_enabled'))


def prepare_agents(parsed, document):
    """Validate the handset roster before any run; a refused model is a usage error."""
    try:
        parsed.keep_tokens = compaction_keep_tokens(document)
        if roster_enabled(parsed, document):
            resolve_roster(document, True, DEFAULT_EFFORT, real_time())
    except RosterRefused as error:
        print(f'ROSTER_REFUSED: {error}', file=sys.stderr)
        return EXIT_USAGE
    return 0


def route_of(specification, document):
    if specification in POOL_NAMES:
        return specification
    alias = (document['handset'].get('aliases') or {}).get(specification)
    if isinstance(alias, dict) and alias.get('pool') in POOL_NAMES:
        return alias['pool']
    return None


def operator_password_source(document):
    value = document['handset'].get('operator_password_file') or DEFAULT_OPERATOR_PASSWORD_FILE
    path = Path(value).expanduser()
    return path if path.is_absolute() else WORKSPACE / path


def prepare_operator_login(parsed, document, state_directory):
    """Copy the password file for the worker's environment only; returned path is deleted after the run."""
    if not getattr(parsed, 'operator_login', False):
        return None
    source = operator_password_source(document)
    try:
        payload = source.read_bytes()
    except OSError as error:
        print(f'WARNING operator login source is unreadable: {source} ({error})', file=sys.stderr)
        return None
    target = Path(state_directory) / 'operator_password'
    target.parent.mkdir(parents=True, exist_ok=True)
    target.unlink(missing_ok=True)
    descriptor = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, 'wb') as handle:
        handle.write(payload)
    return target


def remove_operator_login(path):
    if path is None:
        return
    try:
        Path(path).unlink(missing_ok=True)
    except OSError:
        pass


def build_parser():
    parser = argparse.ArgumentParser(description='Run prompt files through the native OpenCode CLI.')
    parser.add_argument('prompt', nargs='?', help='prompt file to send')
    parser.add_argument('--model', default='auto',
                        help='auto (default: go off-peak, free at peak), go, free, openai, an alias from '
                             'ops/opencode_settings.json or provider/model[#effort]')
    parser.add_argument('--effort', help=f'reasoning effort level: {", ".join(EFFORT_LADDER)} (default high)')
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
    parser.add_argument('--subagents', action='store_true',
                        help='render the free scout/helper roster for this run')
    parser.add_argument('--no-subagents', action='store_true',
                        help='render no scout/helper agents (the built-in explore/general agents stay disabled)')
    parser.add_argument('--operator-login', action='store_true',
                        help='copy the harness operator password into <out>/state for this run and export '
                             'GXB_OPERATOR_PASSWORD_FILE; the value never enters a prompt or a log')
    parser.add_argument('--background', action='store_true', help='detach, write <name>.pid and return')
    parser.add_argument('--status', metavar='NAME', help='report running, done or failed for NAME')
    parser.add_argument('--usage', action='store_true', help='print usage totals per model and effort')
    parser.add_argument('--since', metavar='YYYY-MM-DD', help='--usage: rows on or after this date')
    parser.add_argument('--refresh-models', action='store_true', help='rebuild the catalogue from the Go and Zen lists')
    parser.add_argument('--wait', choices=('peak', 'off-peak'), help='block until then and exit, without running')
    parser.add_argument('--allow-free', action='store_true', help='deprecated no-op: free models run without it')
    parser.add_argument('--ignore-peak', action='store_true', help='run a DeepSeek model during peak hours')
    return parser


def free_disk_refusal():
    try:
        budgets = json.loads((WORKSPACE / 'work/WORKSPACE.json').read_text()).get('budgets', {})
    except (OSError, ValueError):
        budgets = {}
    floor_gigabytes = budgets.get('free_disk_floor_gb', DEFAULT_FREE_DISK_FLOOR_GB)
    free_gigabytes = shutil.disk_usage(WORKSPACE).free / 1000 ** 3
    if free_gigabytes >= floor_gigabytes:
        return None
    print(f'refusing to start: {free_gigabytes:.0f} GB free on the workspace disk, below the {floor_gigabytes} GB '
          f'floor (WORKSPACE.json budgets.free_disk_floor_gb); free space with ops/workspace_gc.py first',
          file=sys.stderr)
    return EXIT_FAILURE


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

    refusal = free_disk_refusal()
    if refusal:
        return refusal
    document = load_model_profiles()
    document = ensure_catalogue_fresh(document)
    warn_if_stale()
    refusal = prepare_agents(parsed, document)
    if refusal:
        return refusal
    if parsed.queue:
        return queue_entry(parsed, document)

    if not parsed.prompt:
        parser.error('a prompt file is required')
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
    problem = model_spec_problem(parsed.model, document, parsed.effort)
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    chain, problem = resolve_chain(parsed.model, document, parsed.effort, real_time())
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    parsed.document = document
    parsed.route = route_of(parsed.model, document)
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
    message_path.write_text(task_message_body(prompt_path, manifest, parsed.fresh), encoding='utf-8')

    if parsed.background:
        return launch_background(out, name, arguments_list)
    label = parsed.label or name
    state_directory = out / 'state'
    state_directory.mkdir(parents=True, exist_ok=True)
    (out / f'{name}.error.json').unlink(missing_ok=True)
    (out / f'{name}.held.json').unlink(missing_ok=True)
    parsed.operator_password_path = prepare_operator_login(parsed, document, state_directory)
    try:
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
            status, problems = enforce_contracts(prompt_path, manifest, outcome, parsed, cwd, out, state_directory,
                                                name)
            if status == 'PASS':
                preflight = enforce_preflight(prompt_path, manifest, outcome, parsed, cwd, out, state_directory,
                                              name)
            if preflight not in (None, 'GREEN') and status == 'PASS':
                status, problems = 'FAIL', problems + [f'queue preflight {preflight}']
            contract_manifest.record_dispatch(manifest, fleet_queue.manifest_path(prompt_path), status, problems,
                                              outcome.get('session_id'),
                                              review_pool_for_choice(outcome['choice'], outcome['pool']),
                                              outcome['choice']['model'])
            print(f'{name}: contract {status} preflight {preflight}')
        else:
            preflight = enforce_preflight(prompt_path, manifest, outcome, parsed, cwd, out, state_directory, name)
            if preflight not in (None, 'GREEN'):
                status, problems = 'FAIL', problems + [f'queue preflight {preflight}']
            if preflight is not None:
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
        (out / f'{name}.result.md').write_text(answer + warnings_section(outcome.get('warnings')), encoding='utf-8')
        append_usage_log(usage, prompt_path, label)
        if (manifest and manifest['systems'] and status != 'PASS') or preflight not in (None, 'GREEN'):
            return EXIT_FAILURE
        return 0
    finally:
        remove_operator_login(getattr(parsed, 'operator_password_path', None))


def queue_entry(parsed, document):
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
    problem = model_spec_problem(parsed.model, document, parsed.effort)
    if problem:
        print(problem, file=sys.stderr)
        return EXIT_USAGE
    parsed.document = document
    parsed.route = route_of(parsed.model, document)
    parsed.compacted_before = False
    parsed.resume_session = parsed.session
    parsed.patient = True
    missing = missing_catalogue_models(document)
    if missing:
        print(f'WARNING the catalogue has no entry for: {", ".join(missing)}; --refresh-models runs automatically',
              file=sys.stderr)
    state_directory = queue_directory / 'state'
    state_directory.mkdir(parents=True, exist_ok=True)
    parsed.operator_password_path = prepare_operator_login(parsed, document, state_directory)
    try:
        return run_queue(queue_directory, parsed.model, cwd, parsed)
    finally:
        remove_operator_login(getattr(parsed, 'operator_password_path', None))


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
