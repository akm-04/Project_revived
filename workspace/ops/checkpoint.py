"""Restore-tested working checkpoint of one lane series (WORKING_RECOVERY_NOT_AUTHORITY).

  checkpoint.py <lane> [<slug>] [--series P] [--by WHO] [--handoff FILE]
  checkpoint.py <tag>                          legacy: the tag's prefix picks main/r, repair/rp, asset/ar|x, audit/a
  checkpoint.py <tag> --lane asset-recovery|asset-experimental   legacy side-lane form
  checkpoint.py <tag> --audit                  legacy auditor form

Registry mode (work/WORKSPACE.json present) numbers the tag per series: <prefix><n>-<slug>, where n is one past the
highest number in checkpoints/active/<node>, checkpoints/old/<node> and the series record; an explicit number in a
legacy tag must equal it. Fallback mode (no registry) keeps today's behaviour: the tag is used as given.

Every checkpoint runs workspace_sync --ensure first, holds lane-<lane>.lock, writes each series record PENDING before
packing and finalises it afterwards, restores the result into scratch, and bundles every ref not in the sealed head.
Unsealed backend commits live only in the canonical repository's .git, so the bundle is cut from canonical_repo.
Restore: `git -C <backend> fetch <bundle> 'refs/*:refs/*'`. Never authority, acceptance or a gate.
"""
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path
from typing import NoReturn

W = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(W / 'work/workspace_tools'))
sys.path.insert(0, str(W / 'ops'))
from checkpoint_layout import checkpoint_paths, rotate
import state
import workspace_registry
import workspace_sync

TAG = re.compile(r'[a-z]+\d+(?:-[a-z0-9]+)*')
TAG_PARTS = re.compile(r'([a-z]+)(\d+)(?:-([a-z0-9]+(?:-[a-z0-9]+)*))?')
SLUG = re.compile(r'[a-z0-9]+(?:-[a-z0-9]+)*')
OPEN_STATUSES = ('OPEN', 'IN-PROGRESS')
LEGACY_SERIES = {'asset-recovery': ('asset', 'ar'), 'asset-experimental': ('asset', 'x'), 'audit': ('audit', 'a')}
LAYOUT_FILES = ('WORKSPACE_LAYOUT.json', 'CLAUDE.md', 'START_HERE.md')
REQUIRED_RULES = ('RULES.md', 'work/RULINGS.md')


class Refusal(Exception):
    """A one-line refusal: nothing was written."""


