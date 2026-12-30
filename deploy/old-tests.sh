#!/usr/bin/env bash
# Runs the older version's Go tests on the newer version's database schema (spec 017 R10).
#
#   old-tests.sh <older sha> <newer sha>    or `none none`, when there is nothing to test
#
# Needs Go, psql, git history with both commits, and TEST_DATABASE_URL and TEST_REDIS_ADDR:
# an EMPTY database, whose role may create others, and a Redis. When a test fails for a
# harmless reason, add it to release-skip-tests.txt.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
older=${1:-} newer=${2:-}
[ -n "$older" ] && [ -n "$newer" ] || { echo "usage: old-tests.sh <older sha> <newer sha>" >&2; exit 2; }
if [ "$older" = none ]; then
  echo "no older version meets a newer schema, so there is nothing to test"
  exit 0
fi
# Without these, the tests that need them would skip themselves and pass.
: "${TEST_DATABASE_URL:?}" "${TEST_REDIS_ADDR:?}"
[ "$(psql "$TEST_DATABASE_URL" -tAc "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'")" = 0 ] ||
  { echo "the database isn't empty" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/older" "$work/newer"
top=$(git rev-parse --show-toplevel)
# All of it: some of api/'s tests read files outside api/.
git -C "$top" archive "$older" | tar -x -C "$work/older"
git -C "$top" archive "$newer" api/migrations | tar -x -C "$work/newer"

echo "== the schema of $newer"
migrations=$work/newer/api/migrations
for file in "$migrations"/*.up.sql; do
  psql -q -v ON_ERROR_STOP=1 -1 -f "$file" "$TEST_DATABASE_URL"
done

# Tests of the migrations themselves go back to older schemas, and 012 R19 needs a broker.
skip='^TestMigration_|^TestEndToEnd_R19_'
while read -r name _; do
  case "$name" in "" | "#"*) continue ;; esac
  [[ "$name" =~ ^Test[A-Za-z0-9_]+$ ]] || { echo "release-skip-tests.txt: '$name' isn't a test's name" >&2; exit 2; }
  skip+="|^$name\$"
done <"$here/release-skip-tests.txt"

echo "== the tests of $older, without $skip"
cd "$work/older/api"
# TEST_MIGRATIONS_DIR: tests that create a database of their own use the newer schema too.
TEST_MIGRATIONS_DIR=$migrations REDIS_REQUIRED=1 go test -count=1 -skip "$skip" ./...
