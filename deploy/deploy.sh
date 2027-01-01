#!/usr/bin/env bash
# The deploy of spec 007 (section 6.5) to one environment, staging or production
# (spec 017 section 6.1). CI's "Deploy to staging" job and the release workflow run it.
#
#   deploy.sh staging <sha>                        deploy that commit
#   deploy.sh production <sha> "<state>"           release it, or roll back to it (017 6.3)
#   deploy.sh <environment> --drill missing-image  fire drills on the live commit (6.6)
#   deploy.sh <environment> --drill failing-migration
#
# <state> is what release-checks.sh found: production must still run the same (017 R12).
# This script is the checkout's, but the manifests, the Jobs, the smoke test and the images
# are those of the commit that it deploys, or goes back to.
#
# Needs KUBECONFIG (the deploy credential), kubectl, curl and the full git history. For
# production also gh, jq, and a GH_TOKEN that may write commit statuses. ROLLOUT_SECONDS
# and SMOKE_TRIES are for test-cluster.sh, which has no time to wait for failures.
# Writes result=deployed|superseded to $GITHUB_OUTPUT and a report to
# $GITHUB_STEP_SUMMARY when they are set. Exits non-zero when anything failed,
# including after a successful rollback (R9).
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
usage() { echo "usage: deploy.sh staging <40-character sha> | production <sha> <state> | staging|production --drill <name>" >&2; exit 2; }
ENV=${1:-}
case "$ENV" in staging | production) shift ;; *) usage ;; esac
NS=roomlock-$ENV
REG=ghcr.io/artaro
HOST=${HOST:-$(sed -n 's/^HOST=//p' "$here/overlays/$ENV/$ENV.env")}
export HOST # probe.sh and verify.sh use the same one
RUN=${GITHUB_RUN_ID:-local}-${GITHUB_RUN_ATTEMPT:-1}
work=$(mktemp -d)

say() { printf '%s\n' "$*" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"; }
output() { if [ -n "${GITHUB_OUTPUT:-}" ]; then echo "$1" >>"$GITHUB_OUTPUT"; fi; }
k() { kubectl -n "$NS" "$@"; }
# shellcheck source=release-state.sh
. "$here/release-state.sh"

drill="" expected=""
case "${1:-}" in
  --drill)
    drill=${2:-}
    case "$drill" in
      missing-image | failing-migration) ;;
      *) echo "unknown drill '$drill': use missing-image or failing-migration" >&2; exit 2 ;;
    esac
    ;;
  *)
    sha=${1:-}
    is_sha "$sha" || usage
    expected=${2:-}
    [ "$ENV" = staging ] || [ -n "$expected" ] || usage
    ;;
esac

# --- 1. What is live? ----------------------------------------------------------
say "### Deploy to $ENV"
schema=none
if [ "$ENV" = production ]; then
  # What the site serves, not what the cluster was told: a deploy may have died halfway.
  state=$(production_state) || { say "- **failed:** GitHub didn't say what is live, so nothing changed"; exit 1; }
  if [ -z "$drill" ] && [ "$state" != "$expected" ]; then
    say "- **failed:** production changed after the checks, so nothing changed now (017 R12). Then: \`$expected\`. Now: \`$state\`. Start a new run"
    exit 1
  fi
  read -r live schema <<<"$state"
else
  live=$(k get deploy web --ignore-not-found -o jsonpath='{.metadata.annotations.roomlock/commit}')
fi
is_sha "$live" || live=""
say "- live before: \`${live:-nothing (first deploy)}\`"

# A deploy needs what the bootstrap sets up: the right to write network policies, and the
# rule that keeps each environment to its own host, which comes after the priority classes.
# Without this check it would stop only after ten minutes, at the first Job, or not at all.
# An Ingress that names another host, in its rule or in its certificate, must be refused.
host_rule_refuses() { # <host> <annotation>
  local out
  out=$(k create --dry-run=server -f - 2>&1 <<YAML
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: host-rule-check, annotations: {$2}}
spec:
  ingressClassName: traefik
  rules: [{host: "$1", http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: web, port: {number: 3000}}}}]}}]
