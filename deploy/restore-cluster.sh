#!/usr/bin/env bash
# The part of restore.sh that works on the cluster (spec 017 R15, section 6.4). restore.sh
# runs it on the server as root, and test-cluster.sh on a throwaway cluster:
#
#   restore-cluster.sh list|check|replace [backup name]     private key on stdin
#
# The live database isn't touched before the backup is completely restored beside it.
# KUBECTL is the command to use, `k3s kubectl` by default.
set -euo pipefail

mode=${1:-} name=${2:-}
case "$mode" in list | check | replace) ;; *) echo "usage: $0 list|check|replace [name]" >&2; exit 2 ;; esac
here=$(cd "$(dirname "$0")" && pwd)
read -ra kubectl_command <<<"${KUBECTL:-k3s kubectl}"
# Without -i a command must not read stdin: the private key waits there.
k() { command "${kubectl_command[@]}" -n roomlock-production "$@" </dev/null; }
k_stdin() { command "${kubectl_command[@]}" -n roomlock-production "$@"; }

current="" paused=""
trap '' PIPE # when SSH breaks off, a failed `echo` ends the script through finish()
step() {
  current=$*
  printf '\n== %s (%s s)\n' "$current" "$SECONDS"
}
refuse() { echo "$*" >&2; exit 1; }

start_again() {
  local job
  for job in $(k get cronjob -o name); do k patch "$job" --type=merge -p '{"spec":{"suspend":false}}' >/dev/null || return 1; done
  k scale deploy/api deploy/worker deploy/web --replicas=1 >/dev/null
}
finish() {
  local code=$?
  trap - EXIT
  set +e # every line below matters, also when nobody reads the output any more
  if [ "$code" != 0 ]; then
    printf '\nFAILED at: %s\n' "$current"
    if [ -n "$paused" ]; then
      echo "Starting the site again."
      start_again || echo "That failed too: run this script again, or see the runbook, section 4"
    else
      echo "The live database wasn't touched."
    fi
  fi
  # The decrypted copies. After the swap, there is none in the database.
  [ "$code" = 0 ] || admin_sql "DROP DATABASE IF EXISTS roomlock_restore WITH (FORCE)" >/dev/null 2>&1
  k delete pod restore --ignore-not-found --wait=false >/dev/null
  exit "$code"
}

# As the superuser, over the socket inside the database's own pod.
admin_sql() { k exec postgres-0 -c postgres -- psql -v ON_ERROR_STOP=1 -U postgres -d postgres -qtAc "SET client_min_messages = warning" -c "$1"; }
tools() { k exec restore -c tools -- "$@"; }
copy_sql() { k_stdin exec -i restore -c tools -- sh -c 'psql -v ON_ERROR_STOP=1 -qtA "$RESTORE_URL"'; }

step "Start a pod with the live version's tools"
live=$(k get deploy web -o jsonpath='{.metadata.annotations.roomlock/commit}')
[[ "$live" =~ ^[0-9a-f]{40}$ ]] || refuse "production's web app has no commit ('$live'), so there is no version to restore for"
image=$(k get cronjob backup -o jsonpath='{.spec.jobTemplate.spec.template.spec.containers[0].image}')
k delete pod restore --ignore-not-found >/dev/null # of a run that broke off
trap finish EXIT
k_stdin apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: restore
  labels: {db: "true"} # may connect to Postgres