def refuse(message) -> NoReturn:
    raise Refusal(message)


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def run(args):
    result = subprocess.run([str(a) for a in args], text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    return json.loads(result.stdout)


def canonical_repository():
    """The repository a bundle is cut from: the registry's canonical_repo, or today's literal before seeding."""
    registry = state.registry_or_exit(W)
    return W / registry.workspace['backend']['canonical_repo'] if registry is not None else W / 'work/backend_i7c4_full/backend'


def bundle_excluded_head(facts):
    """The head a bundle excludes: the sealed backend head in registry mode (R3-4), today's backend head in fallback."""
    return facts['sealed_backend']['head'] if facts.get('backend', {}).get('integration_tree') else facts['backend']['head']


def backend_bundle(out, sealed_head):
    repository = canonical_repository()
    bundle = out.with_suffix('.bundle')
    subprocess.run(['git', '-C', repository, 'bundle', 'create', bundle, '--all', '--not', sealed_head], check=True, capture_output=True)
    subprocess.run(['git', '-C', repository, 'bundle', 'verify', bundle], check=True, capture_output=True)
    return dict(path=str(bundle.relative_to(W)), sha256=sha(bundle), excludes=sealed_head,
                restore=f"git -C {repository.relative_to(W)} fetch {bundle.relative_to(W)} 'refs/*:refs/*'")


def sealed_base(facts):
    """(generation, zip) of the finished seal a checkpoint restores from; a newer zip without a completion record is
    UNSEALED and never becomes the base (PROVENANCE_AND_COVERAGE_V1)."""
    generation, sealed_zip = facts['passmap']['sealed_generation'], facts['passmap']['sealed_zip']
    if not generation or not sealed_zip or not (W / sealed_zip).is_file():
        sys.exit('checkpoint refused: no finished seal (a zip without a completion record is UNSEALED)')
    return generation, W / sealed_zip


def binding(tag, facts, parent, series=None):
    _, sealed_zip = sealed_base(facts)
    value = dict(
        schema_version=2, checkpoint_id=tag, role='WORKING_RECOVERY_NOT_AUTHORITY',
        rule='Does not supersede sealed authority, accept a candidate, authorize a node or satisfy a gate; reconcile at the next normal seal.',
        lineage=dict(parent_checkpoint=parent.get('checkpoint_id'), parent_sha256=parent.get('sha256')),
        facts=facts, sealed_zip_sha256=sha(sealed_zip),
        toolchain_manifest_sha256=sha(W / '.toolchain/TOOLCHAIN_MANIFEST.json'))
    if series is not None:
        value['series'] = series
    return value


def queue_rows(path):
    if not path.is_file():
        return []
    rows = []
    for line in path.read_text().splitlines():
        if not line.startswith('|'):
            continue
        cells = [cell.strip() for cell in line.strip().strip('|').split('|')]
        if len(cells) != 6 or cells[0] == 'id' or set(cells[0]) <= set('-:'):
            continue
        rows.append(cells)
    return rows


def tag_number(name, prefix):
    match = re.fullmatch(rf'gxb1-[a-z0-9_-]+?-{re.escape(prefix)}(\d+)'
                         r'(?:-[a-z0-9]+(?:-[a-z0-9]+)*)?-cumulative-checkpoint\.zip', name)
    return int(match.group(1)) if match else None


def checkpoint_number(checkpoint_id, prefix):
    match = re.match(re.escape(prefix) + r'(\d+)(?:-|$)', checkpoint_id or '')
    return int(match.group(1)) if match else None


def node_directories(pattern):
    directories = []
    for tier in ('active', 'old'):
        base = W / 'checkpoints' / tier
        if base.is_dir():
            directories.extend(path for path in sorted(base.glob(pattern)) if path.is_dir())
    return directories


def next_number(record, node, prefix, history_nodes=()):
    """One past every number this series ever used: the current node, the lane's history nodes (globs allowed; R3-29)
    in checkpoints/active and checkpoints/old, and their series records."""
    directories = node_directories(node)
    for pattern in history_nodes:
        directories.extend(node_directories(pattern))
    numbers = []
    for directory in dict.fromkeys(directories):
        numbers.extend(number for number in (tag_number(path.name, prefix) for path in directory.glob('*.zip'))
                       if number is not None)
    records = [W / record]
    for pattern in history_nodes:
        records.extend(sorted((W / 'work').glob(f'LATEST_{pattern}_CHECKPOINT.json')))
    for record_path in dict.fromkeys(records):
        if not record_path.is_file():
            continue
        number = checkpoint_number((workspace_registry.read_json(record_path) or {}).get('checkpoint_id'), prefix)
        if number is not None:
            numbers.append(number)
    return 1 + max(numbers, default=0)


class Target:
    def __init__(self, lane_name, folder, node, prefix, record, keep, roadmap, registry, extras, by):
        self.lane_name = lane_name
        self.folder = folder
        self.node = node
        self.prefix = prefix
        self.record = record
        self.keep = keep
        self.roadmap = roadmap
        self.registry = registry
        self.extras = extras
        self.by = by


def series_of(lane, prefix):
    for item in lane.series:
        if item.prefix == prefix:
            return item
    refuse(f'prefix {prefix!r} is not a series of lane {lane.name!r}; series: {", ".join(item.prefix for item in lane.series)}')


def resolve_by(lane, requested):
    if requested is not None:
        if requested not in workspace_registry.WHO:
            refuse(f'--by must be one of {", ".join(workspace_registry.WHO)}')
        return requested
    leads = [entry.get('who') for entry in lane.leads]
    if len(leads) == 1:
        return leads[0]
    refuse(f'--by is required: lane {lane.name!r} has {len(leads)} leads')


def registry_target(registry, arguments):
    if arguments.audit:
        lane_name, prefix = LEGACY_SERIES['audit']
        tag_style = True
    elif arguments.legacy_lane is not None:
        if arguments.legacy_lane not in LEGACY_SERIES:
            refuse(f'--lane must be one of {", ".join(LEGACY_SERIES)}')
        lane_name, prefix = LEGACY_SERIES[arguments.legacy_lane]
        tag_style = True
    elif arguments.target in registry.by_name:
        lane_name = arguments.target
        lane = registry.lane(lane_name)
        prefix = arguments.series or lane.series[0].prefix
        tag_style = False
    else:
        if arguments.slug is not None:
            refuse('a legacy <tag> call takes no second positional; give the lane name first for the series form')
        lane, series = registry.resolve_tag(arguments.target)
        prefix, lane_name, tag_style = series.prefix, lane.name, True
    if tag_style and arguments.series:
        refuse('--series needs a lane name, not a legacy <tag>')
    lane = registry.lane(lane_name)
    series = series_of(lane, prefix)
    by = resolve_by(lane, arguments.by)
    if tag_style:
        match = TAG_PARTS.fullmatch(arguments.target)
        if match is None or match.group(1) != prefix:
            refuse(f'tag {arguments.target!r} does not belong to series {prefix!r}')
        computed = next_number(series.record, series.node, prefix, lane.history_nodes)
        explicit = int(match.group(2))
        if explicit != computed:
            refuse(f'explicit number {explicit} in {arguments.target!r} does not equal the computed next number {computed}')
        tag = prefix + str(explicit) + (f'-{match.group(3)}' if match.group(3) else '')
    else:
        slug = arguments.slug
        if slug is not None and SLUG.fullmatch(slug) is None:
            refuse(f'slug {slug!r} must match [a-z0-9]+(-[a-z0-9]+)*')
        tag = prefix + str(next_number(series.record, series.node, prefix, lane.history_nodes)) + (f'-{slug}' if slug else '')
    if arguments.handoff and by not in [entry.get('who') for entry in lane.leads]:
        refuse(f'--handoff by {by!r} refused: not an active lead of lane {lane.name!r}')
    roadmap = lane.kind == 'roadmap' or lane.name == registry.workspace['roadmap']['lane']
    return Target(lane.name, lane.folder, series.node, series.prefix, series.record, series.keep, roadmap,
                  True, list(lane.extra_folders), by), tag


def fallback_target(arguments):
    if arguments.series or arguments.by or arguments.handoff:
        refuse('fallback mode (no WORKSPACE.json) accepts only <tag> [--lane NAME] [--audit]')
    if arguments.slug is not None:
        refuse('fallback mode takes a single <tag> positional')
    if TAG.fullmatch(arguments.target) is None:
        refuse(f'tag {arguments.target!r} is not <letters><number>[-slug]')
    if arguments.audit:
        lane_name = 'audit'
    elif arguments.legacy_lane is not None:
        if arguments.legacy_lane not in state.LANES:
            refuse(f'--lane must be one of {sorted(state.LANES)}')
        lane_name = arguments.legacy_lane
    else:
        lane_name = None
    if lane_name is not None:
        node, folder = state.LANES[lane_name]
        record = f'work/LATEST_{node}_CHECKPOINT.json'
    else:
        facts = state.facts()
        lane_name, node = 'main', facts['phase_workspace']['phase']
        folder, record = facts['phase_workspace']['path'], facts['checkpoint']['record']
    parts = TAG_PARTS.fullmatch(arguments.target)
    if parts is None:
        refuse(f'tag {arguments.target!r} is not <letters><number>[-slug]')
    return Target(lane_name, folder, node, parts.group(1), record, 5, False, False, [], None), arguments.target


def parse_arguments(argv):
    parser = argparse.ArgumentParser(description='Restore-tested working checkpoint of one lane series.')
    parser.add_argument('target', nargs='?', help='lane name (registry mode) or a legacy <tag>')
    parser.add_argument('slug', nargs='?')
    parser.add_argument('--series', help='series prefix (registry mode; default: the lane\'s first)')
    parser.add_argument('--by', help='the lead taking the checkpoint')
    parser.add_argument('--handoff', help='a file whose text replaces this lead\'s HANDOFF.md section')
    parser.add_argument('--lane', dest='legacy_lane', help='legacy side lane: asset-recovery or asset-experimental')
    parser.add_argument('--audit', action='store_true', help='legacy auditor lane (audit/a)')
    return parser.parse_args(argv)


def write_pending(record_path, target, tag):
    workspace_registry.atomic_write_json(
        record_path, dict(status='PENDING', checkpoint_id=tag, lane=target.lane_name, series=target.prefix))


def replace_handoff(path, who, text):
    content = path.read_text() if path.is_file() else '# Handoff\n'
    lines = content.splitlines()
    lead_sections = {f'## {name}' for name in (*workspace_registry.WHO, who)}
    headings = []
    fence = None
    for index, line in enumerate(lines):
        stripped = line.strip()
        if fence is None:
            if stripped.startswith('```') or stripped.startswith('~~~'):
                fence = stripped[:3]
                continue
            if stripped in lead_sections:
                headings.append(index)
        elif stripped.startswith(fence):
            fence = None
    section = f'## {who}'
    match = next((index for index in headings if lines[index].strip() == section), None)
    body = text.strip('\n')
    replacement = [section, ''] + body.splitlines() if body else [section]
    if match is None:
        lines = lines + ['', *replacement]
    else:
        following = [index for index in headings if index > match]
        end = following[0] if following else len(lines)
        lines = lines[:match] + replacement + ([''] if end < len(lines) else []) + lines[end:]
    workspace_registry.atomic_write_text(path, '\n'.join(lines).rstrip('\n') + '\n')


def add_root(roots, label, path):
    path = Path(path)
    candidate = label or path.name
    while candidate in roots:
        candidate += '_x'
    roots[candidate] = path
    return candidate


def copy_into(destination, source):
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(source, destination)


def refuse_symlinks(label, path):
    for base, directories, names in os.walk(path):
        for name in [*directories, *names]:
            candidate = Path(base) / name
            if candidate.is_symlink():
                refuse(f'symlink in lane folder {label}: {candidate.relative_to(W)}')


# A fresh session resumes from every lane's checkpoint, so each one carries the shared lead state and the lead's
# memory notes, which live outside any lane folder.
LEAD_MEMORY = Path.home() / '.claude/projects/-home-akm-Chatgpt-EOL-Game/memory'


def copy_shared_lead_state(work):
    if (W / 'work/LEAD_QUEUE.md').is_file():
        copy_into(work / 'LEAD_QUEUE.md', W / 'work/LEAD_QUEUE.md')
    for source, destination in ((W / 'work/leads', work / 'leads'), (LEAD_MEMORY, work / 'lead_memory')):
        if source.is_dir():
            shutil.copytree(source, destination, symlinks=False, ignore=shutil.ignore_patterns('*.png', '*.jpg'))


def pack_roots(target, facts, registry, staging):
    for relative in REQUIRED_RULES:
        if not (W / relative).is_file():
            refuse(f'checkpoint refused: {relative} is missing')
    layout = staging / 'layout'
    layout.mkdir(parents=True)
    for name in LAYOUT_FILES:
        if (W / name).is_file():
            copy_into(layout / name, W / name)
    copy_into(layout / 'RULES.md', W / 'RULES.md')
    work = staging / 'work'
    copy_into(work / 'RULINGS.md', W / 'work/RULINGS.md')
    copy_shared_lead_state(work)
    roots = {}
    refuse_symlinks(target.lane_name, W / target.folder)
    for extra in target.extras:
        refuse_symlinks(extra, W / extra)
    if not target.registry:
        label = Path(target.folder).name.replace('-', '')
        add_root(roots, label, W / target.folder)
        add_root(roots, 'ops', W / 'ops')
        add_root(roots, 'workspace_tools', W / 'work/workspace_tools')
        add_root(roots, 'layout', layout)
        add_root(roots, 'work', work)
        return roots
    add_root(roots, Path(target.folder).name, W / target.folder)
    for extra in target.extras:
        add_root(roots, Path(extra).name, W / extra)
    if target.roadmap:
        phase = W / facts['phase_workspace']['path']
        if not phase.resolve().is_relative_to((W / target.folder).resolve()):
            refuse_symlinks(phase.name, phase)
            add_root(roots, phase.name, phase)
    add_root(roots, 'ops', W / 'ops')
    add_root(roots, 'workspace_tools', W / 'work/workspace_tools')
    add_root(roots, 'layout', layout)
    for series in registry.lane(target.lane_name).series:
        source = W / series.record
        if source.is_file():
            copy_into(work / Path(series.record).relative_to('work'), source)
    for name in ('WORKSPACE.json', 'LANES.md'):
        if (W / 'work' / name).is_file():
            copy_into(work / name, W / 'work' / name)
    for lane in registry.lanes:
        source = W / lane.folder / 'LANE.json'
        if source.is_file():
            copy_into(work / Path(lane.folder).relative_to('work') / 'LANE.json', source)
    add_root(roots, 'work', work)
    return roots


def restore_roots_for(target, roots):
    destinations = {}
    for label, path in roots.items():
        resolved = path.resolve()
        if label == 'layout' or label == 'work':
            destinations[label] = '.'
        elif label == 'workspace_tools':
            destinations[label] = 'work/workspace_tools'
        elif resolved.is_relative_to((W / target.folder).resolve()):
            destinations[label] = target.folder
        elif label == 'ops':
            destinations[label] = 'ops'
        else:
            destinations[label] = str(path.relative_to(W)) if path.is_relative_to(W) else str(path)
    return destinations


def adjust_record_path(record_path, node):
    data = workspace_registry.read_json(record_path)
    if not data or not data.get('path'):
        return
    stored = Path(data['path'])
    absolute = stored if stored.is_absolute() else W / stored
    if absolute.exists():
        return
    moved = W / 'checkpoints/old' / node / absolute.name
    if not moved.is_file():
        return
    data['path'] = str(moved) if stored.is_absolute() else str(moved.relative_to(W))
    workspace_registry.atomic_write_json(record_path, data)


def restore_file(path, before):
    if before is None:
        path.unlink(missing_ok=True)
        return
    workspace_registry.atomic_write_text(path, before)


def checkpoint(target, tag, arguments):
    workspace_sync.ensure()
    handoff_text = None
    if arguments.handoff:
        handoff = Path(arguments.handoff)
        if not handoff.is_file():
            refuse(f'--handoff {arguments.handoff} is not a file')
        handoff_text = handoff.read_text()
    with workspace_registry.lock(f'lane-{target.lane_name}', target.by or 'checkpoint', 600, W):
        registry = None
        if target.registry:
            registry = state.registry_or_exit(W)
            if registry is None:
                refuse('the workspace registry disappeared while waiting for the lane lock; rerun the checkpoint')
            fresh_target, fresh_tag = registry_target(registry, arguments)
            if fresh_tag != tag or fresh_target.__dict__ != target.__dict__:
                refuse('the workspace registry changed while waiting for the lane lock; rerun the checkpoint')
            target, tag = fresh_target, fresh_tag
        facts = state.facts()
        sealed_generation, sealed_zip = sealed_base(facts)
        base = W / f'work/authority_p{sealed_generation}'
        record_path = W / target.record
        folder = W / target.folder
        node = target.node
        out, staging = checkpoint_paths(W, node, tag)
        if staging.exists() or out.exists():
            refuse(f'checkpoint tag {tag!r} already used under checkpoints/active/{node}')
        stored_record = workspace_registry.read_json(record_path) or {}
        parent = {} if stored_record.get('status') == 'PENDING' else stored_record
        open_task_rows = [row for row in queue_rows(folder / 'QUEUE.md') if row[1] in OPEN_STATUSES] \
            if target.registry else []
        if target.registry and target.roadmap:
            binding_path = W / facts['phase_workspace']['path'] / 'CHECKPOINT_BINDING.json'
        elif target.registry:
            binding_path = folder / f'CHECKPOINT_BINDING_{node}.json'
        else:
            binding_path = folder / 'CHECKPOINT_BINDING.json'
        handoff_path = folder / 'HANDOFF.md'
        binding_before = binding_path.read_text() if binding_path.is_file() else None
        handoff_before = handoff_path.read_text() if handoff_path.is_file() else None
        had_record = record_path.is_file()
        restored = staging.parent / (tag + '-restored')
        try:
            series = target.prefix if target.registry else None
            workspace_registry.atomic_write_text(
                binding_path, json.dumps(binding(tag, facts, parent, series), indent=1) + '\n')
            if handoff_text is not None:
                replace_handoff(handoff_path, target.by, handoff_text)
            if target.registry:
                write_pending(record_path, target, tag)
            roots = pack_roots(target, facts, registry, staging)
            tool = W / 'ops/checkpoint_archive.py'
            arguments_list = [sys.executable, tool, '--base', base, '--base-archive', sealed_zip]
            for name, path in roots.items():
                arguments_list += ['--root', f'{name}={path}']
            verification = run(arguments_list + ['--output', out])
            verification.update(
                restore=run([sys.executable, tool, '--base', base, '--restore', out, '--destination', restored]),
                checkpoint_id=tag, base_pass=f'{sealed_generation}.0',
                restore_roots=restore_roots_for(target, roots),
                status='CRC_NEW_OBJECT_HASH_ALL_LOGICAL_FILES_RESTORE_PASS')
            if target.registry:
                verification['path'] = str(out.relative_to(W))
            verification['backend_bundle'] = backend_bundle(out, bundle_excluded_head(facts))
            if target.registry:
                verification.update(lane=target.lane_name, series=target.prefix, by=target.by,
                                    parent=dict(id=parent.get('checkpoint_id'), sha256=parent.get('sha256')),
                                    open_tasks=[dict(id=row[0], status=row[1], task=row[2]) for row in open_task_rows])
        except BaseException:
            if target.registry:
                if had_record:
                    workspace_registry.atomic_write_json(record_path, stored_record)
                else:
                    record_path.unlink(missing_ok=True)
            restore_file(binding_path, binding_before)
            restore_file(handoff_path, handoff_before)
            for candidate in (out, out.with_suffix('.bundle')):
                candidate.unlink(missing_ok=True)
            shutil.rmtree(staging, ignore_errors=True)
            shutil.rmtree(restored, ignore_errors=True)
            raise
        workspace_registry.atomic_write_json(record_path, verification)
        workspace_registry.atomic_write_text(out.with_suffix('.sha256'), verification['sha256'] + '  ' + out.name + '\n')
        workspace_registry.atomic_write_json(out.with_suffix('.verification.json'), verification)
        verification['retention'] = rotate(W, node, target.keep)
        adjust_record_path(record_path, node)
        shutil.rmtree(staging)
        shutil.rmtree(restored)
    workspace_sync.ensure()
    return verification


def main(argv=None):
    arguments = parse_arguments(sys.argv[1:] if argv is None else list(argv))
    if arguments.target is None:
        print(__doc__)
        return 2
    try:
        registry = state.current_registry(W)
        if registry is None:
            target, tag = fallback_target(arguments)
        else:
            target, tag = registry_target(registry, arguments)
        verification = checkpoint(target, tag, arguments)
    except Refusal as error:
        print(f'checkpoint.py: {error}', file=sys.stderr)
        return 1
    except workspace_registry.RegistryError as error:
        print(f'checkpoint.py: {error}', file=sys.stderr)
        return 1
    print(json.dumps({key: verification[key] for key in ['checkpoint_id', 'path', 'sha256', 'status', 'retention']}, indent=2))
    return 0


if __name__ == '__main__':
    sys.exit(main())
