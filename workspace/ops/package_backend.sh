#!/usr/bin/env bash
# Package the backend at the head being sealed for seal generation <G> (ops/seal_passmap.sh runs it):
#   outputs/gxb-backend-v2-<version>-p<G>-<head7>-frozen-candidate.zip   clean `git archive <head>` tree, no history
#   outputs/gxb-backend-v2-<version>-p<G>-<head7>-working-with-git.zip   the same tree plus the whole .git (all branches and history)
# each with a .sha256. The head is read from work/authority_p<G>/hot/records/backend.json (R3-3), never from the
# canonical checkout, which does not move after a seal. Uncommitted and untracked files are never packaged. Both unzip to backend/.
# A second argument also writes a release folder a Windows operator can take: bin/ with the five server binaries
# (no gxb-operator), migrations/ and BACKEND_COMMIT. Export GOOS/GOARCH to cross-build it.
# ops/state.py --write then points the inputs/backend symlinks at the newest pair.
# Usage: ops/package_backend.sh <generation> [release-directory]
set -euo pipefail
generation=$1
root=$(cd "$(dirname "$0")/.." && pwd)
[ -f "$root/ops/workspace_paths.sh" ] && . "$root/ops/workspace_paths.sh"
record=$root/work/authority_p$generation/hot/records/backend.json
[ -f "$record" ] || { echo "package refused: $record is missing (the seal must sync it first)" >&2; exit 1; }
backend=${GXB_CANONICAL:-$root/work/backend_i7c4_full/backend}
head=$("$root/.toolchain/bin/python3" -B -c 'import json, sys; print(json.load(open(sys.argv[1]))["head"])' "$record")
git -C "$backend" cat-file -e "$head^{commit}" 2>/dev/null || { echo "package refused: sealed head $head is not in $backend" >&2; exit 1; }
head7=$(printf %s "$head" | cut -c1-7)
version=$(git -C "$backend" show "$head:VERSION" | tr -d '[:space:]')
name=gxb-backend-v2-$version-p$generation-$head7
staging=$root/tmp/package_backend_$generation
rm -rf "$staging" && mkdir -p "$staging/frozen" "$staging/working/backend"
git -C "$backend" archive --format=zip --prefix=backend/ -o "$staging/frozen/$name-frozen-candidate.zip" "$head"
cp -a "$backend/.git" "$staging/working/backend/.git"
git -C "$staging/working/backend" reset -q --hard "$head"
(cd "$staging/working" && zip -qr -X "$staging/frozen/$name-working-with-git.zip" backend)
for kind in frozen-candidate working-with-git; do
  unzip -tq "$staging/frozen/$name-$kind.zip" > /dev/null
  mv "$staging/frozen/$name-$kind.zip" "$root/outputs/"
  (cd "$root/outputs" && sha256sum "$name-$kind.zip" > "$name-$kind.sha256")
done
rm -rf "$staging"
echo "BACKEND_PACKAGED outputs/$name-{frozen-candidate,working-with-git}.zip"

release=${2:-}
if [ -n "$release" ]; then
  release=$(realpath -m "$release")
  [ "$release" != "/" ] || { echo "refusing to write a release folder at /" >&2; exit 1; }
  release_source=$root/tmp/package_release_$generation
  rm -rf "$release_source" && mkdir -p "$release_source"
  git -C "$backend" archive "$head" | tar -x -C "$release_source"
  rm -rf "$release" && mkdir -p "$release/bin"
  (
    . "$root/ops/testing/goenv.sh"
    cd "$release_source"
    suffix=""
    [ "$(go env GOOS)" != windows ] || suffix=.exe
    for binary in gxb-api gxb-combat-worker gxb-worker gxb-realtime gxb-player-data; do
      go build -tags postgres,river -o "$release/bin/$binary$suffix" "./cmd/$binary"
    done
  )
  cp -a "$release_source/migrations" "$release/migrations"
  rm -rf "$release_source"
  printf '%s\n' "$head" > "$release/BACKEND_COMMIT"
  echo "BACKEND_RELEASE $release"
fi
