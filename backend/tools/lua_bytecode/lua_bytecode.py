"""Turn a Lua text tree into the LuaJIT bytecode the stock client loads, and check it.

The stock client ships assets/src_32 and assets/src_64 as bare LuaJIT bytecode
dumps: no wrapper, no XXTEA envelope, no signature. The container is exactly
lj_bcwrite's output (lj_bcwrite.c: bcwrite_header/bcwrite_footer):

    dump   = ESC 'L' 'J' versionB flagsU [namelenU nameB*] proto 0U
    header = ESC 'L' 'J' versionB flagsU
    flags  = 0x01 BE | 0x02 STRIP | 0x04 FFI | 0x08 FR2

LuaJIT only loads a dump whose FR2 flag matches the build, so the 32-bit ABI
needs a plain LuaJIT 2.1.0-beta3 build and the 64-bit ABI a GC64 build (LJ_FR2
is LJ_GC64 in beta3, lj_arch.h). Both are the version the game embeds
("LuaJIT 2.1.0-beta3" in libcocos2dlua.so).

Usage:
  lua_bytecode.py build  --abi 32|64 --luajit PATH --input DIR --output DIR
  lua_bytecode.py verify --abi 32|64 --luajit PATH --text DIR --stock DIR [--report PATH]
  lua_bytecode.py inspect FILE

Run with the project toolchain: /home/akm/Chatgpt/EOL_Game/.toolchain/bin/python3 -B
"""

import argparse
import hashlib
import os
import shutil
import subprocess
import sys
import tempfile

MAGIC = b"\x1bLJ"
DUMP_VERSION = 2
FLAG_BIG_ENDIAN = 0x01
FLAG_STRIP = 0x02
FLAG_FFI = 0x04
FLAG_FR2 = 0x08
DUMP_FOOTER = b"\x00"

# The stock src_32 dumps carry STRIP only; src_64 adds FR2 (GC64 build).
ABI_FLAGS = {"32": FLAG_STRIP, "64": FLAG_STRIP | FLAG_FR2}

# The wired OTA/APK build keeps debug info (I11A_OTA_RELEASE_V1 ruling 8a), so a
# dump it writes is unstripped: 0x00 on a default build, 0x08 on a GC64 build.
BUILD_FLAGS = {"32": 0, "64": FLAG_FR2}

COMPILE_DRIVER = """\
local srcdir, dstdir = arg[1], arg[2]
local total, failed = 0, 0
for rel in io.lines() do
  total = total + 1
  local chunk, err = loadfile(srcdir .. "/" .. rel)
  if not chunk then
    io.stderr:write("COMPILE_FAIL\\t" .. rel .. "\\t" .. tostring(err) .. "\\n")
    failed = failed + 1
  else
    local handle, openError = io.open(dstdir .. "/" .. rel, "wb")
    if not handle then
      io.stderr:write("WRITE_FAIL\\t" .. rel .. "\\t" .. tostring(openError) .. "\\n")
      failed = failed + 1
    else
      handle:write(string.dump(chunk, true))
      handle:close()
    end
  end
end
io.write("COMPILED ", total - failed, " FAILED ", failed, "\\n")
if failed > 0 then os.exit(1) end
"""

LOAD_DRIVER = """\
local total, failed = 0, 0
for path in io.lines() do
  total = total + 1
  local chunk, err = loadfile(path)
  if not chunk then
    io.stderr:write("LOAD_FAIL\\t" .. path .. "\\t" .. tostring(err) .. "\\n")
    failed = failed + 1
  end
end
io.write("LOADED ", total - failed, " FAILED ", failed, "\\n")
if failed > 0 then os.exit(1) end
"""


class DumpFormatError(Exception):
    pass


def read_uleb128(data, offset):
    value = 0
    shift = 0
    while True:
        if offset >= len(data):
            raise DumpFormatError("truncated ULEB128 at %d" % offset)
        byte = data[offset]
        offset += 1
        value |= (byte & 0x7F) << shift
        if not byte & 0x80:
            return value, offset, offset
        shift += 7
        if shift > 35:
            raise DumpFormatError("oversized ULEB128 at %d" % offset)


def write_uleb128(value):
    out = bytearray()
    while True:
        byte = value & 0x7F
        value >>= 7
        if value:
            out.append(byte | 0x80)
        else:
            out.append(byte)
            return bytes(out)


