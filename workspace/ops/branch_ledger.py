"""Thin importer for the branch ledger: the implementation stays in the stage's contract_recovery (R3-15).

  ops/branch_ledger.py    write the ledger from the workspace registry

REPO, the base branch (the sealed head's branch: the canonical checkout never leaves it), the integration refs and
OUT come from work/WORKSPACE.json and the canonical repository; the implementation's other constants stay its own.
"""
import importlib.util
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import workspace_registry

IMPLEMENTATION = Path('work/i9/stages/I9-11/contract_recovery/branch_ledger.py')
IMPLEMENTATION_NAME = 'gxb_branch_ledger_implementation'


def default_root():
    return Path(__file__).resolve().parents[1]


def git(tree, *arguments):
    return subprocess.run(['git', '-C', str(tree), *arguments], capture_output=True, text=True)


def sealed_branch(canonical):
    result = git(canonical, 'rev-parse', '--abbrev-ref', 'HEAD')
    branch = result.stdout.strip()
    if result.returncode != 0 or not branch or branch == 'HEAD':
        raise RuntimeError(f'{canonical} has no checked-out branch; the canonical checkout must stay on the sealed branch')
    return branch


def load_implementation(root):
    path = root / IMPLEMENTATION
    if not path.is_file():
        raise RuntimeError(f'branch ledger implementation missing: {path}')
    specification = importlib.util.spec_from_file_location(IMPLEMENTATION_NAME, path)
    module = importlib.util.module_from_spec(specification)
    specification.loader.exec_module(module)
    return module


def run(root=None):
    """Write the ledger for the workspace at root; the implementation's return status."""
    root = Path(root).resolve() if root is not None else default_root()
    registry = workspace_registry.load(root)
    backend = registry.workspace['backend']
    canonical = root / backend['canonical_repo']
    repair = registry.by_name.get('repair')
    folder = repair.folder if repair is not None else 'work/lanes/repair'
    module = load_implementation(root)
    module.REPO = str(canonical)
    module.V2 = sealed_branch(canonical)
    module.INTEGRATION_REFS = {backend['integration_branch'], *backend.get('historical_integration_refs', [])}
    module.OUT = root / folder / 'BRANCH_LEDGER.md'
    return int(module.main() or 0)


def main():
    try:
        return run()
    except (RuntimeError, workspace_registry.RegistryError) as error:
        print(str(error), file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
