#!/usr/bin/env bash
# Replaces the real-client test harness backend with the committed integration backend. Default: snapshot, archive logs,
# stop, copy the commit, 'harness.py upgrade' (forward migrations only; the database, phone accounts and OTA releases
# survive) and 'harness.py up'. HARNESS_DEPLOY_WIPE=1 AND --wipe wipe the database and reseed with seed.sh instead; that
# loses the owner's phone (product SDK) accounts. Run by ops/seal_passmap.sh after a seal; its failure never fails the seal.
# usage: ops/harness_deploy.sh [--source TREE] [--source-override] [--wipe] [commit, default the source HEAD]
# The source defaults to the registry integration tree; a source tree that is not that tree, or that is off its
# integration branch, is refused unless --source-override is given (M7). An exported GXB_BACKEND no longer wins.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
python=$root/.toolchain/bin/python3
harness=$root/test_harness
# integration.lock covers the whole deploy; the re-exec keeps one acquisition and the guard stops a second (H2).
if [ "${GXB_HARNESS_LOCKED:-0}" != 1 ] && [ -f "$root/ops/workspace_registry.py" ]; then
  GXB_HARNESS_LOCKED=1 exec "$python" -B "$root/ops/workspace_registry.py" --root "$root" lock integration \
    --who "${GXB_LOCK_WHO:-harness-deploy}" --timeout "${GXB_LOCK_TIMEOUT:-3600}" -- "$root/ops/harness_deploy.sh" "$@"
fi
source_tree=
source_override=0
wipe=0
commit_argument=
while [ $# -gt 0 ]; do
  case "$1" in
    --source)
      [ $# -ge 2 ] || { echo "harness_deploy refused: --source needs a path" >&2; exit 2; }
      source_tree=$2
      shift 2
      ;;
    --source-override) source_override=1; shift ;;
    --wipe) wipe=1; shift ;;
    --) shift; break ;;
    -*) echo "harness_deploy refused: unknown option $1" >&2; exit 2 ;;
    *) commit_argument=$1; shift ;;
  esac
done
registry_tree=
registry_branch=
if [ -f "$root/work/WORKSPACE.json" ]; then
  registry_tree=$("$python" -B -c 'import json, sys; print(json.load(open(sys.argv[1]))["backend"]["integration_tree"])' "$root/work/WORKSPACE.json")
  registry_branch=$("$python" -B -c 'import json, sys; print(json.load(open(sys.argv[1]))["backend"]["integration_branch"])' "$root/work/WORKSPACE.json")
fi
if [ -z "$source_tree" ]; then
  if [ -n "$registry_tree" ]; then
    source_tree=$root/$registry_tree
  else
    [ -f "$root/ops/workspace_paths.sh" ] || { echo "harness_deploy refused: no registry and no ops/workspace_paths.sh to find the integration tree" >&2; exit 1; }
    source_tree=$(env -u GXB_BACKEND bash -c '. "$1"; printf %s "$GXB_BACKEND"' _ "$root/ops/workspace_paths.sh")
  fi
fi
[ -d "$source_tree" ] || { echo "harness_deploy refused: source tree $source_tree does not exist" >&2; exit 1; }
source_tree=$(realpath "$source_tree")
if [ "$source_override" != 1 ] && [ -n "$registry_tree" ]; then
  expected=$(realpath "$root/$registry_tree")
  [ "$source_tree" = "$expected" ] || { echo "harness_deploy refused: $source_tree is not the registry integration tree $expected (pass --source-override to deploy another tree)" >&2; exit 1; }
fi
if [ "$source_override" != 1 ] && [ -n "$registry_branch" ]; then
  actual_branch=$(git -C "$source_tree" rev-parse --abbrev-ref HEAD)
  [ "$actual_branch" = "$registry_branch" ] || { echo "harness_deploy refused: $source_tree is on $actual_branch, not the integration branch $registry_branch (pass --source-override to deploy another branch)" >&2; exit 1; }
fi
commit=$(git -C "$source_tree" rev-parse "${commit_argument:-HEAD}")
mkdir -p "$root/tmp"
exec 9> "$root/tmp/harness_deploy.lock"
flock -w 3600 9
# Seal 800 replaced a newer i9-12 harness with the older canonical tree, wiped the playtester's account and broke the import.
deployed=$(cat "$harness/backend/BACKEND_COMMIT" 2>/dev/null || true)
if [ -n "$deployed" ] && [ "${HARNESS_DEPLOY_FORCE:-0}" != 1 ] && ! git -C "$source_tree" merge-base --is-ancestor "$deployed" "$commit"; then
  echo "HARNESS_DEPLOY_SKIP: deployed $deployed is not an ancestor of $commit (set HARNESS_DEPLOY_FORCE=1 to go back)" >&2
  exit 0
fi
"$python" -I -B "$harness/harness.py" snapshot "harness deploy $commit"
"$python" -I -B "$harness/helpers.py" archive
"$python" -I -B "$harness/harness.py" down
rm -rf "$harness/backend"
mkdir "$harness/backend"
git -C "$source_tree" archive "$commit" | tar -x -C "$harness/backend"
echo "$commit" > "$harness/backend/BACKEND_COMMIT"
if [ "${HARNESS_DEPLOY_WIPE:-0}" = 1 ] && [ "$wipe" != 1 ]; then
  echo "harness_deploy: HARNESS_DEPLOY_WIPE is set without --wipe; the database is kept" >&2
fi
if [ "${HARNESS_DEPLOY_WIPE:-0}" = 1 ] && [ "$wipe" = 1 ]; then
  cat >&2 <<'WARNING'
HARNESS_DEPLOY_WIPE=1 with --wipe: this wipes the harness database. The owner's phone (product SDK) accounts are LOST;
seed.sh only re-creates the stand-in accounts. Recover them with:
  .toolchain/bin/python3 -B ops/reimport_legacy_players.py
      (re-aligns the preserved legacy players with the product accounts, once the harness is up)
  test_harness/runtime/bin/gxb-operator --root test_harness/runtime/agent backup restore <snapshot id>
      (restores the unpinned 'pre-redeploy' snapshot taken above; run 'backup list' to find its id)
WARNING
  "$python" -I -B "$harness/harness.py" reset "$harness/backend"
  "$python" -I -B "$harness/harness.py" up
  [ ! -f "$harness/seed.sh" ] || bash "$harness/seed.sh"
else
  "$python" -I -B "$harness/harness.py" upgrade "$harness/backend"
  "$python" -I -B "$harness/harness.py" up
fi
echo "HARNESS_DEPLOY_PASS $commit"