YAML
  ) && return 1
  [[ "$out" == *"ValidatingAdmissionPolicy 'own-host-only'"* ]]
}
{ [ "$(k auth can-i patch networkpolicies 2>/dev/null)" = yes ] &&
  host_rule_refuses other-host.invalid "" &&
  host_rule_refuses "$HOST" "cert-manager.io/alt-names: other-host.invalid"; } || {
  say "- **failed:** this server isn't ready for this version, so nothing changed: run \`deploy/bootstrap.sh $ENV\` first (docs/runbooks/staging.md, section 2)"
  exit 1
}

if [ -n "$drill" ]; then
  [ -n "$live" ] || { say "- a drill needs a live commit to fall back to; deploy one first"; exit 1; }
  sha=$live
  say "- **fire drill: $drill** on \`$sha\`"
fi
short=${sha:0:7}
web_tag=$sha
[ "$drill" = missing-image ] && web_tag="drill-does-not-exist"

# --- 2. Skip a commit that a newer live commit already contains (R11) -------------
# In production, Art asked for it: it is a rollback (017 R11).
if [ "$ENV" = staging ] && [ -z "$drill" ] && [ -n "$live" ] && [ "$live" != "$sha" ] && git merge-base --is-ancestor "$sha" "$live"; then
  say "- superseded: \`$short\` is an ancestor of the live \`${live:0:7}\`, nothing to do"
  output result=superseded
  exit 0
fi
say "- deploying: \`$sha\`"

# A version older than the one that `production/schema` names isn't migrated: its image would
# fail on a number that it doesn't know. 017 R10 has shown that it works on the newer schema.
migrates=1
if [ "$schema" != none ] && older_than "$sha" "$schema"; then migrates=""; fi

# render <dir> <commit> <web tag>: that commit's own deploy/ folder in <dir>, with an overlay
# on top of overlays/$ENV that pins the image tags and the roomlock/commit annotation.
render() {
  mkdir -p "$1"
  git -C "$(git rev-parse --show-toplevel)" archive "$2" deploy | tar -x -C "$1" --strip-components=1
  mkdir "$1/overlays/pinned"
  cat >"$1/overlays/pinned/kustomization.yaml" <<YAML
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../$ENV
images:
  - name: $REG/roomlock-api
    newTag: "$2"
  - name: $REG/roomlock-web
    newTag: "$3"
  - name: $REG/roomlock-backup
    newTag: "$2"
patches:
  - target:
      kind: Deployment
    patch: |-
      - op: replace
        path: /metadata/annotations/roomlock~1commit
        value: "$2"
YAML
}
new=$work/new
probe_pid=""
trap '[ -z "$probe_pid" ] || kill "$probe_pid" 2>/dev/null; rm -rf "$work"' EXIT
render "$new" "$sha" "$web_tag"

# --- 3. The request probe (R8), only when there is a site to probe ----------------
if [ -n "$live" ]; then
  "$here/probe.sh" "$ENV" "$work/probe" 2>"$work/probe.log" &
  probe_pid=$!
fi
stop_probe() {
  [ -n "$probe_pid" ] || return 0
  kill -TERM "$probe_pid" 2>/dev/null || true
  wait "$probe_pid" 2>/dev/null || true
  probe_pid=""
  say "- probe (R8): $(cat "$work/probe" 2>/dev/null || echo 'no result')"
  if [ -s "$work/probe.log" ]; then
    say '```'
    head -20 "$work/probe.log" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
    say '```'
  fi
}

fail() {
  say "- **failed:** $*"
  stop_probe
  exit 1
}

# wait_job <name> <seconds>: wait until a Job completes or fails; print its logs when it fails.
wait_job() {
  local name=$1 seconds=$2 state i
  for ((i = 0; i < seconds / 3; i++)); do
    state=$(k get job "$name" -o jsonpath='{.status.conditions[?(@.type=="Complete")].status}/{.status.conditions[?(@.type=="Failed")].status}')
    case "$state" in
      True/*) return 0 ;;
      */True) break ;;
    esac
    sleep 3
  done
  echo "Job $name did not complete; its logs:"
  k logs "job/$name" --all-containers --tail=100 || true
  return 1
}

