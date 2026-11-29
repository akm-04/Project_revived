"""Where the workspace stands, derived from disk facts only: phase workspace, sealed PassMap, backend checkout, checkpoint, tools.

  state.py           print the status (read this first in a new session)
  state.py --write   regenerate every copy of these facts: WORKSPACE_LAYOUT.json "current" and the live "paths" keys, the
                     generated blocks of CLAUDE.md and START_HERE.md, work/LANES.md, lane header blocks,
                     ops/workspace_paths.{json,sh,py}, the work/backend link, and the inputs/ hard links
  state.py --check   exit 1 when any copy is stale (ops/seal_passmap.sh and ops/checkpoint.py run it)

When work/WORKSPACE.json exists the paths come from the registry (ops/workspace_registry.py); otherwise the literals
below are used unchanged. Administrative only: the sealed PassMap selects authority (v2: hot/records/frontier.json;
v1 up to 763: CANONICAL_CURRENT_STATE); this mirrors it.
"""
import hashlib
import json
import os
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import workspace_registry

W = Path(__file__).resolve().parents[1]
V2_ZIP = r'gxb-backend-pass-(\d+)\.0-passmap\.zip'
# Seals written before the completion record existed. Only these named generations may read their sha256 from the
# verification/sha siblings; every later seal needs the completion record written by ops/seal_passmap.sh.
LEGACY_COMPLETE_GENERATIONS = {798}
TESTING_PATHS = {
    'test_runtime': 'tmp/test-databases/dev (PostgreSQL dev cluster, port 55853, user postgres; ops/TESTING_GUIDE.md section 0)',
    'testing_guide': 'ops/TESTING_GUIDE.md (test layers, closure rule D72) with run scripts in ops/testing',
    'virtual_client': 'backend virtualclient/ (nested Go module); runtime inputs, binaries and runs in tmp/virtualclient',
    'android_emulator': 'tmp/android (SDK, AVD gxb30, APK build, run logs); ops/testing/emulator_smoke.sh',
    'recovery_guide': 'inputs/RECOVERY.md (rebuild from inputs/ and checkpoints/ alone)',
    'backend_archives': 'inputs/backend (hard links of the sealed backend zips, with and without Git)',
    'debug_tools': 'inputs/tools (r4 toolchain, virtual client kit, Android emulator bundle)',
    'client_baseline': 'inputs/client_baseline (unmodified base.apk apktool decode + plaintext Lua zips; work/client_baseline is its working copy)',
    'supplemental_v1_repo': 'inputs/Supplimental_Materials/gxb_workshop: main = v1 Flask backend, app_repack, decompiled src; branch v2 (v2 only, own root) = v2 backend with history under backend/, app_repack/patch_game_v2.sh + origin_lua/, split tools (tools/assemble.sh)',
}
CANONICAL = W / 'work/backend_i7c4_full/backend'
BACKEND = CANONICAL
BACKEND_ARCHIVE = r'gxb-backend-v2-.+-p(\d+)-[0-9a-f]{7}-(?:frozen-candidate|working-with-git)\.zip'
BEGIN, END = '<!-- ops/state.py:begin -->', '<!-- ops/state.py:end -->'
HEADER_BEGIN, HEADER_END = '<!-- workspace_sync:begin -->', '<!-- workspace_sync:end -->'
# Side lanes run beside the I-phases with their own workspace, record and checkpoint folder (ops/checkpoint.py --lane).
FALLBACK_LANES = {'audit': ('AUDIT', 'work/audit'), 'asset-recovery': ('ASSET_RECOVERY', 'work/asset_recovery'),
                  'asset-experimental': ('ASSET_EXPERIMENTAL', 'work/asset_experimental')}
LANES = dict(FALLBACK_LANES)


def generation_of(path, pattern):
    match = re.fullmatch(pattern, path.name)
    return int(match.group(1)) if match else None


def phase_of(path):
    """(major, minor) of a phase workspace: i8 -> (8, 0), i8_5 (an inserted phase such as I8.5) -> (8, 5)."""
    match = re.fullmatch(r'i(\d+)(?:_(\d+))?', path.name)
    return (int(match.group(1)), int(match.group(2) or 0)) if match else None


