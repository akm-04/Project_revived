#!/usr/bin/env python3
"""check_schema.py validates a canonical combat replay report against
REPLAY_REPORT_SCHEMA_V1 (the JSON spec beside this file).

Standalone: Python 3 standard library only; run with
  <toolchain>/bin/python3 -I check_schema.py <spec.json> --fixture <file>
  <toolchain>/bin/python3 -I check_schema.py <spec.json> --suite <fixtures dir>

The suite mode requires <dir>/valid/*.json to be accepted and
<dir>/invalid/*.json to be rejected, and exits non-zero on any mismatch.
"""

import json
import math
import re
import sys
from pathlib import Path

FRAME_KEY = re.compile(r"^[0-9]{1,6}$")
FIGHTER_INDEX = re.compile(r"^[AB]\|[1-9][0-9]{0,3}$")
PLAYER_KEY = re.compile(r"^[0-9]{1,16}$")
ATTR_KEY = re.compile(r"^[1-9][0-9]?$")
RECORD_KEY = re.compile(r"^[A-Za-z0-9_|:.\-]{1,64}$")


class Reject(Exception):
    pass


class DuplicateKey(ValueError):
    pass


def no_duplicates(pairs):
    seen = {}
    for key, value in pairs:
        if key in seen:
            raise DuplicateKey("duplicate object key %r" % (key,))
        seen[key] = value
    return seen


def reject_constant(text):
    raise ValueError("non-finite JSON constant %s" % text)


def parse_report(raw):
    if not raw:
        raise Reject("$: empty body")
    if raw.startswith(b"\xef\xbb\xbf"):
        raise Reject("$: UTF-8 BOM is not canonical")
    try:
        text = raw.decode("utf-8")
    except UnicodeDecodeError as error:
        raise Reject("$: not UTF-8: %s" % error)
    try:
        return json.loads(text, object_pairs_hook=no_duplicates, parse_constant=reject_constant)
    except DuplicateKey as error:
        raise Reject("$: %s" % error)
    except ValueError as error:
        raise Reject("$: not JSON: %s" % error)


def measure(value):
    """Return (nodes, depth) without recursion over untrusted input."""
    nodes = 0
    depth = 0
    stack = [(value, 1)]
    while stack:
        item, level = stack.pop()
        nodes += 1
        depth = max(depth, level)
        if nodes > 2_000_000:
            raise Reject("$: node count exceeds the measurement bound")
        if isinstance(item, dict):
            for child in item.values():
                stack.append((child, level + 1))
        elif isinstance(item, list):
            for child in item:
                stack.append((child, level + 1))
    return nodes, depth


def is_int(value):
    return isinstance(value, int) and not isinstance(value, bool)


def is_number(value):
    if isinstance(value, bool):
        return False
    if isinstance(value, int):
        return True
    return isinstance(value, float) and math.isfinite(value)


def check_string(value, spec, path):
    if not isinstance(value, str):
        raise Reject("%s: expected string, got %s" % (path, type(value).__name__))
    if len(value) > spec.get("max_len", 4096):
        raise Reject("%s: string longer than %d" % (path, spec["max_len"]))
    pattern = spec.get("pattern")
    if pattern and not re.match(pattern, value):
        raise Reject("%s: string %r does not match %s" % (path, value, pattern))


def check_int(value, spec, path):
    if not is_int(value):
        raise Reject("%s: expected integer, got %s" % (path, type(value).__name__))
    if "enum" in spec and value not in spec["enum"]:
        raise Reject("%s: %r is not one of %r" % (path, value, spec["enum"]))
    if value < spec.get("min", -2**63) or value > spec.get("max", 2**63):
        raise Reject("%s: %r outside [%r, %r]" % (path, value, spec.get("min"), spec.get("max")))


def check_number(value, spec, path):
    if not is_number(value):
        raise Reject("%s: expected finite number, got %s" % (path, type(value).__name__))
    if value < spec.get("min", -math.inf) or value > spec.get("max", math.inf):
        raise Reject("%s: %r outside [%r, %r]" % (path, value, spec.get("min"), spec.get("max")))


def check_records(value, path, level=1):
    if level > 8:
        raise Reject("%s: records value nested deeper than 8" % path)
    if value is None:
        raise Reject("%s: null is never canonical" % path)
    if isinstance(value, bool) or is_number(value):
        return
    if isinstance(value, str):
        check_string(value, {"max_len": 1024}, path)
        return
    if isinstance(value, list):
        for index, child in enumerate(value):
            check_records(child, "%s[%d]" % (path, index), level + 1)
        return
    if isinstance(value, dict):
        for key, child in value.items():
            if not RECORD_KEY.match(key):
                raise Reject("%s: record key %r is not accepted" % (path, key))
            check_records(child, "%s.%s" % (path, key), level + 1)
        return
    raise Reject("%s: unsupported records value %r" % (path, value))


