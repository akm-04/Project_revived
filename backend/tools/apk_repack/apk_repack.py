#!/usr/bin/env python3
"""Rebuild the stock GXB1 client APK while changing only the members the patch owns.

The old pipeline (inputs/Supplimental_Materials/gxb_workshop/app_repack/patch_game_v2.sh) decoded the whole
APK with apktool and rebuilt it with aapt2, which renamed 430 resource paths, re-encoded 369 resource
members and dropped 30 AndroidX version markers. Here base.apk is copied member by member: every member the
patch does not own is written back with its exact compressed bytes, CRC, method and order. Only these change:

  * the 8 origin-bearing Lua members (origins rewritten in the decompiled text, then compiled per
    ABI with the OTA's own driver, compile_tree.lua),
  * the 3 mod files,
  * classes.dex, because the two smali edits (SDK base URL, getGoogleDNS) live in it.

The result is zipaligned and signed v1+v2+v3 with the uber-apk-signer debug keystore the project already
uses, so an installed debug build can still update in place. A verify step prints every member that differs
from base.apk and refuses the build when anything outside the expected set changed.

Run with the project interpreter:
  .toolchain/bin/python3 -I -B tools/apk_repack/apk_repack.py \
      --engine-origin http://192.168.1.50:18853 --sdk-origin http://192.168.1.50:18855/ \
      --base-apk inputs/client_baseline/base.apk --out build/gxb-patched.apk
"""

import argparse
import hashlib
import os
import re
import shutil
import struct
import subprocess
import sys
import tempfile
import zipfile
import zlib
from dataclasses import dataclass
from pathlib import Path
from urllib.parse import urlsplit

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "lua_bytecode"))
import lua_bytecode  # noqa: E402  (the shared Lua text -> LuaJIT dump tool)

# GXB_REPO_ROOT lets a worker tree point at the canonical checkout, which owns inputs/.
REPO_ROOT = Path(os.environ.get("GXB_REPO_ROOT") or Path(__file__).resolve().parents[2])
APP_REPACK_ROOT = REPO_ROOT / "inputs" / "Supplimental_Materials" / "gxb_workshop" / "app_repack"
DEFAULT_JAR_DIR = APP_REPACK_ROOT / "tools"
DEFAULT_ORIGIN_LUA_DIR = APP_REPACK_ROOT / "origin_lua"
DEFAULT_MODS_DIR = APP_REPACK_ROOT / "mods"
DEFAULT_DEX_CACHE = Path.home() / ".cache" / "gxb-apk-repack" / "dex"

BASE_APK_SHA256 = "11e80f259db780feb916a8fdc7bab802c2740087a31652e2977c7de6f755595f"
APKTOOL_SHA256 = "7956eb04194300ce0d0a84ad18771eebc94b89fb8d1ddcce8ea4c056818646f4"
UBER_APK_SIGNER_SHA256 = "e1299fd6fcf4da527dd53735b56127e8ea922a321128123b9c32d619bba1d835"
UBER_DEBUG_CERT_SHA256 = "1e08a903aef9c3a721510b64ec764d01d3d094eb954161b62544ea8f187b5953"

