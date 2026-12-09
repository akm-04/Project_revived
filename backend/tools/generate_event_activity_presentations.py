#!/usr/bin/env python3
"""Generate the events-owned client activity presentation catalogue.

Runtime code never parses Lua. This build-time loader reads
data/tables/activity.lua from the client source tree and emits each activity's
client name and banner path, so the operator Events page shows a name instead
of a bare id (BR12).
"""
from __future__ import annotations

import argparse
import hashlib
import sys
from pathlib import Path
from typing import Any

sys.path.insert(0, str(Path(__file__).resolve().parent))
from generate_builtin_content import CompileError, parse_generated_lua_table, write_artifacts

ACTIVITY_TABLE = "data/tables/activity.lua"
OUTPUT_DIRECTORY = Path(__file__).resolve().parents[1] / "internal/content/events"
OUTPUT_NAME = "activity_presentations.json"


def build_catalog(client_root: Path) -> dict[str, Any]:
    blob = (client_root / ACTIVITY_TABLE).read_bytes()
    rows = parse_generated_lua_table(blob)
    activities: list[dict[str, Any]] = []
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
        name = row.get("name", "").strip()
        if name == "":
            raise CompileError(f"activity {activity_id} has no client name")
        icon = row.get("icon", "").strip()
        entry: dict[str, Any] = {"activity_id": activity_id, "name": name}
        if icon != "":
            entry["icon"] = icon
        activities.append(entry)
    if not activities:
        raise CompileError("the activity table has no rows")
    activities.sort(key=lambda entry: entry["activity_id"])
    return {
        "schema_version": 1,
        "source": ACTIVITY_TABLE,
        "source_sha256": hashlib.sha256(blob).hexdigest(),
        "activities": activities,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--client-root", type=Path, required=True, help="client src_64 directory")
    parser.add_argument("--output", type=Path, default=OUTPUT_DIRECTORY)
    parser.add_argument("--check", action="store_true", help="fail if the checked-in catalogue differs")
    args = parser.parse_args(argv)
    try:
        catalog = build_catalog(args.client_root)
        write_artifacts({OUTPUT_NAME: catalog}, args.output, check=args.check)
    except (CompileError, OSError) as exc:
        print(f"EVENT ACTIVITY PRESENTATIONS ERROR: {exc}", file=sys.stderr)
        return 1
    verb = "CHECK" if args.check else "WROTE"
    print(f"EVENT ACTIVITY PRESENTATIONS: {verb} {len(catalog['activities'])} activities")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
