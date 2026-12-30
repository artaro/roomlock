#!/usr/bin/env bash
# The deploy of spec 007 (section 6.5) to one environment, staging or production
# (spec 017 section 6.1). CI's "Deploy to staging" job runs it.
#
#   deploy.sh <environment> <sha>                  deploy that commit's images
#   deploy.sh <environment> --drill missing-image  fire drills on the live commit (6.6)
#   deploy.sh <environment> --drill failing-migration
#
# Needs KUBECONFIG (the deploy credential), kubectl, curl and the full git history.
# Writes result=deployed|superseded to $GITHUB_OUTPUT and a report to
# $GITHUB_STEP_SUMMARY when they are set. Exits non-zero when anything failed,
# including after a successful rollback (R9).
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
usage() { echo "usage: deploy.sh staging|production <40-character sha> | --drill <name>" >&2; exit 2; }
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
is_sha() { [[ "$1" =~ ^[0-9a-f]{40}$ ]]; }

drill=""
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
    ;;
esac

# --- 1. What is live? ----------------------------------------------------------
live=$(k get deploy web --ignore-not-found -o jsonpath='{.metadata.annotations.roomlock/commit}')
is_sha "$live" || live=""
say "### Deploy to $ENV"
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
if [ -z "$drill" ] && [ -n "$live" ] && [ "$live" != "$sha" ] && git merge-base --is-ancestor "$sha" "$live"; then
  say "- superseded: \`$short\` is an ancestor of the live \`${live:0:7}\`, nothing to do"
  output result=superseded
  exit 0
fi
say "- deploying: \`$sha\`"

# render <dir> <api tag> <web tag> <commit>: an overlay on top of overlays/$ENV
# that pins the image tags and the roomlock/commit annotation.
render() {
  mkdir -p "$1"
  cat >"$1/kustomization.yaml" <<YAML
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - $(realpath --relative-to="$1" "$here/overlays/$ENV")
images:
  - name: $REG/roomlock-api
    newTag: "$2"
  - name: $REG/roomlock-web
    newTag: "$3"
patches:
  - target:
      kind: Deployment
    patch: |-
      - op: replace
        path: /metadata/annotations/roomlock~1commit
        value: "$4"
YAML
}
new=$here/overlays/.deploy-$ENV-new live_dir=$here/overlays/.deploy-$ENV-live
trap 'rm -rf "$work" "$new" "$live_dir"' EXIT
render "$new" "$sha" "$web_tag" "$sha"

# --- 3. The request probe (R8), only when there is a site to probe ----------------
probe_pid=""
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

# Who may connect comes before anything that listens (spec 017 R3).
k apply -f "$here/base/network.yaml"
# Then the database, so the migration has something to run against. It is
# a StatefulSet, not a Deployment, and its spec doesn't depend on the commit.
kubectl apply -k "$new" -l app=postgres
k rollout status statefulset/postgres --timeout=180s || fail "Postgres is not ready"

# run_job <template> <name> <image> <seconds>: create a Job and wait until it
# completes or fails; print its logs when it fails.
run_job() {
  local template=$1 name=$2 image=$3 seconds=$4 state i
  "$here/render-job.sh" "$ENV" "$template" "$name" "$image" >"$work/$name.yaml"
  if [ "$template" = migrate.yaml ] && [ "$drill" = failing-migration ]; then
    # A version that doesn't exist: migrate fails without touching the schema.
    # shellcheck disable=SC2016 # $(DATABASE_URL) is Kubernetes syntax, not shell
    sed -i 's|"\$(DATABASE_URL)", "up"\]|"$(DATABASE_URL)", "goto", "99999999"]|' "$work/$name.yaml"
  fi
  k apply -f "$work/$name.yaml"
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

# --- 3b. Pull the web image onto the node before anything changes ---------------
# A slow registry once took 4 minutes for this pull, which used up the rollout's
# whole readiness limit (R9). The real image, even in the missing-image drill, so
# the drill still fails in the rollout. Nothing is migrated or rolled out if it fails.
run_job prepull-web.yaml "prepull-$short-$RUN" "$REG/roomlock-web:$sha" 600 ||
  fail "the web image could not be pulled within 10 minutes; nothing changed"
say "- web image pulled"

# --- 4. Migrate (R7) and 5. seed an empty database (R24) ---------------------------
run_job migrate.yaml "migrate-$short-$RUN" "$REG/roomlock-migrate:$sha" 200 ||
  fail "the migration failed; nothing was rolled out and the old pods still serve (R7)"
say "- migrated"
run_job seed-if-empty.yaml "seed-$short-$RUN" "$REG/roomlock-api:$sha" 320 || fail "the seed-if-empty Job failed (R24)"

# --- 6. Apply and 7. wait for the rollout -----------------------------------------
rollout() { timeout 240 bash -c "kubectl -n $NS rollout status deploy/api && kubectl -n $NS rollout status deploy/worker && kubectl -n $NS rollout status deploy/web"; }

rollback() {
  say "- **rolling back** to \`${live:-nothing}\`: $*"
  [ -n "$live" ] || fail "this was the first deploy, so there is nothing to roll back to (R9)"
  render "$live_dir" "$live" "$live" "$live"
  kubectl apply -k "$live_dir"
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

# `apply -k` sends the Ingresses first, so an Ingress would name a new middleware before it
# exists, and the site would answer 404 for a second.
k apply -f "$here/base/middlewares.yaml"
sleep 3 # Traefik takes the first change at once, and further ones up to 2 seconds later
kubectl apply -k "$new"
rollout || rollback "the rollout was not ready within 4 minutes"

# --- 8. Smoke test (R10) ----------------------------------------------------------
# Retried for up to 3 minutes: on a first deploy, the certificate is issued only
# after the Ingress exists, and Traefik needs a moment to pick up new endpoints.
smoke_ok=""
for ((i = 0; i < 12; i++)); do
  if "$here/verify.sh" "$ENV" smoke "$sha"; then smoke_ok=1; break; fi
  sleep 15
done
[ -n "$smoke_ok" ] || rollback "the smoke test failed for 3 minutes"

stop_probe
merged=$(git show -s --format=%ct "$sha")
say "- **live**: \`$short\`, $(( $(date +%s) - merged )) s after the commit landed (R12)"
output result=deployed

# Keep the last 5 prepull, migrate and seed Jobs; the rest are history.
for app in prepull migrate seed; do
  k get jobs -l "app=$app" --sort-by=.metadata.creationTimestamp -o name | head -n -5 | xargs -r kubectl -n "$NS" delete
done
