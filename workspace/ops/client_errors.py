#!/usr/bin/env python3
"""Distinct Lua errors the real clients uploaded to the harness (client_log_rows).

Lead-only: it reads the harness database, which workers must not touch.
Usage: .toolchain/bin/python3 -B ops/client_errors.py [--hours 24] [--match TEXT] [--stack N]
"""
import argparse
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SOCKET_DIR = ROOT / "test_harness/runtime/pg"
PORT = "18957"
DATABASE = "gxb_playtest"
SECRET = re.compile(r"(?i)((?:pass(?:word)?|pwd|token|secret|key|sign)[\"']?\s*[:=]\s*[\"']?)[^\s,\"'&}]+")
ERROR_LINE = re.compile(r"^LUA ERROR: (.*)$", re.M)
PATH_LINE = re.compile(r"LUA ERROR PATH\d+: (\S+) : (-?\d+)\s+(\S+)")


def redact(text):
    return SECRET.sub(r"\1[REDACTED]", text)


def fetch(hours, match):
    query = (
        "select coalesce(json_agg(t order by t.received_at), '[]') from ("
        " select received_at, player_id, version, log from client_log_rows"
        " where received_at > now() - make_interval(hours => %d)"
        " and log like '%%LUA ERROR%%' and log ilike :'match') t" % hours
    )
    command = ["psql", "-h", str(SOCKET_DIR), "-p", PORT, "-U", "postgres", "-d", DATABASE,
               "-At", "-v", "match=%" + match + "%", "-f", "-"]
    result = subprocess.run(command, input=query, capture_output=True, text=True, check=True)
    return json.loads(result.stdout or "[]")


def signature(log):
    found = ERROR_LINE.search(log)
    message = found.group(1) if found else log.splitlines()[0]
    return re.sub(r"0x[0-9a-f]+", "0x?", message.strip())


def stack(log, depth):
    frames = [f"{path.split('src_64/')[-1]}:{line} {name}" for path, line, name in PATH_LINE.findall(log)]
    return [frame for frame in frames if not frame.startswith(("=[C]", "app/Game.lua", "app/xinyoudi.lua"))][:depth]


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--hours", type=int, default=24)
    parser.add_argument("--match", default="", help="only logs containing this text")
    parser.add_argument("--stack", type=int, default=4, help="frames to show per error")
    arguments = parser.parse_args()
    groups = {}
    for row in fetch(arguments.hours, arguments.match):
        key = signature(row["log"])
        group = groups.setdefault(key, {"count": 0, "players": set(), "versions": set(), "first": row["received_at"]})
        group["count"] += 1
        group["players"].add(row["player_id"])
        group["versions"].add(row["version"])
        group["last"] = row["received_at"]
        group["stack"] = stack(row["log"], arguments.stack)
    if not groups:
        print(f"no Lua errors in the last {arguments.hours} h")
        return 0
    for key, group in sorted(groups.items(), key=lambda item: item[1]["last"], reverse=True):
        print(f"[{group['count']}x, {len(group['players'])} player(s), versions {','.join(sorted(group['versions']))}]"
              f" last {group['last'][:19]} first {group['first'][:19]}")
        print("  " + redact(key))
        for frame in group["stack"]:
            print("    at " + redact(frame))
    return 0


def self_check():
    assert redact('pwd=abc123 token: "x9"') == 'pwd=[REDACTED] token: "[REDACTED]"'
    assert signature("x\nLUA ERROR: [string \"a.lua\"]:0: boom\nstack") == '[string "a.lua"]:0: boom'
    sample = "LUA ERROR PATH3: src_64/app/windows/A.lua : 0  initDetails"
    assert stack(sample, 4) == ["app/windows/A.lua:0 initDetails"]


if __name__ == "__main__":
    self_check()
    sys.exit(main())
