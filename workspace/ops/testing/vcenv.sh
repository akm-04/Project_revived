# Source this: goenv.sh plus the virtual client module's own caches (cd virtualclient).
. "$(dirname "${BASH_SOURCE[0]}")/goenv.sh"
export GOMODCACHE=$W/tmp/cache/go/mod GOCACHE=$W/tmp/cache/go/build GOTMPDIR=$W/tmp/cache/go/tmp
mkdir -p $W/tmp/cache/go/tmp
export GOPROXY=file://$W/tmp/cache/virtualclient/go-mod/cache/download,file://$T/cache/go-mod/cache/download
cd virtualclient
