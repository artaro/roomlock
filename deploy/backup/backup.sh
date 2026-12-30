#!/usr/bin/env bash
# Backs up production's database (spec 017 R13, section 6.4), in the image of this folder:
# every hour, and before every migration. Nothing is stored unless the dump was restored
# into an empty Postgres and passed the checks there. Any failure ends the script.
#
# Needs DATABASE_URL, the keys of the Secret `backup` (bootstrap-cluster.sh lists them), and
# /work, an empty folder that this user may write to.
set -euo pipefail

: "${DATABASE_URL:?}" "${AGE_RECIPIENT:?}" "${R2_BUCKET:?}"
work=/work
started=$(date -u +%Y-%m-%dT%H:%M:%SZ)
name=production/${started//:/-}.dump.age
say() { echo "$SECONDS s: $*"; }

pg_dump -Fc --no-owner --no-privileges -f "$work/db.dump" "$DATABASE_URL"
say "dumped $(stat -c %s "$work/db.dump") bytes"

# An empty server that only this pod can reach, through a file socket.
initdb -D "$work/pg" -U check -A trust -E UTF8 --locale=C --no-sync >/dev/null
pg_ctl -D "$work/pg" -l "$work/pg.log" -w start >/dev/null \
  -o "-c listen_addresses='' -k $work -c fsync=off -c shared_buffers=32MB -c max_connections=5"
pg_restore --exit-on-error --no-owner --no-privileges -h "$work" -U check -d postgres "$work/db.dump"
say "restored"

# The live number is read after the dump, so a migration in between fails the backup too.
live=$(psql -v ON_ERROR_STOP=1 -tAc "SELECT version FROM schema_migrations" "$DATABASE_URL")
got=$(psql -v ON_ERROR_STOP=1 -h "$work" -U check -d postgres -tAc \
  "SELECT concat_ws(' ', version, dirty, (SELECT count(*) > 0 FROM hotels)) FROM schema_migrations")
[ "$got" = "$live f t" ] || {
  echo "refused: migration, dirty and has hotels are '$got' in the restored dump, want '$live f t'" >&2
  exit 1
}
pg_ctl -D "$work/pg" -m immediate stop >/dev/null

age -r "$AGE_RECIPIENT" -o "$work/db.age" "$work/db.dump"
rclone copyto --immutable "$work/db.age" "r2:$R2_BUCKET/$name" # compares the checksums too
say "stored $name, $(stat -c %s "$work/db.age") bytes"

# Last, and with the time of the dump: this is what the alert BackupStale reads.
recorded=$(psql -v ON_ERROR_STOP=1 -qtAc \
  "UPDATE job_runs SET last_success_at = '$started' WHERE job = 'backup' RETURNING job" "$DATABASE_URL")
[ "$recorded" = backup ] || { echo "job_runs has no row for backup" >&2; exit 1; }
