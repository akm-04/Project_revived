#!/usr/bin/env python3
"""Generate the post-end event-item recycle catalogue (T0058).

Runtime code never parses Lua. This build-time loader reads the client
activity table and the canonical activity_eco_recycle table, keeps only the
activities whose need_recycle flag is "1" and emits their unit redemption
prices. activity_recover_item.lua is reference data only and is never read.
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
RECYCLE_TABLE = "data/tables/activity_eco_recycle.lua"
CLIENT_ROOT = Path("tmp/virtualclient/src_64")
OUTPUT_DIRECTORY = Path(__file__).resolve().parents[1] / "internal/content/events"
OUTPUT_NAME = "recycle_catalog.json"
CURRENCIES = {"1": "mana", "2": "crystal"}


def default_client_root() -> Path:
    for parent in Path(__file__).resolve().parents:
        candidate = parent / CLIENT_ROOT
        if candidate.is_dir():
            return candidate
    return Path(__file__).resolve().parents[1] / CLIENT_ROOT


def read_table(client_root: Path, relative: str) -> tuple[list[dict[str, str]], str]:
    data = (client_root / relative).read_bytes()
    return parse_generated_lua_table(data), hashlib.sha256(data).hexdigest()


def integer(row: dict[str, str], field: str, table: str, *, positive: bool) -> int:
    raw = row.get(field, "")
    if not raw.isdigit():
        raise CompileError(f"{table} {field} is not an integer: {raw!r}")
    value = int(raw)
    if positive and value <= 0:
        raise CompileError(f"{table} {field} must be positive: {raw!r}")
    if value > 2**63 - 1:
        raise CompileError(f"{table} {field} is outside the int64 range: {raw!r}")
    return value


def collect_items(
    recycle_rows: list[dict[str, str]],
    activities: dict[int, dict[str, str]],
) -> tuple[dict[int, dict[int, tuple[str, int]]], set[int]]:
    by_activity: dict[int, dict[int, tuple[str, int]]] = {}
    seen_items: dict[int, dict[int, tuple[str, int]]] = {}
    excluded: set[int] = set()
    for row in recycle_rows:
        activity_id = integer(row, "act_id", RECYCLE_TABLE, positive=True)
        activity = activities.get(activity_id)
        if activity is None:
            raise CompileError(f"recycle row names unknown activity {activity_id}")
        eco_type = row.get("eco_type", "")
        currency = CURRENCIES.get(eco_type)
        if currency is None:
            raise CompileError(f"activity {activity_id} has unknown eco_type {eco_type!r}")
        item_id = integer(row, "recycled_item", RECYCLE_TABLE, positive=True)
        price = integer(row, "recycle_price", RECYCLE_TABLE, positive=True)
        items = seen_items.setdefault(activity_id, {})
        prior = items.get(item_id)
        if prior is not None and prior != (currency, price):
            raise CompileError(f"activity {activity_id} item {item_id} has conflicting redemption rows")
        items[item_id] = (currency, price)
        if activity["need_recycle"] != "1":
            excluded.add(activity_id)
            continue
        by_activity[activity_id] = items
    return by_activity, excluded


def build_catalog(client_root: Path) -> dict[str, Any]:
    activity_rows, activity_sha = read_table(client_root, ACTIVITY_TABLE)
    recycle_rows, recycle_sha = read_table(client_root, RECYCLE_TABLE)

    activities: dict[int, dict[str, str]] = {}
    for row in activity_rows:
        activity_id = integer(row, "id", ACTIVITY_TABLE, positive=True)
        if activity_id in activities:
            raise CompileError(f"duplicate activity id {activity_id}")
        activities[activity_id] = row

    by_activity, excluded = collect_items(recycle_rows, activities)

    eligible = sorted(activity_id for activity_id, row in activities.items() if row["need_recycle"] == "1")
    for activity_id in eligible:
        if not by_activity.get(activity_id):
            raise CompileError(f"activity {activity_id} needs recycling but has no recycle rows")
    for activity_id in by_activity:
        if activity_id not in eligible:
            raise CompileError(f"activity {activity_id} has recycle rows but is not eligible")
    if not eligible:
        raise CompileError("no activity carries need_recycle=1")

    catalog_activities = []
    for activity_id in eligible:
        items = [
            {"item_id": item_id, "currency": currency, "price": price}
            for item_id, (currency, price) in sorted(by_activity[activity_id].items())
        ]
        catalog_activities.append({
            "activity_id": activity_id,
            "name": activities[activity_id]["name"],
            "items": items,
        })
    return {
        "schema_version": 1,
        "sources": [
            {"path": ACTIVITY_TABLE, "sha256": activity_sha},
            {"path": RECYCLE_TABLE, "sha256": recycle_sha},
        ],
        "excluded_activity_ids": sorted(excluded),
        "activities": catalog_activities,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--client-root", type=Path, default=None, help="client src_64 directory")
    parser.add_argument("--output", type=Path, default=OUTPUT_DIRECTORY)
    parser.add_argument("--check", action="store_true", help="fail if the checked-in catalogue differs")
    args = parser.parse_args(argv)
    try:
        client_root = args.client_root or default_client_root()
        catalog = build_catalog(client_root)
        write_artifacts({OUTPUT_NAME: catalog}, args.output, check=args.check)
    except (CompileError, OSError) as exc:
        print(f"EVENT RECYCLE CATALOG ERROR: {exc}", file=sys.stderr)
        return 1
    verb = "CHECK" if args.check else "WROTE"
    print(f"EVENT RECYCLE CATALOG: {verb} {len(catalog['activities'])} activities")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