spec:
  restartPolicy: Never
  activeDeadlineSeconds: 3600
  terminationGracePeriodSeconds: 1
  priorityClassName: roomlock-production
  automountServiceAccountToken: false
  securityContext: {runAsNonRoot: true, runAsUser: 70, runAsGroup: 70, fsGroup: 70, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: tools
      image: $image
      command: ["sleep", "3600"]
      envFrom: [{secretRef: {name: backup}}]
      env: &env
        - {name: PASSWORD, valueFrom: {secretKeyRef: {name: postgres, key: password}}}
        - {name: RESTORE_URL, value: "postgres://roomlock:\$(PASSWORD)@postgres:5432/roomlock_restore?sslmode=disable"}
      resources: {limits: {memory: 256Mi}}
      securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
      volumeMounts: [{name: work, mountPath: /work}]
    - name: migrate
      image: ghcr.io/artaro/roomlock-migrate:$live
      command: ["sleep", "3600"]
      env: *env
      resources: {limits: {memory: 128Mi}}
      securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
  volumes: [{name: work, emptyDir: {sizeLimit: 2Gi}}]
YAML
k wait --for=condition=Ready pod/restore --timeout=300s >/dev/null || refuse "the pod didn't start: $(k get pod restore -o jsonpath='{.status.containerStatuses[*].state}')"

step "Look for the backup"
# One that is being uploaded isn't listed yet.
# shellcheck disable=SC2016 # the pod's own shell fills in $R2_BUCKET
names=$(tools sh -c 'rclone lsf --files-only "r2:$R2_BUCKET/production/"' | sed -nE 's/^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}Z)\.dump\.age$/\1/p' | sort)
[ -n "$names" ] || refuse "there are no backups"
if [ "$mode" = list ]; then
  echo "$names"
  exit 0
fi
[ -n "$name" ] || name=$(tail -1 <<<"$names")
grep -qxF -- "$name" <<<"$names" || refuse "there is no backup '$name'; the newest are: $(tail -5 <<<"$names" | xargs)"
echo "$name"

step "Download and decrypt it"
# shellcheck disable=SC2016 # as above
tools sh -c 'rclone copyto "r2:$R2_BUCKET/production/$1.dump.age" /work/db.age' - "$name"
k_stdin exec -i restore -c tools -- age -d -i - -o /work/db.dump /work/db.age || refuse "the key doesn't open this backup, or the file is damaged"

step "Restore it beside the live database"
tools timeout 60 sh -c 'until pg_isready -q -t 2 -h postgres; do sleep 0.5; done' || refuse "Postgres doesn't answer: see the runbook, section 4"
admin_sql "DROP DATABASE IF EXISTS roomlock_restore WITH (FORCE)"
admin_sql "CREATE DATABASE roomlock_restore OWNER roomlock"
# shellcheck disable=SC2016 # as above
tools sh -c 'pg_restore --exit-on-error --no-owner --no-privileges -d "$RESTORE_URL" /work/db.dump'

step "Bring it to the live version's schema"
# An older backup is migrated, here where a failure harms nobody. After a rollback, a backup
# can be newer than the live version, which works on it (R10) but can't migrate it.
has=$(copy_sql <<<"SELECT version FROM schema_migrations WHERE NOT dirty")
needs=$(k exec restore -c migrate -- ls /migrations | sed -nE 's/^0*([1-9][0-9]*)_.*\.up\.sql$/\1/p' | sort -n | tail -1)
[[ "$has" =~ ^[0-9]+$ && "$needs" =~ ^[0-9]+$ ]] || refuse "can't compare the migrations: the backup has '$has', the live version '$needs'"
echo "the backup has migration $has, the live version needs $needs"
if [ "$has" -lt "$needs" ]; then
  # shellcheck disable=SC2016 # as above
  k exec restore -c migrate -- sh -c 'migrate -path /migrations -database "$RESTORE_URL" up'
fi

step "Unlink every visitor, sign everyone out, and stop the experiments"
# Visitors may have withdrawn their ID since (R24), and the backup doesn't know who. The
# records stay, under a random ID that nobody has. A running experiment would count
# returning visitors twice. A session that someone has ended since, perhaps because its
# cookie was stolen, would work again, so everyone signs in again. The jobs' times start again, as after a migration.
copy_sql <<'SQL'
BEGIN;
CREATE TEMP TABLE old ON COMMIT DROP AS
SELECT visitor_id, overlay(gen_random_uuid()::text PLACING '8' FROM 15 FOR 1)::uuid AS unlinked_id
FROM (SELECT visitor_id FROM experiment_exposures UNION SELECT visitor_id FROM visitor_bookings) s;
UPDATE experiment_exposures e SET visitor_id = o.unlinked_id FROM old o WHERE e.visitor_id = o.visitor_id;
UPDATE visitor_bookings b SET visitor_id = o.unlinked_id, event_id = gen_random_uuid()
FROM old o WHERE b.visitor_id = o.visitor_id;
UPDATE bookings SET visitor_id = NULL WHERE visitor_id IS NOT NULL;
DELETE FROM sessions;
UPDATE experiments SET stopped_at = greatest(now(), started_at) WHERE stopped_at IS NULL;
UPDATE job_runs SET last_success_at = now();
COMMIT;
SET client_min_messages = error; -- it may not vacuum the server's own tables, and says so
VACUUM ANALYZE;
SQL
counts="SELECT format('hotels %s, users %s, bookings %s, newest booking %s', (SELECT count(*) FROM hotels), (SELECT count(*) FROM users), (SELECT count(*) FROM bookings), coalesce((SELECT max(created_at)::text FROM bookings), 'none'))"
echo "restored copy: $(copy_sql <<<"$counts")"
[ "$mode" = replace ] || {
  admin_sql "DROP DATABASE roomlock_restore WITH (FORCE)"
  printf '\nThis backup and the key work. Nothing changed. (%s s)\n' "$SECONDS"
  exit 0
}

step "Pause the jobs and stop the site"
paused=1
for job in $(k get cronjob -o name); do k patch "$job" --type=merge -p '{"spec":{"suspend":true}}' >/dev/null; done
k scale deploy/web deploy/api deploy/worker --replicas=0 >/dev/null
k wait --for=delete pod -l 'app in (web, api, worker)' --timeout=90s >/dev/null

step "Swap the databases"
before=roomlock_before_$(date -u +%Y%m%dT%H%M%SZ | tr '[:upper:]' '[:lower:]')
swapped=""
for _ in 1 2 3 4 5; do # a job that is still running may connect again in between
  admin_sql "SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname IN ('roomlock', 'roomlock_restore')" >/dev/null
  # Both renames or none: psql sends the block as one transaction. Without a database
  # `roomlock`, there is nothing to keep.
  if [ "$(admin_sql "SELECT count(*) FROM pg_database WHERE datname = 'roomlock'")" = 1 ]; then
    admin_sql "ALTER DATABASE roomlock RENAME TO $before; ALTER DATABASE roomlock_restore RENAME TO roomlock" && swapped=1 && break
  else
    before=""
    admin_sql "ALTER DATABASE roomlock_restore RENAME TO roomlock" && swapped=1 && break
  fi
done
[ -n "$swapped" ] || refuse "something keeps using the database, so it wasn't replaced"
echo "the old database is kept for 7 days as ${before:-nothing: there was none}"

step "Start everything again"
start_again
for deploy in api worker web; do k rollout status "deploy/$deploy" --timeout=240s; done
paused=""

step "Smoke test"
for i in $(seq 12); do
  if "$here/verify.sh" production smoke "$live"; then
    printf '\nProduction runs on the backup %s. (%s s)\n' "$name" "$SECONDS"
    exit 0
  fi
  [ "$i" = 12 ] || sleep 15
done
current="Smoke test (the backup is in place; the old database is ${before:-gone})"
exit 1