def check_object(value, spec, path, spec_root):
    if not isinstance(value, dict):
        raise Reject("%s: expected object, got %s" % (path, type(value).__name__))
    fields = spec["fields"]
    for name in spec.get("required", []):
        if name not in value:
            raise Reject("%s: missing required field %r" % (path, name))
    if spec.get("closed", False):
        for name in value:
            if name not in fields:
                raise Reject("%s: unknown field %r" % (path, name))
    for name, child in value.items():
        child_spec = fields.get(name)
        if child_spec is None:
            continue
        check(child, child_spec, "%s.%s" % (path, name), spec_root)


def check_array(value, spec, path, spec_root):
    if not isinstance(value, list):
        raise Reject("%s: expected array, got %s" % (path, type(value).__name__))
    if len(value) < spec.get("min_items", 0) or len(value) > spec.get("max_items", 10**9):
        raise Reject("%s: %d items outside [%r, %r]" % (path, len(value), spec.get("min_items"), spec.get("max_items")))
    items = spec["items"]
    if isinstance(items, list):
        if len(value) != len(items):
            raise Reject("%s: tuple length %d, want %d" % (path, len(value), len(items)))
        for index, (child, child_spec) in enumerate(zip(value, items)):
            check(child, child_spec, "%s[%d]" % (path, index), spec_root)
        return
    for index, child in enumerate(value):
        check(child, items, "%s[%d]" % (path, index), spec_root)


def check_array_or_empty(value, spec, path, spec_root):
    if isinstance(value, dict):
        if value:
            raise Reject("%s: object where the writer emits an array" % path)
        return
    check_array(value, spec, path, spec_root)


def check_map(value, spec, path, spec_root):
    if not isinstance(value, dict):
        raise Reject("%s: expected object map, got %s" % (path, type(value).__name__))
    if len(value) < spec.get("min", 0) or len(value) > spec.get("max", 10**9):
        raise Reject("%s: %d entries outside [%r, %r]" % (path, len(value), spec.get("min"), spec.get("max")))
    key_spec = spec["key"]
    for key, child in value.items():
        check(key, key_spec, "%s key %r" % (path, key), spec_root)
        check(child, spec["value"], "%s.%s" % (path, key), spec_root)


def check_frame_map(value, spec, path, spec_root):
    if not isinstance(value, dict):
        raise Reject("%s: expected frame map, got %s" % (path, type(value).__name__))
    for key, child in value.items():
        if not FRAME_KEY.match(key):
            raise Reject("%s: frame key %r must be decimal digits" % (path, key))
        check(child, spec["value"], "%s.%s" % (path, key), spec_root)


def check(value, spec, path, spec_root):
    if "ref" in spec:
        check(value, spec_root["definitions"][spec["ref"]], path, spec_root)
        return
    kind = spec["type"]
    if kind == "int":
        check_int(value, spec, path)
    elif kind == "number":
        check_number(value, spec, path)
    elif kind == "bool":
        if not isinstance(value, bool):
            raise Reject("%s: expected bool, got %s" % (path, type(value).__name__))
    elif kind == "string":
        check_string(value, spec, path)
    elif kind == "const":
        if value != spec["value"] or type(value) is not type(spec["value"]):
            raise Reject("%s: expected const %r" % (path, spec["value"]))
    elif kind == "object":
        check_object(value, spec, path, spec_root)
    elif kind == "map":
        check_map(value, spec, path, spec_root)
    elif kind == "frame_map":
        check_frame_map(value, spec, path, spec_root)
    elif kind == "array":
        check_array(value, spec, path, spec_root)
    elif kind == "array_or_empty_object":
        check_array_or_empty(value, spec, path, spec_root)
    elif kind == "one_of":
        errors = []
        for variant in spec["variants"]:
            try:
                check(value, variant, path, spec_root)
                return
            except Reject as error:
                errors.append(str(error))
        raise Reject("%s: matches no variant (%s)" % (path, "; ".join(errors)))
    elif kind == "records":
        check_records(value, path)
    elif kind == "fighter_index":
        check_string(value, {"max_len": 8, "pattern": FIGHTER_INDEX.pattern}, path)
    else:
        raise Reject("%s: unknown spec type %r" % (path, kind))