LUA_ABIS = ("src_32", "src_64")
# Each stock prefix needs its own compiler: src_32 is a default build, src_64 a GC64 build.
LUA_ABI_COMPILERS = {"src_32": ("32", "GXB_LUAJIT_32"), "src_64": ("64", "GXB_LUAJIT_64")}
LUA_MEMBERS = ("UpdateScene.lua", "UpdateScene_64.lua", "data/tables/misc.lua", "data/tables/misc1.lua")
ENGINE_ORIGIN_LITERALS = (
    b"http://xuemeien.carolgames.com:9000",
    b"http://119.81.215.217:9000",
    b"http://203.74.199.17:9000",
)
EXPECTED_LUA_ORIGIN_COUNTS = {
    "UpdateScene.lua": {b"http://xuemeien.carolgames.com:9000": 1, b"http://119.81.215.217:9000": 2},
    "UpdateScene_64.lua": {b"http://xuemeien.carolgames.com:9000": 1, b"http://119.81.215.217:9000": 2},
    "data/tables/misc.lua": {b"http://203.74.199.17:9000": 1},
    "data/tables/misc1.lua": {b"http://203.74.199.17:9000": 1},
}
SDK_URL_PATTERN = re.compile(rb"https?://mhome\.carolgames\.com/")
SDK_ORIGIN_LITERAL = b"https://mhome.carolgames.com/"
CONSTANT_SMALI = "smali/com/xyd/platform/android/Constant.smali"
XINYD_UTILS_SMALI = "smali/com/xyd/platform/android/utility/XinydUtils.smali"
GOOGLE_DNS_MARKER = ".method public static getGoogleDNS("
HOST_PATTERN = re.compile(r"^[A-Za-z0-9.-]+$")
# An origin is substituted raw into quoted Lua and smali strings, so only URL-safe characters are accepted:
# scheme, host, optional port and a path of [A-Za-z0-9._~/-]. Counts are checked per member below.
ORIGIN_PATTERN = re.compile(r"https?://[A-Za-z0-9.-]+(?::[0-9]{1,5})?(?:/[A-Za-z0-9._~/-]*)*")

SIGNATURE_MEMBER = re.compile(r"^META-INF/(?:MANIFEST\.MF|[^/]+\.(?:SF|RSA|DSA|EC))$", re.IGNORECASE)
# The stock source stamp is not a signature file; uber-apk-signer removes it because the signature it
# attests to is replaced.
SOURCE_STAMP_MEMBER = "stamp-cert-sha256"
EMULATOR_HOST = "10.0.2.2"
DEFLATE_LEVEL = 9
DEX_CACHE_SCHEMA = "t0088-v1"
DEX_HEADER_PATTERN = re.compile(rb"^dex\n0[0-9]{2}\x00")

ZIP_LOCAL_SIG = b"PK\x03\x04"
ZIP_CENTRAL_SIG = b"PK\x01\x02"
ZIP_END_SIG = b"PK\x05\x06"
LOCAL_HEADER = struct.Struct("<4s5H3I2H")
CENTRAL_HEADER = struct.Struct("<4s6H3I5H2I")
END_HEADER = struct.Struct("<4s4H2IH")


class BuildError(RuntimeError):
    pass


@dataclass
class Member:
    name: str
    method: int
    flags: int
    dos_time: int
    dos_date: int
    crc: int
    compress_size: int
    file_size: int
    version_needed: int
    header_offset: int
    create_version: int
    create_system: int
    internal_attr: int
    external_attr: int
    raw: bytes

    def data_offset(self) -> int:
        name_length, extra_length = struct.unpack_from("<HH", self.raw, LOCAL_HEADER.size - 4)
        return LOCAL_HEADER.size + name_length + extra_length

    def compressed(self) -> bytes:
        return self.raw[self.data_offset():self.data_offset() + self.compress_size]

    def content(self) -> bytes:
        data = self.compressed()
        if self.method == zipfile.ZIP_STORED:
            return data
        if self.method != zipfile.ZIP_DEFLATED:
            raise BuildError("{} uses unsupported compression method {}".format(self.name, self.method))
        return zlib.decompress(data, -15)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for block in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def fail(message: str) -> None:
    raise BuildError(message)