# run_job <template> <name> <image> <seconds>: create a Job and wait for it.
run_job() {
  local template=$1 name=$2 image=$3 seconds=$4
  JOBS=$new/jobs "$here/render-job.sh" "$ENV" "$template" "$name" "$image" >"$work/$name.yaml"
  if [ "$template" = migrate.yaml ] && [ "$drill" = failing-migration ]; then
    # A version that doesn't exist: migrate fails without touching the schema.
    # shellcheck disable=SC2016 # $(DATABASE_URL) is Kubernetes syntax, not shell
    sed -i 's|"\$(DATABASE_URL)", "up"\]|"$(DATABASE_URL)", "goto", "99999999"]|' "$work/$name.yaml"
  fi
  if [ "$name" = "$schema_job" ]; then
    # shellcheck disable=SC2016 # as above
    sed -i 's|"\$(DATABASE_URL)", "up"\]|"$(DATABASE_URL)", "version"]|; s|^    app: migrate$|    app: schema|' "$work/$name.yaml"
  fi
  k apply -f "$work/$name.yaml" && wait_job "$name" "$seconds"
}

# check_schema: production/schema is written before a migration, which may then have failed, and
# anyone who may write a commit status can write it. So the database itself says whether it has
# this version's migrations. Where the two disagree, 017 R10 ran on another schema: stop.
schema_job=schema-$short-$RUN
check_schema() {
  local out has needs
  if out=$(run_job migrate.yaml "$schema_job" "$REG/roomlock-migrate:$sha" 200 2>&1); then
    has=$(k logs "job/$schema_job" -c migrate) || fail "the database's version could not be read; nothing was migrated or rolled out"
  elif grep -qx "error: no migration" <<<"$out"; then
    has=0 # an empty database
  else
    echo "$out"
    fail "the database's version could not be read; nothing was migrated or rolled out"
  fi
  [[ "$has" =~ ^[0-9]+$ ]] || fail "a migration broke off in the database ('$has'), so nothing was migrated or rolled out: docs/runbooks/staging.md, section 4"
  needs=$(git ls-tree --name-only "$sha:api/migrations" | sed -n 's/^0*\([0-9][0-9]*\)_.*\.up\.sql$/\1/p' | sort -n | tail -1)
  [ -n "$needs" ] || fail "\`$short\` has no migrations"
  if [ -z "$migrates" ] && [ "$has" -lt "$needs" ]; then
    fail "the database has migration $has and \`$short\` needs $needs, but \`${schema:0:7}\` was to have migrated it. Nothing was migrated or rolled out: release \`${schema:0:7}\` or a newer version"
  elif [ -n "$migrates" ] && [ "$has" -gt "$needs" ]; then
    fail "the database has migration $has, newer than the $needs of \`$short\`, and GitHub doesn't know which version made it. Nothing was migrated or rolled out"
  fi
  [ -n "$migrates" ] || say "- **no backup, migration or seed:** the database already has migration $has, and \`$short\` needs $needs (017 R11)"
}

rollout() {
  timeout "${ROLLOUT_SECONDS:-240}" bash -c "for w in statefulset/postgres deploy/api deploy/worker deploy/web; do kubectl -n $NS rollout status \$w || exit 1; done"
}

rollback() {
  say "- **rolling back** to \`${live:-nothing}\`: $*"
  [ -n "$live" ] || fail "this was the first deploy, so there is nothing to roll back to (R9)"
  render "$work/live" "$live" "$live"
  kubectl apply -k "$work/live/overlays/pinned" || say "- not every manifest of the live version could be applied"
  rollout || say "- the rollback's rollout did not finish within 4 minutes"
  local i got=""
  for ((i = 0; i < 36; i++)); do
    got=$(curl -sS -o /dev/null -D - --max-time 5 "https://$HOST/" 2>/dev/null | tr -d '\r' | sed -n 's/^x-roomlock-commit: //Ip') || true
    if [ "$got" = "$live" ]; then
      fail "rolled back: $ENV serves \`${live:0:7}\` again (R9)"
    fi
    sleep 5
  done
  fail "rollback did not bring \`${live:0:7}\` back within 3 minutes; $ENV serves '${got}'"
}

