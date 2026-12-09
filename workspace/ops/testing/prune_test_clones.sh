#!/bin/bash
# Drops per-test clone databases beyond the newest GXB_TEST_CLONES_KEPT (default 60) on the test cluster; tpl_ templates
# and system databases stay. Plain dropdb (no --force) skips a clone still in use.
set -uo pipefail
. "$(dirname "${BASH_SOURCE[0]}")/goenv.sh" > /dev/null
H=${GXB_TEST_PGHOST:-$W/tmp/test-databases/dev}
P=${GXB_TEST_PGPORT:-55853}
CLONES_KEPT=${GXB_TEST_CLONES_KEPT:-60}
dropped=0
while read -r old; do
  [ -n "$old" ] || continue
  timeout 60 dropdb -h "$H" -p "$P" -U postgres --if-exists "$old" < /dev/null 2> /dev/null && dropped=$((dropped + 1))
done < <(psql -h "$H" -p "$P" -U postgres -d postgres -Atc "SELECT datname FROM pg_database WHERE NOT datistemplate AND datname <> 'postgres' AND datname !~ '^tpl_[0-9a-f]{12}$' ORDER BY oid DESC OFFSET $CLONES_KEPT" 2> /dev/null)
echo "PRUNE_TEST_CLONES dropped $dropped"
