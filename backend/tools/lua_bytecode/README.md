# Lua text -> client bytecode

Compiles a Lua text tree into exactly the bytecode container the stock client
loads, per ABI, and verifies the result against the stock APK members. `build`
delegates to the one canonical driver, `internal/application/otabuild/luacompile/
compile_tree.lua`, which the OTA stage embeds and runs (I11A_OTA_RELEASE_V1
ruling 8 rule d), so OTA and APK bytecode are produced by the same code.

## What the client loads

The stock APK ships `assets/src_32` and `assets/src_64` as bare LuaJIT bytecode
dumps: no wrapper, no XXTEA envelope, no signature. Every member starts with
`1b 4c 4a 02` and parses as an lj_bcwrite dump. The container is exactly:

    dump   = ESC 'L' 'J' versionB flagsU [namelenU nameB*] proto 0U
    header = ESC 'L' 'J' versionB flagsU
    flags  = 0x01 BE | 0x02 STRIP | 0x04 FFI | 0x08 FR2   (LuaJIT 2.1.0-beta3
             src/lj_bcdump.h:42-45; header written in src/lj_bcwrite.c:300-318)

A stripped dump (the stock form) has no chunk-name field. The reader checks the
FR2 flag against its own build and refuses a mismatch ("cannot load
incompatible bytecode"), so each prefix needs its own compiler:

| tree      | stock flags | our dump flags | LuaJIT build                                  |
|-----------|-------------|----------------|-----------------------------------------------|
| `src_32`  | `0x02`      | `0x00`         | LuaJIT 2.1.0-beta3, default (LJ_GC64=0, LJ_FR2=0) |
| `src_64`  | `0x0a`      | `0x08`         | LuaJIT 2.1.0-beta3 with `-DLUAJIT_ENABLE_GC64` (LJ_FR2=1) |

The stock dumps are stripped. The build keeps debug info (flags `0x00`/`0x08`
instead of `0x02`/`0x0a`) and names each chunk `src_32/<client path>` or
`src_64/<client path>`, which is the name the client's text loader puts in
`LUA ERROR` stack lines; client errors keep file and line.

LJ_FR2 is LJ_GC64 in beta3 (src/lj_arch.h:465-477), so `0x08` is set only by a
GC64 build. `src_32` and `src_64` stock members are not byte-identical: every
member's flags byte differs, 3,105 members differ beyond that byte (FR2 frame
layout), and only one member is identical.

## Building the two compilers

Use the pinned upstream tarball, not the system Lua and not a newer LuaJIT:

    sha256  1ad2e34b111c802f9d0cdf019e986909123237a28c746b21295b63c9e785d9c3  LuaJIT-2.1.0-beta3.tar.gz
    tar xzf LuaJIT-2.1.0-beta3.tar.gz
    cp -a LuaJIT-2.1.0-beta3 luajit-32 && make -C luajit-32          # src_32 compiler
    cp -a LuaJIT-2.1.0-beta3 luajit-64 && make -C luajit-64 XCFLAGS="-DLUAJIT_ENABLE_GC64"
    # binaries: luajit-32/src/luajit, luajit-64/src/luajit

The client embeds this exact version: `luajit_version_2_1_0_beta3` and
"LuaJIT 2.1.0-beta3" in `lib/arm64-v8a/libcocos2dlua.so`. The tool refuses a
compiler whose probe dump version or flags do not match the ABI.

## Commands

Run with the project interpreter:
`/home/akm/Chatgpt/EOL_Game/.toolchain/bin/python3 -B tools/lua_bytecode/lua_bytecode.py`.

Compile a text tree:

    lua_bytecode.py build --abi 64 --luajit <luajit-64>/src/luajit \
        --input <text tree> --output <output tree>

`build` walks every `.lua` file, hands the paths to `compile_tree.lua` (which
probes the compiler's version and flags, compiles, and loads every written dump
back), and writes the unstripped dump at the same relative path. Non-Lua members
(for example `version.json`) are counted and skipped, never copied. The output
directory must be outside the input; the tool never writes into a stock or APK
tree. `GXB_COMPILE_TREE` overrides the driver path when the tool is copied
outside the repository (the APK repack).

Verify against the stock members:

    lua_bytecode.py verify --abi 64 --luajit <luajit-64>/src/luajit \
        --text <decompiled text tree> --stock <extracted assets/src_64> \
        [--report rows.tsv]

`verify` prints, and optionally writes one TSV row per member:

1. header format: every stock member parses as version 2 with the ABI's flags;
2. identity: unwrap (header off) then rewrap (header on) reproduces every member
   byte for byte, with md5 and sha256 over the member manifest;
3. load: every stock member loads in the matching compiler;
4. compile: every text member compiles (0 failures expected);
5. byte-identical count and the compiled member manifest hashes;
6. prototype comparison via `proto_compare.lua`: per function shape, instruction
   stream, GC constants and number constants, classified as prototype-identical,
   operand-only (same opcode sequence and constant sets), same opcode sequence
   with different constants, or different opcode sequence;
7. load: every compiled member loads.

Inspect one file:

    lua_bytecode.py inspect <file>        # version, flags, ABI, header/payload, digests

`proto_compare.lua` reads `relative<TAB>text<TAB>dump` lines on stdin and prints
one TSV row per member. It uses `jit.util` only, so it runs in either compiler;
the two chunks it compares must load in that compiler, which is why the ABI's
own luajit is used.

## What it proves, and what it does not

- `verify` builds the stock (stripped) form for its comparison and so keeps the
  byte-identity measurement: of the 48 plaintext module sources the APK also
  ships under `assets/src`, 41 compile byte-identically to both `src_32` and
  `src_64` members. The `build` path ships unstripped dumps by design, so those
  differ from stock in the header (debug info and chunk name).
- It does not claim identity for decompiled text. The decompiler loses register
  allocation, constant order and some structure; `verify` measures that honestly
  rather than hiding it.
- It does not decompile. The decompiled tree is the recorded baseline output
  (`inputs/client_baseline/base-apk-lua-decompiled-plaintext.zip`).
- Its `build` is wired into otabuild through `luacompile.Compile`.

## Self-check

    GXB_LUAJIT_32=<luajit-32>/src/luajit GXB_LUAJIT_64=<luajit-64>/src/luajit \
        /home/akm/Chatgpt/EOL_Game/.toolchain/bin/python3 -B tools/lua_bytecode/test_lua_bytecode.py

The self-check builds both ABI formats from small fixtures and asserts the dump
flags, cross-ABI rejection, identity, prototype equality and the build guards.
It skips (exit 0) when the two compilers are not named.
