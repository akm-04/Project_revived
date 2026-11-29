"""Retired: leaf worktree retirement lives in ops/workspace_gc.py (merged-leaf rule, locks and process-cwd guard).

  worktree_gc.py    prints a refusal pointing at ops/workspace_gc.py and exits non-zero
"""
import argparse
import sys

MESSAGE = 'worktree_gc is retired; use ops/workspace_gc.py plan|apply|archive'


def main(argv=None):
    argparse.ArgumentParser(description=MESSAGE).parse_args(argv)
    print(MESSAGE, file=sys.stderr)
    return 1


if __name__ == '__main__':
    sys.exit(main())