# --- 3b. Pull the web image onto the node before anything changes ---------------
# A slow registry once took 4 minutes for this pull, which used up the rollout's
# whole readiness limit (R9). The real image, even in the missing-image drill, so
# the drill still fails in the rollout. Nothing is migrated or rolled out if it fails.
run_job prepull-web.yaml "prepull-$short-$RUN" "$REG/roomlock-web:$sha" 600 ||
  fail "the web image could not be pulled within 10 minutes; nothing changed"
say "- web image pulled"

# Before the backup when there is a database already, otherwise once Postgres has started.
[ "$ENV" != production ] || [ -n "$drill" ] || [ -z "$live" ] || check_schema

# --- 3c. Back up production before anything changes in it (spec 017 R9, R13) -------
if [ "$ENV" = production ] && [ -n "$live" ] && [ -n "$migrates" ] && [ -z "$drill" ]; then
  k create job "backup-$short-$RUN" --from=cronjob/backup && wait_job "backup-$short-$RUN" 600 ||
    fail "the backup failed; nothing changed"
  say "- backed up"
fi

# Who may connect comes before anything that listens (spec 017 R3).
k apply -f "$new/base/network.yaml" || fail "the network rules could not be applied"
# Then the database, so the migration has something to run against. It is
# a StatefulSet, not a Deployment, and its spec doesn't depend on the commit.
kubectl apply -k "$new/overlays/pinned" -l app=postgres || rollback "Postgres could not be applied"
k rollout status statefulset/postgres --timeout=180s || rollback "Postgres is not ready"
[ "$ENV" != production ] || [ -n "$drill" ] || [ -n "$live" ] || check_schema

# --- 4. Migrate (R7) and 5. seed an empty database (R24) ---------------------------
if [ -n "$migrates" ]; then
  # Before, not after: a migration that breaks off may have changed the schema.
  if [ "$ENV" = production ] && [ -z "$drill" ]; then
    set_status production/schema "$sha" || fail "GitHub didn't store which version migrates, so nothing was migrated"
  fi
  run_job migrate.yaml "migrate-$short-$RUN" "$REG/roomlock-migrate:$sha" 200 ||
    fail "the migration failed; nothing was rolled out and the old pods still serve (R7)"
  say "- migrated"
  run_job seed-if-empty.yaml "seed-$short-$RUN" "$REG/roomlock-api:$sha" 320 || fail "the seed-if-empty Job failed (R24)"
fi

# --- 6. Apply and 7. wait for the rollout -----------------------------------------
# `apply -k` sends the Ingresses first, so an Ingress would name a new middleware before it
# exists, and the site would answer 404 for a second.
k apply -f "$new/base/middlewares.yaml" || fail "the middlewares could not be applied; the old pods still serve"
sleep 3 # Traefik takes the first change at once, and further ones up to 2 seconds later
kubectl apply -k "$new/overlays/pinned" || rollback "not every manifest could be applied"
rollout || rollback "the rollout was not ready within 4 minutes"

# --- 8. Smoke test (R10) ----------------------------------------------------------
# Retried for up to 3 minutes: on a first deploy, the certificate is issued only
# after the Ingress exists, and Traefik needs a moment to pick up new endpoints.
smoke_ok=""
for ((i = 0; i < ${SMOKE_TRIES:-12}; i++)); do
  if "$new/verify.sh" "$ENV" smoke "$sha"; then smoke_ok=1; break; fi
  sleep 15
done
[ -n "$smoke_ok" ] || rollback "the smoke test failed for 3 minutes"

stop_probe
output result=deployed
if [ "$ENV" = production ]; then
  say "- **live**: \`$short\`"
else
  merged=$(git show -s --format=%ct "$sha")
  say "- **live**: \`$short\`, $(( $(date +%s) - merged )) s after the commit landed (R12)"
fi

# Keep the last 5 prepull, schema, migrate and seed Jobs; the rest are history.
for app in prepull schema migrate seed; do
  k get jobs -l "app=$app" --sort-by=.metadata.creationTimestamp -o name | head -n -5 | xargs -r kubectl -n "$NS" delete
done

# Last, because it can fail while the site is fine.
if [ "$ENV" = production ] && ! set_status production/live "$sha"; then
  say "- **failed:** \`$short\` is live, but GitHub didn't store that. Run the workflow by hand with the same tag"
  exit 1
fi
