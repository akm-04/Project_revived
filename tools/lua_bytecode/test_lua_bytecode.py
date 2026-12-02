"""Self-check for tools/lua_bytecode.

Run: GXB_LUAJIT_32=... GXB_LUAJIT_64=... python3 -B tools/lua_bytecode/test_lua_bytecode.py
It skips (exit 0) when the two matching LuaJIT binaries are not named.
"""

import os
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import lua_bytecode

FAILURES = []


def check(condition, message):
    if condition:
        print("PASS " + message)
    else:
        FAILURES.append(message)
        print("FAIL " + message)


def sample_tree(root):
    (root / "app").mkdir(parents=True)
    (root / "app" / "main.lua").write_text(
        "local total = 0\n"
        "for index = 1, 10 do total = total + index end\n"
        "return { total = total, label = 'ok' }\n"
    )
    (root / "app" / "closure.lua").write_text(
        "local counter = 0\n"
        "return function(step)\n"
        "  counter = counter + (step or 1)\n"
        "  return counter\n"
        "end\n"
    )
    (root / "version.json").write_text('{"path":"app/main.lua"}\n')


def load_ok(luajit, paths):
    driver = tempfile.NamedTemporaryFile("w", suffix=".lua", delete=False)
    driver.write(lua_bytecode.LOAD_DRIVER)
    driver.close()
    try:
        completed = subprocess.run([luajit, "-joff", driver.name],
                                   input="\n".join(str(path) for path in paths) + "\n",
                                   capture_output=True, text=True)
        return completed.returncode == 0, completed.stdout + completed.stderr
    finally:
        os.unlink(driver.name)


def main():
    compilers = {"32": os.environ.get("GXB_LUAJIT_32"), "64": os.environ.get("GXB_LUAJIT_64")}
    if not all(compilers.values()):
        print("SKIP set GXB_LUAJIT_32 and GXB_LUAJIT_64 to the matching LuaJIT 2.1.0-beta3 builds")
        return 0

    with tempfile.TemporaryDirectory(prefix="lua-bytecode-test-") as scratch:
        scratch = Path(scratch)
        text = scratch / "text"
        sample_tree(text)

        outputs = {}
        for abi, luajit in compilers.items():
            output = scratch / ("out" + abi)
            result = lua_bytecode.build(abi, luajit, str(text), str(output))
            outputs[abi] = output
            check(result["compiled"] == 2 and result["skipped"] == 1,
                  "abi %s compiles the two Lua files and skips version.json" % abi)
            for relative in ("app/main.lua", "app/closure.lua"):
                data = (output / relative).read_bytes()
                version, flags, header = lua_bytecode.parse_header(data)
                check(version == lua_bytecode.DUMP_VERSION, "abi %s %s dump version 2" % (abi, relative))
                check(flags == lua_bytecode.BUILD_FLAGS[abi],
                      "abi %s %s unstripped flags 0x%02x" % (abi, relative, flags))
                check(lua_bytecode.rewrap(data) == data, "abi %s %s unwrap->rewrap is identical" % (abi, relative))
                check(len(data) > header, "abi %s %s has a prototype payload" % (abi, relative))

            ok, output_text = load_ok(luajit, sorted(output.rglob("*.lua")))
            check(ok, "abi %s dumps load in the matching compiler: %s" % (abi, output_text.strip().splitlines()[-1]))

            other = "64" if abi == "32" else "32"
            ok, output_text = load_ok(compilers[other], sorted(output.rglob("*.lua")))
            check(not ok, "abi %s dumps are refused by the %s-bit compiler" % (abi, other))

            stripped = scratch / ("stripped" + abi)
            lua_bytecode.build(abi, luajit, str(text), str(stripped), strip=True)
            summary = lua_bytecode.verify(abi, luajit, str(text), str(stripped), None)
            check(summary["identity"] == 2, "abi %s verify: identity holds" % abi)
            check(summary["byte_identical"] == 2, "abi %s verify: recompiling text is byte-identical" % abi)
            check(summary["classes"].get("prototype-identical") == 2,
                  "abi %s verify: both members are prototype-identical" % abi)

        ok, _ = load_ok(compilers["32"], [outputs["64"] / "app/main.lua"])
        check(not ok, "a src_64 dump does not load in the src_32 compiler")

        refused = False
        try:
            lua_bytecode.build("32", compilers["32"], str(text), str(text / "inside"))
        except SystemExit:
            refused = True
        check(refused, "build refuses an output inside the input tree")

        # T53 A-267: a literal newline in a directory name splits into two
        # driver lines, and the second one is a traversal back to a source file.
        hostile = scratch / "hostile"
        hostile_source = hostile / "input"
        hostile_source.mkdir(parents=True)
        original = b"return 7\n"
        (hostile_source / "ok.lua").write_bytes(original)
        split = hostile_source / "evil.lua\n.." / "input" / "ok.lua"
        split.parent.mkdir(parents=True)
        split.write_bytes(b"return 9\n")
        refused = False
        try:
            lua_bytecode.build("32", compilers["32"], str(hostile_source), str(hostile / "output"))
        except SystemExit:
            refused = True
        check(refused, "build refuses a filename that splits into a traversal path")
        check((hostile_source / "ok.lua").read_bytes() == original,
              "a refused split filename leaves the input source byte-unchanged")
        check(not (hostile / "output").exists(), "a refused split filename writes nothing")

        broken = scratch / "broken"
        broken.mkdir()
        (broken / "bad.lua").write_text("return (\n")
        failed = False
        try:
            lua_bytecode.build("32", compilers["32"], str(broken), str(scratch / "broken-out"))
        except SystemExit:
            failed = True
        check(failed, "build fails on a syntax error instead of writing a dump")

        info = lua_bytecode.describe(lua_bytecode.abi_of_flags, (outputs["64"] / "app/main.lua").read_bytes())
        check(info["abi"] == "64" and info["flags"] == lua_bytecode.BUILD_FLAGS["64"],
              "inspect reads the ABI from the dump header")

    if FAILURES:
        print("FAILED %d check(s)" % len(FAILURES))
        return 1
    print("ALL CHECKS PASSED")
    return 0


if __name__ == "__main__":
    sys.exit(main())
