# Source this: the pinned r4 Go toolchain for the backend module (cd backend; GXB_BACKEND selects another tree). Never edits system Go or caches outside tmp/.
# Every Go cache of the workspace lives under tmp/cache/go (build, mod, tmp); the user default (go env -w) points there too.
# Registry mode: ops/workspace_paths.sh carries the integration tree and the test cluster; an exported value always wins.
W=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
[ -f "$W/ops/workspace_paths.sh" ] && . "$W/ops/workspace_paths.sh"
T=$W/tmp/tools_r4_accept/gxb-e2e-self-contained
export GOROOT=$T/opt/go-1.27.3 GOMODCACHE=$W/tmp/cache/go/mod GOCACHE=$W/tmp/cache/go/build GOTMPDIR=$W/tmp/cache/go/tmp GOTOOLCHAIN=local GOPROXY=file://$T/cache/go-mod/cache/download GOSUMDB=off CC=$T/bin/zig-cc GOFLAGS=-mod=mod
mkdir -p $W/tmp/cache/go/tmp
export PATH=$T/bin:$GOROOT/bin:$PATH
cd ${GXB_BACKEND:-$W/work/backend_i7c4_full/backend}