def parse_header(data):
    """Return (version, flags, header_length). The header is the only wrapper."""
    if data[:3] != MAGIC:
        raise DumpFormatError("missing LuaJIT dump magic")
    if len(data) < 5:
        raise DumpFormatError("truncated dump header")
    version = data[3]
    flags, offset, end = read_uleb128(data, 4)
    if not flags & FLAG_STRIP:
        name_length, offset, _end = read_uleb128(data, offset)
        offset += name_length
        if offset > len(data):
            raise DumpFormatError("chunk name runs past the end")
        end = offset
    return version, flags, end


def wrap_header(version, flags):
    return MAGIC + bytes([version]) + write_uleb128(flags)


def unwrap(data):
    """Strip the container header, returning the prototype payload."""
    _version, _flags, header_length = parse_header(data)
    return data[header_length:]


def rewrap(data):
    """Parse the header and write it back canonically. Identity for both forms."""
    version, flags, header_length = parse_header(data)
    if flags & FLAG_STRIP:
        return wrap_header(version, flags) + data[header_length:]
    _version, offset, _end = read_uleb128(data, 4)
    name_length, name_start, _end = read_uleb128(data, offset)
    name = data[name_start:name_start + name_length]
    return wrap_header(version, flags) + write_uleb128(name_length) + name + data[header_length:]


def describe(abi_of_flags, data):
    version, flags, header_length = parse_header(data)
    return {
        "version": version,
        "flags": flags,
        "abi": abi_of_flags(flags),
        "header_length": header_length,
        "payload_length": len(data) - header_length,
        "sha256": hashlib.sha256(data).hexdigest(),
        "md5": hashlib.md5(data).hexdigest(),
    }


def abi_of_flags(flags):
    return "64" if flags & FLAG_FR2 else "32"


def lua_files(root):
    found = []
    skipped = 0
    for directory, _subdirectories, names in os.walk(root):
        for name in names:
            path = os.path.join(directory, name)
            relative = os.path.relpath(path, root)
            if name.endswith(".lua"):
                found.append(relative)
            else:
                skipped += 1
    found.sort()
    return found, skipped


def digest_manifest(entries):
    """Hash the sorted 'relative path NUL sha256' list with md5 and sha256."""
    manifest = b"".join((relative + "\0" + digest + "\n").encode() for relative, digest in sorted(entries))
    return hashlib.md5(manifest).hexdigest(), hashlib.sha256(manifest).hexdigest()


def path_refusal(relative):
    """Why a walk-relative path must not reach the compiler, or None.

    The driver reads one path per line and joins it to both roots, so a name
    that splits into several lines, names an absolute path or climbs out of a
    root could compile and then overwrite a file outside the output tree.
    """
    if relative == "":
        return "empty path"
    if os.path.isabs(relative) or relative.startswith("\\"):
        return "absolute path"
    if any(character in relative for character in ("\x00", "\r", "\n")):
        return "control character"
    if ".." in relative.split("/"):
        return "parent directory component"
    return None


def check_relative_paths(input_root, output_root, relatives):
    """Refuse every unsafe relative path before any directory or compiler work."""
    for relative in relatives:
        refusal = path_refusal(relative)
        if refusal:
            raise SystemExit("input path %r refused: %s" % (relative, refusal))
        for root in (input_root, output_root):
            if not os.path.realpath(os.path.join(root, relative)).startswith(root + os.sep):
                raise SystemExit("input path %r resolves outside %s" % (relative, root))


def file_digests(root, relatives):
    entries = []
    for relative in relatives:
        with open(os.path.join(root, relative), "rb") as handle:
            entries.append((relative, hashlib.sha256(handle.read()).hexdigest()))
    return entries


def write_driver(work_dir, name, content):
    path = os.path.join(work_dir, name)
    with open(path, "w") as handle:
        handle.write(content)
    return path


def compile_tree_path():
    """The one canonical compiler driver, beside the otabuild package."""
    override = os.environ.get("GXB_COMPILE_TREE")
    if override:
        return override
    root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    candidate = os.path.join(root, "internal", "application", "otabuild", "luacompile", "compile_tree.lua")
    if os.path.isfile(candidate):
        return candidate
    raise SystemExit("compile_tree.lua not found; set GXB_COMPILE_TREE to its path")


