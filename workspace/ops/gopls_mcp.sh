#!/usr/bin/env bash
# gopls MCP on the pinned r4 Go toolchain: the environment of ops/testing/goenv.sh without its cd,
# so gopls never falls back to system Go or downloads a toolchain or modules.
W=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
T=$W/tmp/tools_r4_accept/gxb-e2e-self-contained
export GOROOT=$T/opt/go-1.27.3 GOMODCACHE=$W/tmp/cache/go/mod GOCACHE=$W/tmp/cache/go/build GOTMPDIR=$W/tmp/cache/go/tmp GOTOOLCHAIN=local GOPROXY=file://$T/cache/go-mod/cache/download GOSUMDB=off CC=$T/bin/zig-cc GOFLAGS=-mod=readonly
export PATH=$T/bin:$GOROOT/bin:$PATH
# gopls mcp loads the module of its working directory and ignores tool dir arguments: outside any module
# (the workspace root, a scratch dir) fall back to the integration tree (GXB_BACKEND, ops/workspace_paths.sh).
module_root() { local d=$PWD; while [ "$d" != / ]; do [ -f "$d/go.mod" ] && return 0; d=$(dirname "$d"); done; return 1; }
if ! module_root; then
  [ -f "$W/ops/workspace_paths.sh" ] && . "$W/ops/workspace_paths.sh"
  cd "${GXB_BACKEND:-$W/work/backend_i11a}" || exit 1
fi
exec "${GOPLS:-$HOME/go/bin/gopls}" "${@:-mcp}"
