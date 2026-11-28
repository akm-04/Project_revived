#!/usr/bin/env python3
"""Generate the events-owned catalogue of client activity ids (LQ-20).

Runtime code never parses Lua. This build-time loader reads
data/tables/activity.lua from the client source archive the content generator
already pins, so the events directory registers every client activity id
without a hand-written list. Re-run with --check after a client content change.
"""
from __future__ import annotations

import argparse
import sys
from pathlib import Path
from typing import Any

sys.path.insert(0, str(Path(__file__).resolve().parent))
from generate_builtin_content import CompileError, SourceArchive, parse_generated_lua_table, write_artifacts

ACTIVITY_TABLE = "data/tables/activity.lua"
OUTPUT_DIRECTORY = Path(__file__).resolve().parents[1] / "internal/content/events"
OUTPUT_NAME = "activity_ids.json"


def build_catalog(archive: Path) -> dict[str, Any]:
    blob = SourceArchive(archive).read_verified()[ACTIVITY_TABLE]
    rows = parse_generated_lua_table(blob.data)
    activity_ids: list[int] = []
    seen: set[int] = set()
    for row in rows:
        raw = row.get("id", "")
        if not raw.isdigit():
            raise CompileError(f"activity row id is not a positive integer: {raw!r}")
        activity_id = int(raw)
        if activity_id <= 0 or activity_id > 2**31 - 1:
            raise CompileError(f"activity id outside the directory range: {activity_id}")
        if activity_id in seen:
            raise CompileError(f"duplicate activity id {activity_id}")
        seen.add(activity_id)
        activity_ids.append(activity_id)
    if not activity_ids:
        raise CompileError("the activity table has no rows")
    activity_ids.sort()
    return {
        "schema_version": 1,
        "source": ACTIVITY_TABLE,
        "source_sha256": blob.sha256,
        "activity_ids": activity_ids,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--source-archive", type=Path, required=True)
    parser.add_argument("--output", type=Path, default=OUTPUT_DIRECTORY)
    parser.add_argument("--check", action="store_true", help="fail if the checked-in catalogue differs")
    args = parser.parse_args(argv)
    try:
        catalog = build_catalog(args.source_archive)
        write_artifacts({OUTPUT_NAME: catalog}, args.output, check=args.check)
    except (CompileError, OSError) as exc:
        print(f"EVENT ACTIVITY IDS ERROR: {exc}", file=sys.stderr)
        return 1
    verb = "CHECK" if args.check else "WROTE"
    print(f"EVENT ACTIVITY IDS: {verb} {len(catalog['activity_ids'])} ids")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