def run(command: list[str], cwd: Path | None = None) -> subprocess.CompletedProcess:
    result = subprocess.run(command, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    if result.returncode != 0:
        fail("command failed ({}): {}\n{}".format(result.returncode, " ".join(command), result.stdout[-4000:]))
    return result


def validate_origins(engine_origin: str, sdk_origin: str, emulator: bool) -> str:
    if engine_origin.endswith("/"):
        fail("--engine-origin must not end with a slash: {!r}".format(engine_origin))
    if not sdk_origin.endswith("/"):
        fail("--sdk-origin must end with a slash: {!r}".format(sdk_origin))
    hosts = {}
    for option, origin in (("--engine-origin", engine_origin), ("--sdk-origin", sdk_origin)):
        if not ORIGIN_PATTERN.fullmatch(origin):
            fail(
                "{} is not an http(s) origin of URL-safe characters (scheme, host, optional port, "
                "path [A-Za-z0-9._~/-]): {!r}".format(option, origin)
            )
        hosts[option] = urlsplit(origin).hostname
    if not emulator and EMULATOR_HOST in hosts.values():
        fail(
            "{} is only reachable from an Android emulator; pass --emulator or use the host's LAN address".format(
                EMULATOR_HOST
            )
        )
    return hosts["--sdk-origin"]


def read_members(apk_path: Path) -> list[Member]:
    apk_size = apk_path.stat().st_size
    members = []
    with open(apk_path, "rb") as handle, zipfile.ZipFile(handle) as archive:
        for info in archive.infolist():
            handle.seek(info.header_offset)
            header = handle.read(LOCAL_HEADER.size)
            if len(header) != LOCAL_HEADER.size:
                fail("truncated local header for {}".format(info.filename))
            (signature, version_needed, flags, method, dos_time, dos_date, crc, compress_size,
             file_size, name_length, extra_length) = LOCAL_HEADER.unpack(header)
            if signature != ZIP_LOCAL_SIG:
                fail("bad local header signature for {}".format(info.filename))
            if flags & 0x0008:
                fail("{} uses a data descriptor; this writer copies local records verbatim".format(info.filename))
            if (method, crc, compress_size, file_size) != (
                    info.compress_type, info.CRC, info.compress_size, info.file_size):
                fail("local header and central directory disagree for {}".format(info.filename))
            raw_length = LOCAL_HEADER.size + name_length + extra_length + compress_size
            if info.header_offset + raw_length > apk_size:
                fail("member {} runs past the end of {}".format(info.filename, apk_path))
            handle.seek(info.header_offset)
            members.append(
                Member(
                    name=info.filename,
                    method=method,
                    flags=flags,
                    dos_time=dos_time,
                    dos_date=dos_date,
                    crc=crc,
                    compress_size=compress_size,
                    file_size=file_size,
                    version_needed=version_needed,
                    header_offset=info.header_offset,
                    create_version=info.create_version,
                    create_system=info.create_system,
                    internal_attr=info.internal_attr,
                    external_attr=info.external_attr,
                    raw=handle.read(raw_length),
                )
            )
    return members


def encode_content(content: bytes, stock_method: int) -> tuple[bytes, int, int, int]:
    if stock_method == zipfile.ZIP_STORED:
        return content, zlib.crc32(content) & 0xFFFFFFFF, len(content), zipfile.ZIP_STORED
    compressor = zlib.compressobj(DEFLATE_LEVEL, zlib.DEFLATED, -15)
    compressed = compressor.compress(content) + compressor.flush()
    return compressed, zlib.crc32(content) & 0xFFFFFFFF, len(content), zipfile.ZIP_DEFLATED


def write_apk(target_path: Path, members: list[Member], replacements: dict[str, bytes]) -> None:
    if target_path.exists():
        target_path.unlink()
    target_path.parent.mkdir(parents=True, exist_ok=True)
    central = []
    with open(target_path, "wb") as handle:
        for member in members:
            name_bytes = member.name.encode("utf-8")
            offset = handle.tell()
            if member.name in replacements:
                data, crc, file_size, method = encode_content(replacements[member.name], member.method)
                header = LOCAL_HEADER.pack(
                    ZIP_LOCAL_SIG, member.version_needed, 0, method, member.dos_time, member.dos_date,
                    crc, len(data), file_size, len(name_bytes), 0,
                )
                handle.write(header)
                handle.write(name_bytes)
                handle.write(data)
                compress_size, flags = len(data), 0
            else:
                handle.write(member.raw)
                crc = member.crc
                compress_size = member.compress_size
                file_size = member.file_size
                method = member.method
                flags = member.flags
            central.append(
                CENTRAL_HEADER.pack(
                    ZIP_CENTRAL_SIG, (member.create_system << 8) | member.create_version, member.version_needed,
                    flags, method, member.dos_time, member.dos_date, crc, compress_size, file_size,
                    len(name_bytes), 0, 0, 0, member.internal_attr, member.external_attr, offset,
                ) + name_bytes
            )
        central_offset = handle.tell()
        directory = b"".join(central)
        handle.write(directory)
        handle.write(END_HEADER.pack(ZIP_END_SIG, 0, 0, len(central), len(central), len(directory), central_offset, 0))


def is_signature_member(name: str) -> bool:
    return bool(SIGNATURE_MEMBER.match(name))


def render_lua_member(content: bytes, engine_origin: bytes, relative_path: str) -> bytes:
    expected = EXPECTED_LUA_ORIGIN_COUNTS[relative_path]
    counts = {literal: content.count(literal) for literal in ENGINE_ORIGIN_LITERALS}
    observed = {literal: count for literal, count in counts.items() if count}
    if observed != expected:
        fail(
            "{}: stock engine origins {} do not match the expected {}; the decompiled source or the stock APK changed".format(
                relative_path,
                {key.decode(): value for key, value in observed.items()},
                {key.decode(): value for key, value in expected.items()},
            )
        )
    for literal in ENGINE_ORIGIN_LITERALS:
        content = content.replace(literal, engine_origin)
    if any(literal in content for literal in ENGINE_ORIGIN_LITERALS):
        fail("{}: a stock engine origin survived the rewrite".format(relative_path))
    return content


def lua_compiler(abi_prefix: str) -> str:
    _abi, environment_key = LUA_ABI_COMPILERS[abi_prefix]
    compiler = os.environ.get(environment_key, "").strip()
    if not compiler or not os.access(compiler, os.X_OK):
        fail("{} must name the {} LuaJIT 2.1.0-beta3 compiler".format(environment_key, abi_prefix))
    return compiler


def compile_lua_members(origin_lua_dir: Path, engine_origin: bytes, work_dir: Path) -> dict[str, bytes]:
    """Render each origin-bearing member, load-check the text, then compile and load-check its dump.

    The compile runs the OTA's own driver, compile_tree.lua, with the same ABI prefix and unstripped
    flags (I11A_OTA_RELEASE_V1 ruling 8d), so APK and OTA bytecode are produced by the same code.
    """
    replacements = {}
    for abi_prefix in LUA_ABIS:
        abi, _environment_key = LUA_ABI_COMPILERS[abi_prefix]
        compiler = lua_compiler(abi_prefix)
        text_root = work_dir / "lua-text" / abi_prefix
        dump_root = work_dir / "lua-dump" / abi_prefix
        for relative in LUA_MEMBERS:
            source = origin_lua_dir / abi_prefix / relative
            if not source.is_file():
                fail("missing decompiled source: {}".format(source))
            target = text_root / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(render_lua_member(source.read_bytes(), engine_origin, relative))
        try:
            lua_bytecode.load_check(compiler, str(text_root), list(LUA_MEMBERS), str(work_dir))
            lua_bytecode.build(abi, compiler, str(text_root), str(dump_root))
            lua_bytecode.load_check(compiler, str(dump_root), list(LUA_MEMBERS), str(work_dir))
        except SystemExit as error:
            fail("{}: LuaJIT compilation failed: {}".format(abi_prefix, error))
        for relative in LUA_MEMBERS:
            replacements["assets/{}/{}".format(abi_prefix, relative)] = (dump_root / relative).read_bytes()
    return replacements


def patch_constant_smali(text: str, sdk_origin: str) -> str:
    patched, count = SDK_URL_PATTERN.subn(sdk_origin.encode("utf-8"), text.encode("utf-8"))
    if count == 0:
        fail("{} has no {} literal".format(CONSTANT_SMALI, SDK_ORIGIN_LITERAL.decode()))
    return patched.decode("utf-8")


def patch_google_dns(text: str, sdk_host: str) -> str:
    if not HOST_PATTERN.match(sdk_host):
        fail("unexpected SDK host for the smali patch: {!r}".format(sdk_host))
    head, marker, tail = text.partition(GOOGLE_DNS_MARKER)
    if not marker:
        fail("{} has no getGoogleDNS method".format(XINYD_UTILS_SMALI))
    _body, end, rest = tail.partition(".end method")
    if not end:
        fail("{} getGoogleDNS has no .end method".format(XINYD_UTILS_SMALI))
    body = ')Ljava/lang/String;\n    .registers 1\n\n    const-string v0, "{}"\n\n    return-object v0\n'.format(sdk_host)
    return head + marker + body + end + rest


def dex_cache_key(base_sha256: str, apktool_sha256: str, sdk_origin: str, sdk_host: str) -> str:
    material = "\0".join((DEX_CACHE_SCHEMA, base_sha256, apktool_sha256, sdk_origin, sdk_host))
    return sha256_bytes(material.encode("utf-8"))


def dex_cache_digest_path(cached: Path) -> Path:
    return cached.with_name(cached.name + ".sha256")


def is_dex_file(content: bytes) -> bool:
    return DEX_HEADER_PATTERN.match(content) is not None


def read_cached_dex(cached: Path) -> bytes | None:
    """Return a cached classes.dex only when its header and recorded sha256 both hold."""
    digest_path = dex_cache_digest_path(cached)
    if not (cached.is_file() and digest_path.is_file()):
        return None
    content = cached.read_bytes()
    if not is_dex_file(content):
        return None
    if digest_path.read_text(encoding="ascii").strip() != sha256_bytes(content):
        return None
    return content


def discard_cached_dex(cached: Path) -> None:
    for path in (cached, dex_cache_digest_path(cached)):
        if path.exists():
            path.unlink()


def store_cached_dex(cached: Path, content: bytes) -> None:
    cached.parent.mkdir(parents=True, exist_ok=True)
    temporary = cached.with_suffix(".tmp")
    temporary.write_bytes(content)
    os.replace(temporary, cached)
    dex_cache_digest_path(cached).write_text(sha256_bytes(content) + "\n", encoding="ascii")


def build_classes_dex(
    base_apk: Path, base_sha256: str, apktool_jar: Path, apktool_sha256: str,
    sdk_origin: str, sdk_host: str, work_dir: Path, cache_key: str, dex_cache: Path,
) -> tuple[bytes, bool]:
    cached = dex_cache / cache_key / "classes.dex"
    cached_content = read_cached_dex(cached)
    if cached_content is not None:
        return cached_content, True
    if cached.exists() or dex_cache_digest_path(cached).exists():
        print("dex cache: discarding an entry without a matching dex header and sha256: {}".format(cached))
        discard_cached_dex(cached)

    decoded = work_dir / "decoded"
    if decoded.exists():
        shutil.rmtree(decoded)
    run(["java", "-jar", str(apktool_jar), "d", "-r", "-f", str(base_apk), "-o", str(decoded)])

    constant = decoded / CONSTANT_SMALI
    xinyd = decoded / XINYD_UTILS_SMALI
    for path in (constant, xinyd):
        if not path.is_file():
            fail("apktool did not decode {}".format(path))
    constant.write_text(patch_constant_smali(constant.read_text(encoding="utf-8"), sdk_origin), encoding="utf-8")
    xinyd.write_text(patch_google_dns(xinyd.read_text(encoding="utf-8"), sdk_host), encoding="utf-8")

    rebuilt = work_dir / "rebuilt.apk"
    run(["java", "-jar", str(apktool_jar), "b", str(decoded), "-o", str(rebuilt)])
    with zipfile.ZipFile(rebuilt) as archive:
        if "classes.dex" not in archive.namelist():
            fail("apktool rebuild produced no classes.dex")
        classes_dex = archive.read("classes.dex")
    if not is_dex_file(classes_dex):
        fail("rebuilt classes.dex is not a dex file")

    store_cached_dex(cached, classes_dex)
    return classes_dex, False


def content_hashes(members: list[Member]) -> dict[str, str]:
    return {member.name: sha256_bytes(member.content()) for member in members}


def diff_members(
    base_members: list[Member], built_members: list[Member], expected_changed: set[str],
    allowed_removed: set[str], allowed_added: set[str],
) -> tuple[list[tuple[str, str, str, int, int]], list[str], list[str]]:
    base = {member.name: member for member in base_members}
    built = {member.name: member for member in built_members}
    base_hashes = content_hashes(base_members)
    built_hashes = content_hashes(built_members)
    changed = [
        (name, base_hashes[name], built_hashes[name], base[name].file_size, built[name].file_size)
        for name in built
        if name in base and base_hashes[name] != built_hashes[name]
    ]
    unexpected = sorted({entry[0] for entry in changed} - expected_changed)
    missing = sorted(expected_changed - {entry[0] for entry in changed})
    if unexpected:
        fail("unexpected content changes: {}".format(", ".join(unexpected)))
    if missing:
        fail("expected changes did not happen: {}".format(", ".join(missing)))
    removed = sorted(set(base) - set(built))
    added = sorted(set(built) - set(base))
    if set(removed) - allowed_removed:
        fail("unexpected removals: {}".format(", ".join(sorted(set(removed) - allowed_removed))))
    if allowed_removed - set(removed):
        fail("expected removals did not happen: {}".format(", ".join(sorted(allowed_removed - set(removed)))))
    if set(added) - allowed_added:
        fail("unexpected additions: {}".format(", ".join(sorted(set(added) - allowed_added))))
    return changed, removed, added


def assert_stock_compression(base_members: list[Member], built_members: list[Member]) -> None:
    base = {member.name: member for member in base_members}
    for member in built_members:
        original = base.get(member.name)
        if original is None:
            continue
        if original.content() != member.content():
            continue
        if original.method != member.method:
            fail("{} changed compression method".format(member.name))
        if original.crc != member.crc:
            fail("{} changed CRC".format(member.name))
        if original.compressed() != member.compressed():
            fail("{} changed compressed bytes".format(member.name))


def verify_signature(apk_path: Path, uber_jar: Path, work_dir: Path) -> None:
    if shutil.which("apksigner"):
        output = run(["apksigner", "verify", "--print-certs", "-v", str(apk_path)]).stdout
        for scheme in ("1", "2", "3"):
            marker = "Verified using v{} scheme (APK Signature Scheme v{})".format(scheme, scheme)
            if "{}: true".format(marker) not in output:
                fail("apksigner did not confirm the v{} signature:\n{}".format(scheme, output[-2000:]))
        return
    output = run([
        "java", "-jar", str(uber_jar), "-y", "--verifySha256", UBER_DEBUG_CERT_SHA256,
        "-a", str(apk_path), "-o", str(work_dir / "verify"),
    ]).stdout
    if "signature verified" not in output or "[v1, v2, v3]" not in output:
        fail("uber-apk-signer did not confirm v1+v2+v3:\n{}".format(output[-2000:]))
    if "zipalign verified" not in output:
        fail("uber-apk-signer did not confirm alignment:\n{}".format(output[-2000:]))


def assert_alignment(members: list[Member]) -> None:
    for member in members:
        if member.method != zipfile.ZIP_STORED:
            continue
        if (member.header_offset + member.data_offset()) % 4:
            fail("stored member {} is not 4-byte aligned".format(member.name))


def format_changed_table(changed: list[tuple[str, str, str, int, int]]) -> str:
    lines = ["changed members ({}):".format(len(changed)),
             "  path | old sha256 | new sha256 | old bytes | new bytes"]
    lines.extend(
        "  {} | {} | {} | {} | {}".format(name, old_hash, new_hash, old_size, new_size)
        for name, old_hash, new_hash, old_size, new_size in changed
    )
    return "\n".join(lines)


def repack(args: argparse.Namespace) -> int:
    engine_origin = args.engine_origin
    sdk_origin = args.sdk_origin
    sdk_host = validate_origins(engine_origin, sdk_origin, args.emulator)

    base_apk = Path(args.base_apk)
    if not base_apk.is_file():
        fail("base APK not found: {}".format(base_apk))
    base_sha256 = sha256_file(base_apk)
    if base_sha256 != BASE_APK_SHA256:
        fail("base APK sha256 {} does not match the pinned {}".format(base_sha256, BASE_APK_SHA256))

    jar_dir = Path(args.jar_dir)
    apktool_source = jar_dir / "apktool.jar"
    uber_source = jar_dir / "uber-apk-signer.jar"
    for jar, expected in ((apktool_source, APKTOOL_SHA256), (uber_source, UBER_APK_SIGNER_SHA256)):
        if not jar.is_file():
            fail("missing tool: {}".format(jar))
        actual = sha256_file(jar)
        if actual != expected:
            fail("{} sha256 {} does not match the pinned {}".format(jar.name, actual, expected))

    work_dir = Path(args.work) if args.work else Path(tempfile.mkdtemp(prefix="apk_repack-"))
    owns_work_dir = args.work is None
    try:
        tool_dir = work_dir / "tools"
        tool_dir.mkdir(parents=True, exist_ok=True)
        apktool_jar = tool_dir / "apktool.jar"
        uber_jar = tool_dir / "uber-apk-signer.jar"
        shutil.copyfile(apktool_source, apktool_jar)
        shutil.copyfile(uber_source, uber_jar)

        base_members = read_members(base_apk)
        kept = [member for member in base_members if not is_signature_member(member.name)]
        dropped_signatures = {member.name for member in base_members if is_signature_member(member.name)}
        dropped_by_signer = {member.name for member in kept if member.name == SOURCE_STAMP_MEMBER}

        replacements = compile_lua_members(
            Path(args.origin_lua_dir), engine_origin.encode("utf-8"), work_dir,
        )
        expected_changed = set(replacements)
        lua_names = set(replacements)

        mods_root = Path(args.mods_dir)
        mod_files = sorted(path for path in mods_root.rglob("*") if path.is_file())
        if not mod_files:
            fail("no mod files under {}".format(mods_root))
        for path in mod_files:
            name = path.relative_to(mods_root).as_posix()
            replacements[name] = path.read_bytes()
            expected_changed.add(name)

        cache_key = dex_cache_key(base_sha256, APKTOOL_SHA256, sdk_origin, sdk_host)
        classes_dex, from_cache = build_classes_dex(
            base_apk, base_sha256, apktool_jar, APKTOOL_SHA256, sdk_origin, sdk_host, work_dir, cache_key,
            Path(args.dex_cache),
        )
        replacements["classes.dex"] = classes_dex
        expected_changed.add("classes.dex")

        members_by_name = {member.name: member for member in kept}
        missing = sorted(expected_changed - set(members_by_name))
        if missing:
            fail("base APK has no member to replace: {}".format(", ".join(missing)))

        unsigned = work_dir / "unsigned.apk"
        write_apk(unsigned, kept, replacements)
        with zipfile.ZipFile(unsigned) as archive:
            if archive.namelist() != [member.name for member in kept]:
                fail("the unsigned APK does not keep the stock member order")

        signed_dir = work_dir / "signed"
        run(["java", "-jar", str(uber_jar), "-a", str(unsigned), "-o", str(signed_dir)])
        produced = sorted(path for path in signed_dir.glob("*.apk"))
        if len(produced) != 1:
            fail("uber-apk-signer produced {} APKs".format(len(produced)))
        out_path = Path(args.out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        if out_path.resolve() != produced[0].resolve():
            shutil.copyfile(produced[0], out_path)

        built_members = read_members(out_path)
        rebuilt_signatures = sorted(member.name for member in built_members if is_signature_member(member.name))
        built_kept = [member for member in built_members if not is_signature_member(member.name)]
        expected_order = [member.name for member in kept if member.name not in dropped_by_signer]
        if [member.name for member in built_kept] != expected_order:
            fail("the signed APK does not keep the stock member order")
        changed, _removed, _added = diff_members(kept, built_kept, expected_changed, dropped_by_signer, set())
        assert_stock_compression(kept, built_kept)
        assert_alignment(built_members)

        built_by_name = {member.name: member for member in built_members}
        for name in sorted(lua_names):
            content = built_by_name[name].content()
            abi = LUA_ABI_COMPILERS[name.split("/")[1]][0]
            try:
                version, flags, _header = lua_bytecode.parse_header(content)
            except lua_bytecode.DumpFormatError as error:
                fail("{} is not a LuaJIT dump: {}".format(name, error))
            if version != lua_bytecode.DUMP_VERSION or flags != lua_bytecode.BUILD_FLAGS[abi]:
                fail("{} is a version {} dump with flags 0x{:02x}; {} needs version {} flags 0x{:02x}".format(
                    name, version, flags, name.split("/")[1], lua_bytecode.DUMP_VERSION,
                    lua_bytecode.BUILD_FLAGS[abi]))
            if engine_origin.encode("utf-8") not in content:
                fail("{} does not contain the new engine origin".format(name))
            for literal in ENGINE_ORIGIN_LITERALS:
                if literal in content:
                    fail("{} still contains the stock origin {}".format(name, literal.decode()))
        dex_content = built_by_name["classes.dex"].content()
        if SDK_ORIGIN_LITERAL in dex_content:
            fail("classes.dex still contains the stock SDK origin")
        if sdk_origin.encode("utf-8") not in dex_content:
            fail("classes.dex does not contain the new SDK origin")
        if sdk_host.encode("utf-8") not in dex_content:
            fail("classes.dex does not contain the new SDK host in getGoogleDNS")

        verify_signature(out_path, uber_jar, work_dir)

        print("dex: {}".format("reused from cache" if from_cache else "rebuilt with apktool"))
        print(format_changed_table(changed))
        dropped = sorted(dropped_signatures | dropped_by_signer)
        print("dropped stock signing members ({}): {}".format(len(dropped), ", ".join(dropped)))
        print("new signature members ({}): {}".format(len(rebuilt_signatures), ", ".join(rebuilt_signatures)))
        print("final apk: {}".format(out_path))
        print("final sha256: {}".format(sha256_file(out_path)))
        return 0
    finally:
        if owns_work_dir:
            shutil.rmtree(work_dir, ignore_errors=True)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Rebuild the stock client APK changing only the patched members.")
    parser.add_argument("--engine-origin", required=True, help="gxb-api origin, no trailing slash")
    parser.add_argument("--sdk-origin", required=True, help="login SDK origin, trailing slash")
    parser.add_argument("--base-apk", required=True, help="stock client APK (sha256 is pinned)")
    parser.add_argument("--out", required=True, help="signed APK to write")
    parser.add_argument("--emulator", action="store_true", help="allow the 10.0.2.2 emulator host")
    parser.add_argument("--jar-dir", default=str(DEFAULT_JAR_DIR), help="directory holding the two pinned jars")
    parser.add_argument("--origin-lua-dir", default=str(DEFAULT_ORIGIN_LUA_DIR), help="decompiled origin-bearing Lua tree")
    parser.add_argument("--mods-dir", default=str(DEFAULT_MODS_DIR), help="mod overlay root")
    parser.add_argument("--dex-cache", default=str(DEFAULT_DEX_CACHE), help="rebuilt classes.dex cache keyed by its inputs")
    parser.add_argument("--work", default=None, help="scratch directory (default: a temporary directory, deleted afterwards)")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    try:
        return repack(args)
    except BuildError as error:
        print("apk_repack: FAILED: {}".format(error), file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