def run_luajit(luajit, driver, arguments, standard_input):
    command = [luajit, "-joff", driver] + arguments
    completed = subprocess.run(command, input=standard_input, capture_output=True, text=True)
    if completed.returncode != 0:
        sys.stderr.write(completed.stderr)
        raise SystemExit("luajit %s failed with %d" % (os.path.basename(driver), completed.returncode))
    return completed


def check_build(luajit, abi, work_dir):
    """Compile one trivial file and refuse a build whose dump flags do not match the ABI."""
    probe_dir = tempfile.mkdtemp(prefix="probe-", dir=work_dir)
    with open(os.path.join(probe_dir, "probe.lua"), "w") as handle:
        handle.write("return 1\n")
    output_dir = os.path.join(probe_dir, "out")
    os.makedirs(output_dir)
    driver = write_driver(work_dir, "compile.lua", COMPILE_DRIVER)
    run_luajit(luajit, driver, [probe_dir, output_dir], "probe.lua\n")
    with open(os.path.join(output_dir, "probe.lua"), "rb") as handle:
        data = handle.read()
    version, flags, _header = parse_header(data)
    if version != DUMP_VERSION:
        raise SystemExit("%s writes dump version %d, the client loads %d" % (luajit, version, DUMP_VERSION))
    if flags != ABI_FLAGS[abi]:
        raise SystemExit(
            "%s writes dump flags 0x%02x, the %s-bit ABI needs 0x%02x (strip|fr2 build mismatch)"
            % (luajit, flags, abi, ABI_FLAGS[abi]))


def build(abi, luajit, input_dir, output_dir, strip=False):
    if not os.path.isdir(input_dir):
        raise SystemExit("input tree %s does not exist" % input_dir)
    input_root = os.path.realpath(input_dir)
    output_root = os.path.realpath(output_dir)
    if output_root == input_root or output_root.startswith(input_root + os.sep):
        raise SystemExit("output %s is inside the input tree; refusing to overwrite it" % output_dir)
    relatives, skipped = lua_files(input_dir)
    if not relatives:
        raise SystemExit("input tree %s holds no .lua file" % input_dir)
    check_relative_paths(input_root, output_root, relatives)
    os.makedirs(output_root, exist_ok=True)
    for relative in relatives:
        os.makedirs(os.path.dirname(os.path.join(output_root, relative)) or output_root, exist_ok=True)
    # The probe always sees the compiler's unstripped FR2 flags; strip only
    # changes the dumps the driver writes.
    probe_flags = BUILD_FLAGS[abi]
    output_flags = ABI_FLAGS[abi] if strip else BUILD_FLAGS[abi]
    # One compile implementation: the driver probes the compiler, compiles with
    # the client chunk name and loads every dump back before it counts.
    run_luajit(luajit, compile_tree_path(),
               ["%02x" % probe_flags, input_root, output_root, "src_%s/" % abi, "1" if strip else "0"],
               "\n".join(relatives) + "\n")
    for relative in relatives:
        with open(os.path.join(output_root, relative), "rb") as handle:
            data = handle.read()
        version, written_flags, _header = parse_header(data)
        if version != DUMP_VERSION or written_flags != output_flags:
            raise SystemExit("%s: version %d flags 0x%02x, expected version %d flags 0x%02x"
                             % (relative, version, written_flags, DUMP_VERSION, output_flags))
    return {"compiled": len(relatives), "skipped": skipped}


def load_check(luajit, root, relatives, work_dir):
    driver = write_driver(work_dir, "load.lua", LOAD_DRIVER)
    paths = "\n".join(os.path.join(root, relative) for relative in relatives) + "\n"
    run_luajit(luajit, driver, [], paths)


def prototype_report(luajit, pairs, work_dir):
    """Run proto_compare.lua over 'relative<TAB>text<TAB>dump' lines."""
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "proto_compare.lua")
    completed = run_luajit(luajit, script, [], pairs)
    rows = []
    for line in completed.stdout.splitlines():
        fields = line.split("\t")
        if len(fields) < 22:
            continue
        rows.append({
            "relative": fields[0],
            "protos": int(fields[2]),
            "protos_differ": int(fields[3]),
            "protos_shape": int(fields[4]),
            "protos_instructions": int(fields[5]),
            "protos_constants": int(fields[6]),
            "instructions_compared": int(fields[7]),
            "instructions_differ": int(fields[8]),
            "slot_differ": int(fields[12]),
            "upvalue_differ": int(fields[11]),
            "instruction_count_differ": int(fields[13]),
            "opcode_sequence": fields[19],
            "constant_set": fields[20],
            "number_set": fields[21],
        })
    return rows