def latest(paths, pattern):
    found = sorted((generation_of(p, pattern), p) for p in paths if generation_of(p, pattern) is not None)
    return found[-1] if found else (None, None)


def git_in(directory, *args):
    return subprocess.check_output(['git', *args], cwd=directory, text=True).strip()


def sha256(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def completion_record(generation):
    return W / 'outputs' / f'gxb-backend-pass-{generation}.0-passmap.complete.json'


def read_json(path):
    """The decoded object, or None when the file is absent or unreadable: a damaged record is never a sealed seal."""
    try:
        return json.loads(Path(path).read_text())
    except (OSError, ValueError):
        return None


def recorded_zip_sha(generation, zip_path):
    """The sha256 a finished seal recorded for its zip: its completion record, or a named legacy generation's sibling."""
    record = completion_record(generation)
    if record.is_file():
        return (read_json(record) or {}).get('sha256')
    if generation not in LEGACY_COMPLETE_GENERATIONS:
        return None
    stem = str(zip_path).removesuffix('.zip')
    verification = Path(stem + '.verification.json')
    if verification.is_file():
        return (read_json(verification) or {}).get('sha256')
    digest_file = Path(stem + '.sha256')
    if digest_file.is_file():
        try:
            return digest_file.read_text().split()[0]
        except OSError:
            return None
    return None


def sealed_zip_generation():
    """(generation, zip) of the newest seal that finished: its zip's sha256 matches its own completion record (or the
    named legacy record). A zip without that record is UNSEALED and never selected."""
    candidates = sorted(((generation_of(path, V2_ZIP), path) for path in W.glob('outputs/gxb-backend-pass-*.0-passmap.zip')
                         if generation_of(path, V2_ZIP) is not None), reverse=True)
    for generation, zip_path in candidates:
        recorded = recorded_zip_sha(generation, zip_path)
        if recorded and zip_path.is_file() and sha256(zip_path) == recorded:
            return generation, zip_path
    return None, None


def sealed_authority():
    """(generation, authority facts) of the newest finished seal: a v2 package in outputs/ or a v1 authority delta."""
    version_two, _ = sealed_zip_generation()
    version_one, delta = latest((W / 'work/i7c4c').glob('*_AUTHORITY_*_DELTA.json'), r'[A-Z0-9]+_AUTHORITY_(\d+)_DELTA\.json')
    if version_two and (version_one is None or version_two > version_one):
        records = W / f'work/authority_p{version_two}/hot/records'
        frontier = json.loads((records / 'frontier.json').read_text())
        backend = json.loads((records / 'backend.json').read_text())
        stage_shard = json.loads((records.parent / 'ROUTES.json').read_text())['nodes'][frontier['stage']]
        stage_status = json.loads((records.parent / stage_shard).read_text())['nodes'][frontier['stage']]['status']
        return version_two, dict(
            delta=None, restore=f'.toolchain/bin/python3 -B work/authority_p{version_two}/hot/tools/passmap_maintain.py restore '
                                f'--bundle outputs/gxb-backend-pass-{version_two}.0-passmap.zip --destination <dir>',
            frontier=dict(pass_id=f'{version_two}.0', node=frontier['node'], stage=frontier['stage'], step=frontier['step'],
                          status=f"{frontier['stage']} {stage_status}", next_action=frontier['next_action']),
            working_archive=None, working_head=backend['head'])
    if version_one is None:
        sys.exit('no finished seal in outputs/ (a zip without a completion record is UNSEALED)')
    state = json.loads((W / f'work/authority_p{version_one}/hot/00_PASSMAP/CANONICAL_CURRENT_STATE.json').read_text())
    lifecycle = state['phase_lifecycle']
    working = state['artifacts']['backend_latest_working']
    return version_one, dict(
        delta=rel(delta), restore=f'.toolchain/bin/python3 -B work/i7c4c/scripts/restore_full4_authority.py --base-authority work/authority_p724 --work work/i7c4c --destination <dir> --metadata {delta.name}',
        frontier=dict(pass_id=state['pass'], node=lifecycle['current_node'], stage=lifecycle['current_internal_stage'], step=lifecycle['current_step'],
                      status=state['status'], next_action=state['next_action']),
        working_archive=working.get('archive') or working.get('artifact'), working_head=working.get('git_head') or working.get('git', {}).get('working_head'))


def current_registry(root=None):
    """The loaded registry at root, or None when it is not seeded (fallback mode)."""
    root = Path(root or W)
    if not (root / 'work/WORKSPACE.json').is_file():
        return None
    return workspace_registry.load(root)


def registry_or_exit(root=None):
    try:
        return current_registry(root)
    except workspace_registry.RegistryError as error:
        sys.exit(f'workspace registry invalid: {error}')


def sealed_backend_facts(authority):
    record = read_json(W / f'work/authority_p{authority}/hot/records/backend.json') or {}
    return dict(head=record.get('head'), branch=record.get('branch'), version=record.get('version'),
                migration_head=record.get('migration_head'), repository=record.get('repository'),
                clean=not record.get('uncommitted_changes'))


def live_stage(phase_directory, pass_id):
    """The current phase's FRONTIER.json (R3-17/18); the sealed frontier is a separate fact."""
    frontier = read_json(phase_directory / 'passmap/inputs/FRONTIER.json')
    if frontier is None:
        return None
    stages = read_json(phase_directory / 'passmap/inputs/STAGES.json') or {}
    status = (stages.get(frontier.get('stage')) or {}).get('status')
    return dict(pass_id=pass_id, node=frontier.get('node'), stage=frontier.get('stage'), step=frontier.get('step'),
                status=f"{frontier.get('stage')} {status}" if status else None,
                next_action=frontier.get('next_action'), summary=frontier.get('summary'))


def working_stage(facts):
    """The stage the contract tools work on: the current phase's FRONTIER stage in registry mode (R3-17/18), the
    sealed frontier in fallback mode (today's behaviour). A registry-mode workspace with no live stage refuses
    instead of working on the sealed stage nobody is building."""
    if facts.get('backend', {}).get('integration_tree'):
        stage = (facts.get('live_stage') or {}).get('stage')
        if not stage:
            phase = facts.get('phase_workspace', {}).get('path')
            sys.exit(f'registry mode: {phase} FRONTIER.json missing or has no stage')
        return stage
    return facts['frontier']['stage']


def _checkpoint_facts(record):
    checkpoint = read_json(record) or {}
    path = Path(checkpoint['path']) if checkpoint.get('path') else None
    return dict(record=rel(record), id=checkpoint.get('checkpoint_id'),
                path=rel(path) if path and path.is_absolute() else (str(path) if path else None),
                sha256=checkpoint.get('sha256'), command='.toolchain/bin/python3 -B ops/checkpoint.py <lane> [<slug>]')


def facts():
    registry = registry_or_exit(W)
    sealed, authority_facts = sealed_authority()
    zipped, zip_path = latest(W.glob('outputs/gxb-backend-pass-*.0-passmap.zip'), V2_ZIP)
    sealed_zip_path = W / f'outputs/gxb-backend-pass-{sealed}.0-passmap.zip' if sealed else None
    if registry is not None:
        return registry_facts(registry, sealed, authority_facts, zipped, zip_path, sealed_zip_path)
    return fallback_facts(sealed, authority_facts, zipped, zip_path, sealed_zip_path)


def fallback_facts(sealed, authority_facts, zipped, zip_path, sealed_zip_path):
    """Today's literals, unchanged: used until work/WORKSPACE.json is seeded."""
    authority = W / f'work/authority_p{sealed}'
    phase_number, phase_dir = max((phase_of(p), p) for p in W.glob('work/i*') if p.is_dir() and phase_of(p))
    phase = 'I' + '_'.join(str(part) for part in phase_number if part)
    checkpoint_record = W / f'work/LATEST_{phase}_CHECKPOINT.json'
    backend = W / 'work/backend_i7c4_full/backend'
    return dict(
        rule='Generated by ops/state.py --write from disk facts; never edit by hand. The sealed PassMap selects authority.',
        phase_workspace=dict(phase=phase, path=rel(phase_dir), handoff=rel(phase_dir / 'START_HERE.md'), scripts=rel(phase_dir / 'scripts')),
        passmap=_passmap_facts(sealed, authority, sealed_zip_path, zipped, zip_path, authority_facts),
        frontier=authority_facts['frontier'],
        live_stage=live_stage(phase_dir, f'{sealed}.0'),
        sealed_backend=sealed_backend_facts(sealed),
        backend=_backend_facts(backend, authority_facts),
        checkpoint=_checkpoint_facts(checkpoint_record),
        lanes={name: lane_facts(node, path) for name, (node, path) in FALLBACK_LANES.items()},
        tools=_tools_facts())


def registry_facts(registry, sealed, authority_facts, zipped, zip_path, sealed_zip_path):
    workspace = registry.workspace
    roadmap = workspace['roadmap']
    phase, phase_dir = roadmap['phase'], W / roadmap['phase_folder']
    authority = W / f'work/authority_p{sealed}'
    roadmap_lane = registry.lane(roadmap['lane'])
    record = W / (roadmap_lane.series[0].record if roadmap_lane.series else f'work/LATEST_{phase}_CHECKPOINT.json')
    tree = W / workspace['backend']['integration_tree']
    sealed_backend = sealed_backend_facts(sealed)
    backend = dict(path=rel(tree), head=sealed_backend['head'], branch=sealed_backend['branch'],
                   clean=sealed_backend['clean'], version=sealed_backend['version'],
                   migration_high_water=sealed_backend['migration_head'],
                   sealed_working_archive=authority_facts['working_archive'],
                   sealed_working_head=authority_facts['working_head'],
                   integration_tree=rel(tree), integration_branch=workspace['backend']['integration_branch'])
    return dict(
        rule='Generated by ops/state.py --write from disk facts; never edit by hand. The sealed PassMap selects authority.',
        phase_workspace=dict(phase=phase, path=rel(phase_dir), handoff=rel(W / roadmap_lane.folder / 'HANDOFF.md'),
                             scripts=rel(phase_dir / 'scripts')),
        passmap=_passmap_facts(sealed, authority, sealed_zip_path, zipped, zip_path, authority_facts),
        frontier=authority_facts['frontier'],
        live_stage=live_stage(phase_dir, f'{sealed}.0'),
        sealed_backend=sealed_backend,
        backend=backend,
        checkpoint=_checkpoint_facts(record),
        lanes={name: lane_facts_for(registry, node, path) for name, (node, path) in registry.lane_map().items()},
        lane_series=lane_series_facts(registry),
        tools=_tools_facts())


def _passmap_facts(sealed, authority, sealed_zip_path, zipped, zip_path, authority_facts):
    prepared, _ = latest(W.glob('work/authority_p*'), r'authority_p(\d+)')
    return dict(sealed_generation=sealed, sealed_authority=rel(authority),
                sealed_delta=authority_facts['delta'], restore=authority_facts['restore'],
                sealed_zip=rel(sealed_zip_path) if sealed_zip_path and sealed_zip_path.is_file() else None,
                latest_zip=rel(zip_path) if zip_path else None, latest_zip_generation=zipped,
                zip_is_current=zipped == sealed, unsealed_generation=zipped if zipped is not None and zipped != sealed else None,
                prepared_unsealed=rel(W / f'work/authority_p{prepared}') if prepared and prepared > sealed else None)


def _backend_facts(backend, authority_facts):
    migrations = sorted(p.name for p in (backend / 'migrations').glob('*.sql')) if (backend / 'migrations').is_dir() else []
    return dict(path=rel(backend), head=git_in(backend, 'rev-parse', 'HEAD'), branch=git_in(backend, 'rev-parse', '--abbrev-ref', 'HEAD'),
                clean=not git_in(backend, 'status', '--porcelain'),
                version=(backend / 'VERSION').read_text().strip() if (backend / 'VERSION').is_file() else None,
                migration_high_water=migrations[-1] if migrations else None,
                sealed_working_archive=authority_facts['working_archive'], sealed_working_head=authority_facts['working_head'])


def _tools_facts():
    return dict(toolchain=rel(Path(os.path.realpath(W / '.toolchain'))), python='.toolchain/bin/python3',
                seal='ops/seal_passmap.sh <generation> <phase>')


def lane_facts(node, path):
    record = W / f'work/LATEST_{node}_CHECKPOINT.json'
    checkpoint = read_json(record) or {}
    return dict(path=path, handoff=f'{path}/START_HERE.md', record=rel(record), id=checkpoint.get('checkpoint_id'),
                sha256=checkpoint.get('sha256'))


def lane_series_facts(registry):
    """Each lane once, with every series' last checkpoint (the asset lane has two)."""
    return [dict(name=lane.name, handoff=f'{lane.folder}/START_HERE.md',
                 series=[dict(prefix=item.prefix, node=item.node, id=item.last_checkpoint(W)) for item in lane.series])
            for lane in registry.lanes]


def lane_facts_for(registry, node, path):
    records = {series.node: series.record for _, series in registry.all_series()}
    record = W / records.get(node, f'work/LATEST_{node}_CHECKPOINT.json')
    checkpoint = read_json(record) or {}
    return dict(path=path, handoff=f'{path}/START_HERE.md', record=rel(record), id=checkpoint.get('checkpoint_id'),
                sha256=checkpoint.get('sha256'))


def rel(path):
    return str(Path(path).relative_to(W))


def backend_line(b, dirty):
    sealed = f"{b['branch']} {(b['head'] or '')[:7]}{dirty}, {b['version']}, migration {str(b['migration_high_water'])[:5]}"
    if b.get('integration_tree'):
        return f"Backend: sealed {sealed}; integration tree {b['integration_tree']} on {b['integration_branch']}."
    return f"Backend: {b['path']} {sealed}."


def side_lanes(f):
    if f.get('lane_series'):
        return '; '.join(
            f"{lane['name']} {lane['handoff']}, latest checkpoint " +
            ', '.join(f"{item['prefix']} {item['id'] or 'none'}" for item in lane['series'])
            for lane in f['lane_series'])
    return '; '.join(f"{name} {lane['handoff']}, latest checkpoint {lane['id'] or 'none'}"
                     for name, lane in f['lanes'].items())


def summary(f):
    p, b, c, fr = f['passmap'], f['backend'], f['checkpoint'], f['frontier']
    dirty = '' if b['clean'] else ' (DIRTY)'
    unsealed = f"; prepared but unsealed: {p['prepared_unsealed']}" if p['prepared_unsealed'] else ''
    if p['zip_is_current']:
        zip_note = p['latest_zip']
    elif p['unsealed_generation'] is not None:
        zip_note = f"{p['latest_zip']} (UNSEALED generation {p['unsealed_generation']}: no completion record with a matching sha256)"
    else:
        zip_note = f"{p['latest_zip']} (older than the sealed generation)"
    live = f['live_stage'] or {}
    return '\n'.join([
        f"Phase workspace: {f['phase_workspace']['path']} (handoff {f['phase_workspace']['handoff']}).",
        f"Sealed PassMap: owned {p['sealed_generation']} at {p['sealed_authority']}; frontier {fr['node']}/{fr['stage']}/{fr['step']}, status {fr['status']}{unsealed}.",
        f"Live stage: {live.get('stage')}/{live.get('step')}, status {live.get('status')}." if live else 'Live stage: none (phase FRONTIER.json missing).',
        f"Latest sealed PassMap zip: {zip_note}.",
        backend_line(b, dirty),
        f"Latest checkpoint: {c['id']} {c['sha256']}." if c['id'] else 'Latest checkpoint: none for this phase yet.',
        'Side lanes (checkpoint with ops/checkpoint.py <lane> [<slug>]): ' + side_lanes(f) + '.',
        f"Tools: {f['tools']['python']}; seal with {f['tools']['seal']}; checkpoint with {c['command']}; status with .toolchain/bin/python3 -B ops/workspace_sync.py --status.",
    ])


def block(text, f):
    generated = f'{BEGIN}\n{summary(f)}\n{END}'
    if BEGIN in text:
        return re.sub(re.escape(BEGIN) + '.*?' + re.escape(END), lambda _: generated, text, flags=re.S)
    return text.rstrip('\n') + '\n\n' + generated + '\n'


def header_block(text, lane):
    generated = f'{HEADER_BEGIN}\n' + lane_header(lane) + f'\n{HEADER_END}'
    if HEADER_BEGIN in text:
        return re.sub(re.escape(HEADER_BEGIN) + '.*?' + re.escape(HEADER_END), lambda _: generated, text, flags=re.S)
    return generated + '\n\n' + text


def lane_header(lane):
    series = ', '.join(f"{item.prefix}/{item.node} (last {item.last_checkpoint(W) or 'none'})" for item in lane.series)
    leads = ', '.join(entry.get('who', '?') for entry in lane.leads) or 'none'
    return f"**{lane.name}** lane ({lane.kind}) — folder `{lane.folder}`; leads {leads}; series {series}; generated by ops/workspace_sync.py --write, never edit."


def lanes_markdown(registry):
    lines = ['# Lanes', '',
             'Generated by ops/workspace_sync.py --write; never edit by hand. Structure lives in work/WORKSPACE.json and',
             'each lane\'s LANE.json (RULES.md:9).', '',
             '| lane | folder | kind | START_HERE | HANDOFF | QUEUE | series | leads | last checkpoint |',
             '|---|---|---|---|---|---|---|---|---|']
    for lane in registry.lanes:
        series = ', '.join(f"{item.prefix}/{item.node} (last {item.last_checkpoint(W) or 'none'})" for item in lane.series)
        leads = ', '.join(entry.get('who', '?') for entry in lane.leads) or 'none'
        lines.append(f"| {lane.name} | {lane.folder} | {lane.kind} | {lane.folder}/START_HERE.md | {lane.folder}/HANDOFF.md | "
                     f"{lane.folder}/QUEUE.md | {series} | {leads} | {', '.join(item.last_checkpoint(W) or 'none' for item in lane.series)} |")
    return '\n'.join(lines) + '\n'


def dynamic_paths(f, registry):
    paths = {}
    if f['passmap']['sealed_zip']:
        paths['sealed_passmap'] = f['passmap']['sealed_zip']
        paths['authority_work_base'] = f"work/authority_p{f['passmap']['sealed_generation']}"
    paths['working_backend'] = f['backend']['path']
    paths['current_handoff'] = f['phase_workspace']['handoff']
    cluster = registry.workspace['test_cluster']
    paths['test_runtime'] = f"{cluster['dir']} (PostgreSQL dev cluster, port {cluster['port']}, user postgres; ops/TESTING_GUIDE.md section 0)"
    return paths


def paths_values(f, registry):
    backend = registry.workspace['backend']
    cluster = registry.workspace['test_cluster']
    return dict(W=str(W), CANONICAL=str(W / backend['canonical_repo']), INTEGRATION_TREE=str(W / backend['integration_tree']),
                INTEGRATION_BRANCH=backend['integration_branch'], SEALED_HEAD=f['sealed_backend']['head'],
                PHASE=registry.workspace['roadmap']['phase'], PHASE_DIR=str(W / registry.workspace['roadmap']['phase_folder']),
                TEST_PGHOST=str(W / cluster['dir']), TEST_PGPORT=cluster['port'],
                LANES=registry.lane_folders(), PREFIXES=registry.prefixes())


def under_w(value):
    """The path relative to W, or None when it lies outside the workspace."""
    try:
        return Path(value).relative_to(W)
    except ValueError:
        return None


def _paths_python(f, registry):
    values = paths_values(f, registry)
    lines = ['"""Generated by ops/workspace_sync.py --write; never edit by hand. Workspace paths for tools and scripts."""',
             'from pathlib import Path', '', 'W = Path(__file__).resolve().parents[1]']
    for name in ('CANONICAL', 'INTEGRATION_TREE', 'PHASE_DIR', 'TEST_PGHOST'):
        relative = under_w(values[name])
        if relative is None:
            lines.append(f'{name} = Path({values[name]!r})')
        else:
            lines.append(f'{name} = W / {str(relative)!r}')
    lines.append(f"INTEGRATION_BRANCH = {values['INTEGRATION_BRANCH']!r}")
    lines.append(f"SEALED_HEAD = {values['SEALED_HEAD']!r}")
    lines.append(f"PHASE = {values['PHASE']!r}")
    lines.append(f"TEST_PGPORT = {values['TEST_PGPORT']!r}")
    lines.append(f"LANES = {values['LANES']!r}")
    lines.append(f"PREFIXES = {values['PREFIXES']!r}")
    return '\n'.join(lines) + '\n'


def _paths_json(f, registry):
    return json.dumps(paths_values(f, registry), indent=2, ensure_ascii=False) + '\n'


def _paths_shell(f, registry):
    values = paths_values(f, registry)
    lines = ['# Generated by ops/workspace_sync.py --write; defaults only: an exported value wins.', '']
    lines.append(f': "${{GXB_W:={values["W"]}}}"')
    for variable, key in (('GXB_BACKEND', 'INTEGRATION_TREE'), ('GXB_CANONICAL', 'CANONICAL'),
                          ('GXB_PHASE_DIR', 'PHASE_DIR'), ('GXB_TEST_PGHOST', 'TEST_PGHOST')):
        relative = under_w(values[key])
        if relative is None:
            lines.append(f': "${{{variable}:={values[key]}}}"')
        else:
            lines.append(f': "${{{variable}:=$GXB_W/{relative}}}"')
    lines.append(f': "${{GXB_SEALED_HEAD:={values["SEALED_HEAD"]}}}"')
    lines.append(f': "${{GXB_TEST_PGPORT:={values["TEST_PGPORT"]}}}"')
    lines.append('export GXB_W GXB_BACKEND GXB_CANONICAL GXB_SEALED_HEAD GXB_PHASE_DIR GXB_TEST_PGHOST GXB_TEST_PGPORT')
    return '\n'.join(lines) + '\n'


def targets(f):
    registry = registry_or_exit(W)
    if registry is None:
        return fallback_targets(f)
    return registry_targets(f, registry)


def fallback_targets(f):
    layout = json.loads((W / 'WORKSPACE_LAYOUT.json').read_text())
    layout['current'] = f
    layout['paths'].update(current_handoff=f['phase_workspace']['handoff'], working_backend=f['backend']['path'], **TESTING_PATHS)
    if f['passmap']['sealed_zip']:
        layout['paths'].update(sealed_passmap=f['passmap']['sealed_zip'], authority_work_base=f'work/authority_p{f["passmap"]["sealed_generation"]}')
    out = {W / 'WORKSPACE_LAYOUT.json': json.dumps(layout, indent=2, ensure_ascii=False) + '\n'}
    for name in ['CLAUDE.md', 'START_HERE.md']:
        out[W / name] = block((W / name).read_text(), f)
    return out


def registry_targets(f, registry):
    layout = json.loads(json.dumps(registry.workspace.get('layout', {})))
    layout['current'] = f
    layout.setdefault('paths', {}).update(dynamic_paths(f, registry))
    out = {W / 'WORKSPACE_LAYOUT.json': json.dumps(layout, indent=2, ensure_ascii=False) + '\n'}
    for name in ['CLAUDE.md', 'START_HERE.md']:
        out[W / name] = block((W / name).read_text(), f)
    out[W / 'work/LANES.md'] = lanes_markdown(registry)
    for lane in registry.lanes:
        for name in ('START_HERE.md', 'HANDOFF.md'):
            path = W / lane.folder / name
            if path.is_file():
                out[path] = header_block(path.read_text(), lane)
    out[W / 'ops/workspace_paths.json'] = _paths_json(f, registry)
    out[W / 'ops/workspace_paths.py'] = _paths_python(f, registry)
    out[W / 'ops/workspace_paths.sh'] = _paths_shell(f, registry)
    return out


def wanted_links(f):
    """inputs/ copies of the newest sealed outputs: hard links, so a backup of inputs/ holds the bytes and survives a lost outputs/."""
    wanted = {W / 'inputs/memory_bank': [W / f['passmap']['sealed_zip']] if f['passmap']['sealed_zip'] else []}
    archives = [(generation_of(p, BACKEND_ARCHIVE), p) for p in W.glob('outputs/gxb-backend-v2-*.zip') if generation_of(p, BACKEND_ARCHIVE) is not None]
    newest = max((generation for generation, _ in archives), default=None)
    wanted[W / 'inputs/backend'] = sorted(p for generation, p in archives if generation == newest)
    return wanted


def link_targets():
    """{work/backend: relative target} from the registry; nothing in fallback mode."""
    registry = registry_or_exit(W)
    if registry is None:
        return {}
    backend = registry.workspace['backend']
    link = W / backend['link']
    target = W / backend['integration_tree']
    return {link: os.path.relpath(target, link.parent)}


def managed_links(directory):
    """Symlinks (the pre-769 form) and hard links of an outputs/ file; real supplied archives such as the pinned 724 base stay."""
    def linked(p):
        source = W / 'outputs' / p.name
        return p.is_symlink() or (source.is_file() and os.path.samefile(p, source))
    return [p for p in directory.glob('gxb-backend-*.zip') if linked(p)]


def link_stale(targets_links):
    problems = []
    for link, target in targets_links.items():
        if not link.is_symlink():
            problems.append(f'{link.name} is not a symlink to {target}')
        elif os.readlink(link) != target:
            problems.append(f'{link.name} points at {os.readlink(link)}, expected {target}')
    return problems


def stale(f):
    found = [rel(p) for p, text in targets(f).items() if not p.is_file() or p.read_text() != text]
    for directory, sources in wanted_links(f).items():
        current = sorted(p.name for p in managed_links(directory) if not p.is_symlink())
        if current != sorted(source.name for source in sources) or any((directory / s.name).is_symlink() for s in sources):
            found.append(rel(directory) + ' links')
    found.extend(link_stale(link_targets()))
    return found


def write(f, acquire_lock=True):
    registry = registry_or_exit(W)
    if registry is not None and acquire_lock:
        with workspace_registry.lock('workspace', 'state', 600, W):
            write(f, acquire_lock=False)
        return
    for p, text in targets(f).items():
        workspace_registry.atomic_write_text(p, text)
    for directory, sources in wanted_links(f).items():
        directory.mkdir(parents=True, exist_ok=True)
        for p in managed_links(directory):
            p.unlink()
        for source in sources:
            destination = directory / source.name
            destination.unlink(missing_ok=True)
            os.link(source, destination)
    for link, target in link_targets().items():
        workspace_registry.atomic_symlink(link, target)


def _apply_import_registry():
    """BACKEND and LANES are the registry's when it is seeded, so existing callers mean the integration tree."""
    global BACKEND, LANES
    try:
        registry = current_registry(W)
    except workspace_registry.RegistryError:
        return
    if registry is None:
        return
    BACKEND = W / registry.workspace['backend']['integration_tree']
    LANES = registry.lane_map()


_apply_import_registry()


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    mode = argv[0] if argv else ''
    if mode in ('-h', '--help'):
        print(__doc__)
        return 0
    if mode not in ('', '--write', '--check'):
        print('state.py: usage: state.py [--write|--check]', file=sys.stderr)
        return 2
    current = facts()
    if mode == '--write':
        write(current)
    problems = stale(current)
    print(summary(current))
    if problems:
        print('STALE: ' + ', '.join(problems))
    return 1 if mode in ('--check', '--write') and problems else 0


if __name__ == '__main__':
    sys.exit(main())