def validate_semantics(report):
    fighters = report["fighter"]
    keys = set(fighters)
    for fighter_key, fighter in fighters.items():
        hero = fighter["hero"]
        player = hero.get("player_id", 0)
        if player > 0:
            if str(player) not in report["hero_collect_attr"]:
                raise Reject("$.fighter.%s.hero.player_id: %d has no hero_collect_attr entry" % (fighter_key, player))
            if str(player) not in report["zhuge_book_skill_num"]:
                raise Reject("$.fighter.%s.hero.player_id: %d has no zhuge_book_skill_num entry" % (fighter_key, player))
        if "summoner_fighter_index" in fighter and fighter["summoner_fighter_index"] not in keys:
            raise Reject("$.fighter.%s.summoner_fighter_index: %r is not a fighter key" % (fighter_key, fighter["summoner_fighter_index"]))
        units = list(fighter["special_units"] if isinstance(fighter["special_units"], list) else [])
        for skill in list(fighter["skills"] if isinstance(fighter["skills"], list) else []) + list(fighter["special_skills"] if isinstance(fighter["special_skills"], list) else []):
            for entry in skill["queue"] if isinstance(skill["queue"], list) else []:
                for target in entry["targets"] if isinstance(entry["targets"], list) else []:
                    if target not in keys:
                        raise Reject("$.fighter.%s skill target %r is not a fighter key" % (fighter_key, target))
                if "unit" in entry:
                    units.extend(entry["unit"]["units"] if isinstance(entry["unit"]["units"], list) else [])
                if "units" in entry:
                    units.extend(entry["units"] if isinstance(entry["units"], list) else [])
        for unit in units:
            if unit["fighter"] != fighter_key:
                raise Reject("$.fighter.%s: attack unit owner %r" % (fighter_key, unit["fighter"]))
            if unit["initTarget"] not in keys:
                raise Reject("$.fighter.%s: attack unit target %r is not a fighter key" % (fighter_key, unit["initTarget"]))
            for target in unit["resetTarget"].values():
                if target not in keys:
                    raise Reject("$.fighter.%s: reset target %r is not a fighter key" % (fighter_key, target))


def validate_bytes(raw, spec):
    max_bytes = spec["budgets"]["max_bytes"]
    if len(raw) > max_bytes:
        raise Reject("$: %d bytes exceeds the %d byte budget" % (len(raw), max_bytes))
    report = parse_report(raw)
    nodes, depth = measure(report)
    if depth > spec["budgets"]["max_depth"]:
        raise Reject("$: depth %d exceeds %d" % (depth, spec["budgets"]["max_depth"]))
    if nodes > spec["budgets"]["max_nodes"]:
        raise Reject("$: %d nodes exceed %d" % (nodes, spec["budgets"]["max_nodes"]))
    check(report, spec["root"], "$", spec)
    validate_semantics(report)
    return nodes, depth


def run_fixture(spec, path, expected):
    raw = path.read_bytes()
    try:
        nodes, depth = validate_bytes(raw, spec)
        actual = "accept"
        detail = "%d bytes, %d nodes, depth %d" % (len(raw), nodes, depth)
    except Reject as error:
        actual = "reject"
        detail = str(error)
    passed = actual == expected
    print("%s %-32s want=%-6s got=%-6s %s" % ("PASS" if passed else "FAIL", path.name, expected, actual, detail))
    return passed


def main(argv):
    if len(argv) < 3:
        print(__doc__)
        return 2
    spec_path = Path(argv[1])
    spec = json.loads(spec_path.read_text(encoding="utf-8"))
    if "--fixture" in argv:
        path = Path(argv[argv.index("--fixture") + 1])
        try:
            nodes, depth = validate_bytes(path.read_bytes(), spec)
        except Reject as error:
            print("REJECT %s: %s" % (path, error))
            return 1
        print("ACCEPT %s: %d bytes, %d nodes, depth %d" % (path, len(path.read_bytes()), nodes, depth))
        return 0
    if "--suite" in argv:
        root = Path(argv[argv.index("--suite") + 1])
        outcomes = []
        for path in sorted((root / "valid").glob("*.json")):
            outcomes.append(run_fixture(spec, path, "accept"))
        for path in sorted((root / "invalid").glob("*.json")):
            outcomes.append(run_fixture(spec, path, "reject"))
        print("SUMMARY %d/%d fixtures behaved as required" % (sum(outcomes), len(outcomes)))
        return 0 if all(outcomes) else 1
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