def classify_member(row):
    if row["protos_differ"] == 0:
        return "prototype-identical"
    if row["opcode_sequence"] == "opcode_seq_equal":
        if row["constant_set"] == "const_set_equal" and row["number_set"] == "num_set_equal":
            return "operand-only (same opcodes and constants)"
        return "same opcode sequence, different constants"
    return "different opcode sequence"


def verify(abi, luajit, text_dir, stock_dir, report_path):
    relatives, skipped = lua_files(stock_dir)
    text_relatives, _text_skipped = lua_files(text_dir)
    missing = sorted(set(relatives) - set(text_relatives))
    if missing:
        raise SystemExit("text tree %s is missing %d stock members, first %s" % (text_dir, len(missing), missing[0]))
    with tempfile.TemporaryDirectory(prefix="lua-bytecode-verify-") as work_dir:
        check_build(luajit, abi, work_dir)

        identity = 0
        format_ok = 0
        stock_digests = []
        for relative in relatives:
            with open(os.path.join(stock_dir, relative), "rb") as handle:
                data = handle.read()
            version, flags, _header = parse_header(data)
            if version != DUMP_VERSION or flags != ABI_FLAGS[abi]:
                raise SystemExit("%s: version %d flags 0x%02x, expected version %d flags 0x%02x"
                                 % (relative, version, flags, DUMP_VERSION, ABI_FLAGS[abi]))
            format_ok += 1
            if rewrap(data) == data:
                identity += 1
            stock_digests.append((relative, hashlib.sha256(data).hexdigest()))
        load_check(luajit, stock_dir, relatives, work_dir)

        compiled_dir = os.path.join(work_dir, "compiled")
        os.makedirs(compiled_dir)
        result = build(abi, luajit, text_dir, compiled_dir, strip=True)
        compiled_relatives, _compiled_skipped = lua_files(compiled_dir)

        byte_identical = 0
        compiled_digests = []
        for relative in relatives:
            with open(os.path.join(stock_dir, relative), "rb") as handle:
                stock = handle.read()
            with open(os.path.join(compiled_dir, relative), "rb") as handle:
                compiled = handle.read()
            compiled_digests.append((relative, hashlib.sha256(compiled).hexdigest()))
            if stock == compiled:
                byte_identical += 1
        load_check(luajit, compiled_dir, compiled_relatives, work_dir)

        pairs = "\n".join(
            "%s\t%s\t%s" % (relative, os.path.join(text_dir, relative), os.path.join(stock_dir, relative))
            for relative in relatives) + "\n"
        rows = prototype_report(luajit, pairs, work_dir)

    stock_md5, stock_sha256 = digest_manifest(stock_digests)
    compiled_md5, compiled_sha256 = digest_manifest(compiled_digests)
    classes = {}
    for row in rows:
        name = classify_member(row)
        classes[name] = classes.get(name, 0) + 1
    protos = sum(row["protos"] for row in rows)
    protos_differ = sum(row["protos_differ"] for row in rows)
    instructions = sum(row["instructions_compared"] for row in rows)
    instructions_differ = sum(row["instructions_differ"] for row in rows)

    summary = {
        "abi": abi,
        "container": "raw LuaJIT dump, version %d, flags 0x%02x" % (DUMP_VERSION, ABI_FLAGS[abi]),
        "stock_members": len(relatives),
        "skipped_members": skipped,
        "header_format_ok": format_ok,
        "identity": identity,
        "stock_md5": stock_md5,
        "stock_sha256": stock_sha256,
        "compiled": result["compiled"],
        "byte_identical": byte_identical,
        "compiled_md5": compiled_md5,
        "compiled_sha256": compiled_sha256,
        "protos": protos,
        "protos_differ": protos_differ,
        "instructions": instructions,
        "instructions_differ": instructions_differ,
        "classes": classes,
        "rows": rows,
    }
    print_summary(summary)
    if report_path:
        write_report(report_path, summary)
    return summary


def print_summary(summary):
    print("abi              %s  (%s)" % (summary["abi"], summary["container"]))
    print("stock members    %d lua, %d non-lua skipped" % (summary["stock_members"], summary["skipped_members"]))
    print("header format    %d/%d parse as the expected dump" % (summary["header_format_ok"], summary["stock_members"]))
    print("identity         %d/%d unwrap->rewrap byte-identical" % (summary["identity"], summary["stock_members"]))
    print("  stock md5      %s" % summary["stock_md5"])
    print("  stock sha256   %s" % summary["stock_sha256"])
    print("compiled         %d files" % summary["compiled"])
    print("byte-identical   %d/%d members match the stock dump" % (summary["byte_identical"], summary["stock_members"]))
    print("  compiled md5   %s" % summary["compiled_md5"])
    print("  compiled sha256 %s" % summary["compiled_sha256"])
    print("prototypes       %d compared, %d differ (%.2f%%)"
          % (summary["protos"], summary["protos_differ"], 100.0 * summary["protos_differ"] / summary["protos"]))
    print("instructions     %d compared, %d differ (%.3f%%)"
          % (summary["instructions"], summary["instructions_differ"],
             100.0 * summary["instructions_differ"] / summary["instructions"]))
    for name in sorted(summary["classes"]):
        print("  %-46s %5d" % (name, summary["classes"][name]))


def write_report(path, summary):
    columns = ["relative", "protos", "protos_differ", "protos_shape", "protos_instructions",
               "protos_constants", "instructions_compared", "instructions_differ", "slot_differ",
               "upvalue_differ", "instruction_count_differ", "opcode_sequence", "constant_set",
               "number_set", "class"]
    with open(path, "w") as handle:
        handle.write("\t".join(columns) + "\n")
        for row in summary["rows"]:
            values = [str(row[column]) if column != "class" else classify_member(row) for column in columns]
            handle.write("\t".join(values) + "\n")


def inspect(path):
    with open(path, "rb") as handle:
        data = handle.read()
    info = describe(abi_of_flags, data)
    print("version      %d" % info["version"])
    print("flags        0x%02x (%s)" % (info["flags"], ", ".join(
        name for name, bit in (("big-endian", FLAG_BIG_ENDIAN), ("strip", FLAG_STRIP),
                               ("ffi", FLAG_FFI), ("fr2/gc64", FLAG_FR2)) if info["flags"] & bit) or "none"))
    print("abi          src_%s" % info["abi"])
    print("header       %d bytes, payload %d bytes" % (info["header_length"], info["payload_length"]))
    print("md5          %s" % info["md5"])
    print("sha256       %s" % info["sha256"])


def main(argv):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    subparsers = parser.add_subparsers(dest="command", required=True)

    build_parser = subparsers.add_parser("build", help="compile a Lua text tree into stock-format dumps")
    build_parser.add_argument("--abi", required=True, choices=sorted(ABI_FLAGS))
    build_parser.add_argument("--luajit", required=True, help="matching LuaJIT 2.1.0-beta3 executable")
    build_parser.add_argument("--input", required=True, help="Lua text tree")
    build_parser.add_argument("--output", required=True, help="output tree, outside the input")

    verify_parser = subparsers.add_parser("verify", help="identity, compile, prototype and load checks")
    verify_parser.add_argument("--abi", required=True, choices=sorted(ABI_FLAGS))
    verify_parser.add_argument("--luajit", required=True, help="matching LuaJIT 2.1.0-beta3 executable")
    verify_parser.add_argument("--text", required=True, help="decompiled Lua text tree")
    verify_parser.add_argument("--stock", required=True, help="stock bytecode tree (assets/src_32 or src_64)")
    verify_parser.add_argument("--report", help="write one TSV row per member here")

    inspect_parser = subparsers.add_parser("inspect", help="print one dump's container fields")
    inspect_parser.add_argument("file")

    arguments = parser.parse_args(argv)
    if arguments.command == "build":
        result = build(arguments.abi, arguments.luajit, arguments.input, arguments.output)
        print("compiled %d lua files, skipped %d non-lua members" % (result["compiled"], result["skipped"]))
        return 0
    if arguments.command == "verify":
        verify(arguments.abi, arguments.luajit, arguments.text, arguments.stock, arguments.report)
        return 0
    inspect(arguments.file)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
