#!/usr/bin/env bash
# Checks one environment, staging or production. Each check is named "007 Rn: …" so
# scripts/check_spec_tests.py can find it (007 R23). Each mode runs only what its
# credential can run (007 section 6.8):
#
#   verify.sh <environment> smoke <sha>   public HTTPS only       (deploy, 007 R10)
#   verify.sh <environment> deployer      the deploy kubeconfig   (after a deploy)
#   verify.sh production github           GitHub's settings       (before and after a release)
#   verify.sh production outside          public HTTPS only       (every 15 minutes, 017 R17)
#   verify.sh production bucket           k3s admin, on the server (before go-live, 017 R14)
#   verify.sh <environment> admin         k3s admin, on the server (runbook; `sudo` on the server)
#
# HOST defaults to the one in the environment's overlay. Exit status: number of failed checks.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
usage() { echo "usage: $0 staging|production smoke <sha> | deployer | github | outside | bucket | admin" >&2; exit 2; }
ENV=${1:-}
case "$ENV" in
  staging) other=production ;;
  production) other=staging ;;
  *) usage ;;
esac
shift
HOST=${HOST:-$(sed -n 's/^HOST=//p' "$here/overlays/$ENV/$ENV.env")}
BASE="https://$HOST"
NS=roomlock-$ENV
failed=0

# check "<id: title>" <command...>: runs the command, prints PASS or FAIL.
check() {
  local name=$1
  shift
  local out
  if out=$("$@" 2>&1); then
    printf 'PASS  %s\n' "$name"
  else
    printf 'FAIL  %s\n%s\n' "$name" "$(printf '%s' "$out" | tail -15 | sed 's/^/      /')"
    failed=$((failed + 1))
  fi
}

utc_date() { date -u -d "+$1 day" +%F; }

# --- smoke (R10) --------------------------------------------------------------

home_has_commit() {
  local sha=$1 got
  got=$(curl -fsS -o /dev/null -D - --max-time 10 "$BASE/" | tr -d '\r' | sed -n 's/^x-roomlock-commit: //Ip')
  [ "$got" = "$sha" ] || { echo "X-Roomlock-Commit is '$got', want '$sha'"; return 1; }
}

pages_work() {
  local search hotel page
  search=$(curl -fsS --max-time 15 "$BASE/search?city=Bangkok&checkIn=$(utc_date 7)&checkOut=$(utc_date 9)&guests=2") || return 1
  hotel=$(printf '%s' "$search" | grep -o 'href="/hotels/[0-9]*[^"]*"' | head -1 | sed 's/^href="//; s/"$//; s/&amp;/\&/g')
  [ -n "$hotel" ] || { echo "search page links no /hotels/<id> page"; return 1; }
  page=$(curl -fsS --max-time 15 "$BASE$hotel") || { echo "GET $hotel failed"; return 1; }
  # A room type row shows its capacity in the one vocabulary the UI uses.
  printf '%s' "$page" | grep -Eq 'Up to (<!-- -->)?[0-9]+ guest' || { echo "$hotel shows no room type"; return 1; }
}

smoke_pages() { home_has_commit "$1" && pages_work; }

smoke() {
  local sha=$1
  check "007 R10: home, search and hotel pages work" smoke_pages "$sha"
}

# --- deployer (R5, R6, R13–R16) ---------------------------------------------

live_sha() { kubectl -n "$NS" get deploy web -o jsonpath='{.metadata.annotations.roomlock/commit}'; }

images_are_sha() {
  local sha
  sha=$(live_sha)
  [[ "$sha" =~ ^[0-9a-f]{40}$ ]] || { echo "live commit annotation is '$sha'"; return 1; }
  local imgs
  imgs=$(kubectl -n "$NS" get deploy,cronjob -o jsonpath='{range .items[*]}{..image}{"\n"}{end}' | tr ' ' '\n' | grep roomlock- | sort -u)
  echo "$imgs"
  ! printf '%s\n' "$imgs" | grep -v ":$sha\$"
}

images_multiarch() {
  local sha name arch platforms
  sha=$(live_sha)
  # Staging runs no backups.
  for name in api web migrate $([ "$ENV" = staging ] || echo backup); do
    # Not a pipe into `grep -q`: grep stops reading at the first match, and then buildx,
    # which is still writing, sometimes fails.
    platforms=$(docker buildx imagetools inspect "ghcr.io/artaro/roomlock-$name:$sha") || { echo "$name: can't read its image"; return 1; }
    for arch in arm64 amd64; do
      grep -q "linux/$arch" <<<"$platforms" || { echo "$name: no $arch"; return 1; }
    done
  done
}

live_header_matches() { home_has_commit "$(live_sha)"; }

cert_trusted() {
  local end days
  curl -fsS --max-time 10 -o /dev/null "$BASE/" || return 1 # default CA bundle, no -k
  end=$(echo | timeout 10 openssl s_client -servername "$HOST" -connect "$HOST:443" 2>/dev/null | openssl x509 -noout -enddate | cut -d= -f2)
  days=$(( ($(date -d "$end" +%s) - $(date +%s)) / 86400 ))
  echo "certificate ends $end ($days days)"
  [ "$days" -ge 14 ]
}

http_redirects() {
  local code loc
  read -r code loc < <(curl -sS -o /dev/null --max-time 10 -w '%{http_code} %{redirect_url}' "http://$HOST/search?city=Bangkok")
  echo "$code $loc"
  [[ "$code" = 301 || "$code" = 308 ]] && [ "$loc" = "https://$HOST/search?city=Bangkok" ]
}

header_is() { curl -fsS -o /dev/null -D - --max-time 10 "$BASE/" | tr -d '\r' | grep -qix "$1"; }

security_headers() {
  local got want bad=0
  got=$(curl -fsS -o /dev/null -D - --max-time 10 "$BASE/" | tr -d '\r') || return 1
  for want in "x-frame-options: DENY" "x-content-type-options: nosniff" \
    "referrer-policy: strict-origin-when-cross-origin" \
    "permissions-policy: camera=(), microphone=(), geolocation=()"; do
    grep -qixF "$want" <<<"$got" || { echo "missing or different: $want"; bad=1; }
  done
  return $bad
}

# Traefik passes on the web app's own policy, once: a page's with a new nonce each time.
app_policy() {
  local path got first="" page="default-src 'self'; script-src 'self' 'nonce-[A-Za-z0-9+/=]+' 'strict-dynamic'; .*frame-ancestors 'none'"
  for path in / / /photos/unknown.webp; do
    [ "$path" = / ] || page="default-src 'none'; frame-ancestors 'none'"
    got=$(curl -sS -o /dev/null -D - --max-time 10 "$BASE$path" | tr -d '\r' | sed -n 's/^content-security-policy: //Ip') || return 1
    echo "$path: $got"
    [[ "$got" =~ ^$page$ ]] && [ "$(wc -l <<<"$got")" -eq 1 ] || return 1
    [ "$got" != "$first" ] || { echo "the nonce was used twice"; return 1; }
    first=$got
  done
}

# Signs in with the form as a browser without JavaScript does, each time with other
# X-Real-Ip and X-Forwarded-For values. If Traefik trusted either, every attempt would
# get a fresh bucket of 10 and never be refused. Spends the sign-in bucket only.
sign_in_limit_holds() {
  local html field name value i page fields=()
  html=$(curl -fsS --max-time 10 "$BASE/login") || return 1
  while IFS= read -r field; do
    name=$(sed -n 's/.* name="\([^"]*\)".*/\1/p' <<<"$field")
    value=$(sed -n 's/.* value="\([^"]*\)".*/\1/p' <<<"$field" | sed "s/&quot;/\"/g; s/&#x27;/'/g; s/&lt;/</g; s/&gt;/>/g; s/&amp;/\&/g")
    fields+=(--form-string "$name=$value")
  done < <(grep -o '<input type="hidden"[^>]*>' <<<"$html")
  [[ "${fields[*]}" = *'$ACTION'* ]] || { echo "the sign-in form has no action fields"; return 1; }
  for i in $(seq 11); do
    page=$(curl -fsS --max-time 15 -H "X-Real-Ip: 198.51.100.$i" -H "X-Forwarded-For: 198.51.100.$i" \
      "${fields[@]}" --form-string "email=nobody@example.com" --form-string "password=not a real password" "$BASE/login") || return 1
    if grep -qF "Too many attempts from your network" <<<"$page"; then return 0; fi
    grep -qF "Email or password is wrong" <<<"$page" || { echo "attempt $i was not a sign-in attempt"; return 1; }
  done
  echo "11 sign-ins with different spoofed addresses were all served"
  return 1
}

# request_log <curl option...>: opens the page of a hotel that doesn't exist and prints
# that request's line from the API's log. The random ID finds it among other visitors'.
request_log() {
  local id line="" _
  id=$(shuf -i 100000000000000000-999999999999999999 -n 1)
  curl -sS -o /dev/null --max-time 15 "$@" "$BASE/hotels/$id" || return 1
  for _ in $(seq 10); do
    line=$(kubectl -n "$NS" logs -l app=api -c api --since=5m --tail=-1 | grep -F "\"path\":\"/hotels/$id\"") && break
    sleep 1
  done
  [ -n "$line" ] || { echo "the API logged no request for /hotels/$id"; return 1; }
  echo "$line"
}

# Sends a chosen request ID: the API's log must have the request, under another ID.
visitor_cannot_choose_id() {
  local chosen line
  chosen=$(openssl rand -hex 16)
  line=$(request_log -H "traceparent: 00-$chosen-00f067aa0ba902b7-01" -H "tracestate: visitor=1") || { echo "$line"; return 1; }
  echo "$line"
  grep -Eq '"request_id":"[0-9a-f]{32}"' <<<"$line" || { echo "the line has no request ID"; return 1; }
  ! grep -qF "$chosen" <<<"$line"
}

only_public_ports() {
  local ip port open=()
  ip=$(getent ahostsv4 "$HOST" | awk 'NR==1{print $1}')
  for port in 22 80 443 3000 3200 4318 5432 6443 8080 9090 9464 10250 30000; do
    if timeout 3 bash -c "</dev/tcp/$ip/$port" 2>/dev/null; then open+=("$port"); fi
  done
  echo "open: ${open[*]}"
  [ "${open[*]}" = "22 80 443 6443" ]
}

api_not_public() {
  # /readyz is an API route; through the public host it must be the web's 404 page.
  local code body
  body=$(curl -sS --max-time 10 -w '\n%{http_code}' "$BASE/readyz")
  code=${body##*$'\n'}
  [ "$code" = 404 ] && ! printf '%s' "$body" | grep -q '"database"'
}

can() { [ "$(kubectl auth can-i "$@" 2>/dev/null)" = yes ]; }

deployer_scope() {
  local bad=0 v
  for v in "create deployments" "patch deployments" "patch statefulsets" "create services" "patch ingresses" \
    "patch middlewares.traefik.io" "patch networkpolicies" "patch configmaps" "create jobs" "delete jobs" "patch cronjobs" \
    "get pods" "get pods --subresource=log" "list events"; do
    # shellcheck disable=SC2086
    can $v -n "$NS" || { echo "should be allowed: $v"; bad=1; }
  done
  for v in "get secrets" "list secrets" "create pods --subresource=exec" "create roles" "create rolebindings" \
    "delete deployments"; do
    # shellcheck disable=SC2086
    can $v -n "$NS" && { echo "should be refused: $v"; bad=1; }
  done
  can get pods -n kube-system && { echo "should be refused: another namespace"; bad=1; }
  can get pods -n "roomlock-$other" && { echo "should be refused: $other"; bad=1; }
  can list nodes && { echo "should be refused: cluster-wide objects"; bad=1; }
  can create namespaces && { echo "should be refused: namespaces"; bad=1; }
  return $bad
}

environment_main_only() {
  # Needs GH_TOKEN (the deploy job's GITHUB_TOKEN can read this).
  local policy
  policy=$(gh api "repos/artaro/roomlock/environments/$ENV" --jq '.deployment_branch_policy | "\(.protected_branches) \(.custom_branch_policies)"') || return 1
  echo "deployment_branch_policy: $policy"
  # "true false" (protected branches) lets every branch deploy under Rulesets (spec 007 §11), so only a custom main policy passes.
  [ "$policy" = "false true" ] || return 1
  gh api "repos/artaro/roomlock/environments/$ENV/deployment-branch-policies" --jq '[.branch_policies[].name] | join(",")' | grep -qx main
}

# Nobody but Art lets a run have production's credential, and a version tag stays what it is.
# Needs GH_TOKEN. GitHub shows who may bypass a tag rule only to administrators, so for
# another token that part isn't checked.
approved_tags_only() {
  local repo=repos/artaro/roomlock got ids id bad=0
  got=$(gh api "$repo/environments/production" | jq -c '{
    reviewers: [.protection_rules[] | select(.type == "required_reviewers") | .reviewers[].reviewer.login],
    administrators_bypass: .can_admins_bypass}') || return 1
  [ "$got" = '{"reviewers":["artaro"],"administrators_bypass":false}' ] || { echo "the environment has $got"; bad=1; }
  got=$(gh api "$repo/environments/production/deployment-branch-policies" | jq -r '[.branch_policies[] | "\(.type) \(.name)"] | join(", ")') || return 1
  [ "$got" = "branch main" ] || { echo "these may ask for approval: '$got', want only 'branch main'"; bad=1; }

  ids=$(gh api "$repo/rulesets?targets=tag&per_page=100" | jq -r '.[] | select(.target == "tag" and .enforcement == "active") | .id') || return 1
  for id in $ids; do
    got=$(gh api "$repo/rulesets/$id") || return 1
    if jq -e '(.conditions.ref_name | (.include | any(. == "refs/tags/v*" or . == "~ALL")) and .exclude == [])
        and ([.rules[].type] | contains(["deletion", "update"])) and (.bypass_actors // []) == []' <<<"$got" >/dev/null; then
      return $bad
    fi
  done
  echo "no active rule keeps every v* tag from being updated and deleted"
  return 1
}

github() { check "017 R8: approved tags only" approved_tags_only; }

# --- outside (017 R17), on GitHub ---------------------------------------------

# One lost answer isn't "down": three tries, within 2 minutes unless answers are slow.
site_works_outside() {
  local try
  for try in 1 2 3; do
    [ "$try" = 1 ] || sleep 50
    echo "try $try, $(date -u +%T) UTC"
    # The home page is a part of the certificate's check, which trusts no unknown issuer.
    if cert_trusted && pages_work; then return 0; fi
  done
  return 1
}

# --- bucket (017 R14), on the server --------------------------------------------

# With the server's own credential, stores a small object where the backups go, and then
# tries to change and to delete it. The bucket's lock must refuse both. The object stays
# until the lifecycle rule deletes it; restore.sh doesn't take it for a backup.
locked_backups() {
  local image
  image=$(kubectl -n "$NS" get cronjob backup -o jsonpath='{.spec.jobTemplate.spec.template.spec.containers[0].image}') || return 1
  kubectl -n "$NS" delete pod bucket-check --ignore-not-found >/dev/null
  kubectl -n "$NS" apply -f - >/dev/null <<YAML || return 1
apiVersion: v1
kind: Pod
metadata: {name: bucket-check}
spec:
  restartPolicy: Never
  activeDeadlineSeconds: 300
  automountServiceAccountToken: false
  priorityClassName: $NS
  securityContext: {runAsNonRoot: true, runAsUser: 70, runAsGroup: 70, fsGroup: 70, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: check
      image: $image
      envFrom: [{secretRef: {name: backup}}]
      command:
        - sh
        - -c
        - |
          file="r2:\$R2_BUCKET/production/lock-check-\$(date -u +%Y-%m-%dT%H-%M-%SZ)"
          store() { echo "\$1" | rclone rcat --retries 1 "\$file"; }
          store first || { echo "can't store anything"; exit 1; }
          if store second; then echo "NOT LOCKED: it could be changed"; bad=1; fi
          if rclone deletefile --retries 1 "\$file"; then echo "NOT LOCKED: it could be deleted"; bad=1; fi
          [ "\$(rclone cat "\$file")" = first ] || { echo "it isn't what was stored"; bad=1; }
          exit "\${bad:-0}"
      resources: {limits: {memory: 128Mi}}
      securityContext: {allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}
      volumeMounts: [{name: work, mountPath: /work}]
  volumes: [{name: work, emptyDir: {}}]
YAML
  kubectl -n "$NS" wait --for=jsonpath='{.status.containerStatuses[0].state.terminated.reason}' pod/bucket-check --timeout=300s >/dev/null || return 1
  kubectl -n "$NS" logs bucket-check
  [ "$(kubectl -n "$NS" get pod bucket-check -o jsonpath='{.status.phase}')" = Succeeded ] || return 1
  kubectl -n "$NS" delete pod bucket-check >/dev/null
}

deployer() {
  check "007 R5: deployed images are the commit's SHA tags" images_are_sha
  check "007 R5: images have amd64 and arm64 variants" images_multiarch
  check "007 R6: live commit header matches the deployed SHA" live_header_matches
  check "007 R13: certificate is trusted and has 14 days left" cert_trusted
  check "007 R13: http redirects permanently to https" http_redirects
  check "007 R13: HSTS header is set" header_is "strict-transport-security: max-age=31536000"
  check "007 R14: only ports 22, 80, 443 and 6443 are open" only_public_ports
  check "007 R14: the API is not public" api_not_public
  check "007 R15: noindex header is set" header_is "x-robots-tag: noindex"
  check "021 R1: security headers are set" security_headers
  check "017 R19: one policy per response" app_policy
  check "021 R7: spoofed forwarding headers don't escape the sign-in limit" sign_in_limit_holds
  check "014 R10: a visitor can't choose the request ID" visitor_cannot_choose_id
  check "007 R16: deployer can deploy and nothing more" deployer_scope
  check "007 R16: environment accepts main only" environment_main_only
  if [ "$ENV" = production ]; then github; fi
}

# --- admin (R17, R18, R20, R21), on the server --------------------------------

psql_q() { kubectl -n "$NS" exec postgres-0 -- psql -U roomlock -d roomlock -tAc "$1"; }

privileged_refused() {
  local out
  out=$(kubectl -n "$NS" run psa-probe --image=busybox --dry-run=server --restart=Never \
    --overrides='{"spec":{"containers":[{"name":"p","image":"busybox","securityContext":{"privileged":true}}]}}' 2>&1)
  echo "$out"
  printf '%s' "$out" | grep -q 'violates PodSecurity "restricted'
}

secret_not_in_git() {
  local pw
  kubectl -n "$NS" get secret postgres >/dev/null || return 1
  pw=$(kubectl -n "$NS" get secret postgres -o jsonpath='{.data.password}' | base64 -d)
  [ "${#pw}" -eq 64 ] || { echo "password is not 64 hex characters"; return 1; }
  # The repository, wherever it is checked out next to this script, never contains it.
  ! grep -rqF "$pw" "$here/.." 2>/dev/null
}

secrets_encrypted() { k3s secrets-encrypt status | tee /dev/stderr | grep -qi 'Encryption Status: Enabled'; }

inventory_window() {
  local missing
  missing=$(psql_q "SELECT count(*) FROM room_types rt CROSS JOIN generate_series((now() AT TIME ZONE 'UTC')::date, (now() AT TIME ZONE 'UTC')::date + 89, '1 day') AS d(night) WHERE NOT EXISTS (SELECT 1 FROM inventory i WHERE i.room_type_id = rt.id AND i.night = d.night::date)")
  echo "room-type nights missing in today..today+89 (UTC): $missing"
  [ "$missing" = 0 ]
}

ids_survive_reseed() {
  local before after job=reseed-check-$(date +%s)
  local q="SELECT string_agg(city || ':' || first || ':' || last, ',' ORDER BY city) FROM (SELECT city, min(id) || '/' || (array_agg(name ORDER BY id))[1] AS first, max(id) || '/' || (array_agg(name ORDER BY id DESC))[1] AS last FROM hotels GROUP BY city) s"
  before=$(psql_q "$q")
  kubectl -n "$NS" create job "$job" --from=cronjob/reseed >/dev/null
  kubectl -n "$NS" wait --for=condition=complete "job/$job" --timeout=600s || return 1
  after=$(psql_q "$q")
  kubectl -n "$NS" delete job "$job" >/dev/null
  [ -n "$before" ] && [ "$before" = "$after" ] || { echo "before: $before"; echo "after:  $after"; return 1; }
}

memory_budget() {
  local limits used max
  limits=$(kubectl -n "$NS" get deploy,statefulset -o jsonpath='{range .items[*]}{range .spec.template.spec.containers[*]}{.resources.limits.memory}{"\n"}{end}{end}' |
    awk '/Mi$/{s+=$1} /Gi$/{s+=$1*1024} END{print s}')
  used=$(kubectl top node --no-headers | awk '{v=$4; if (v ~ /Gi$/) v=v*1024; sub(/Mi$/,"",v); s+=v} END{print int(s)}')
  # The limits of 014 R20 and 017 R6. The node's number is for both environments together.
  max=3584
  [ "$ENV" = production ] && max=3712
  echo "limits ${limits} Mi (max $max), node in use ${used} Mi (max 8192)"
  [ "$limits" -le "$max" ] && [ "$used" -le 8192 ]
}

topic_has_3_partitions() {
  local out
  out=$(kubectl -n "$NS" exec redpanda-0 -- rpk topic describe booking-events -p) || return 1
  echo "$out"
  [ "$(printf '%s\n' "$out" | awk '$1 ~ /^[0-9]+$/' | wc -l)" -eq 3 ]
}

redis_cli() { kubectl -n "$NS" exec deploy/redis -- redis-cli "$@"; }

# Redis runs with spec 013's flags, and a search on the site stores a page. The highest
# price is the time in seconds, so no earlier search can have stored the same page.
search_is_cached() {
  local flags before after
  flags=$(for f in maxmemory maxmemory-policy save appendonly; do redis_cli CONFIG GET "$f" | tail -n +2; done | paste -sd, -)
  echo "maxmemory, policy, save, appendonly: $flags"
  [ "$flags" = "33554432,volatile-ttl,,no" ] || return 1
  before=$(redis_cli --scan --pattern 'search:page:v1:*') || return 1
  curl -fsS -o /dev/null --max-time 15 "$BASE/search?city=Bangkok&checkIn=$(utc_date 7)&checkOut=$(utc_date 9)&guests=2&maxPrice=$(date +%s)" || return 1
  after=$(redis_cli --scan --pattern 'search:page:v1:*') || return 1
  printf '%s\n' "$after" | grep -vxF -e "" -f <(printf '%s\n' "$before") || { echo "the search stored no new page"; return 1; }
}

traefik_keeps_client_address() {
  local policy
  policy=$(kubectl -n kube-system get service traefik -o jsonpath='{.spec.externalTrafficPolicy}') || return 1
  echo "externalTrafficPolicy is '$policy', want 'Local' (re-run bootstrap.sh)"
  [ "$policy" = Local ]
}

# in_cluster <service:port> <path>: GET from a Service that has no way in from outside,
# through the Kubernetes API. Fails on any status but 2xx.
in_cluster() { kubectl get --raw "/api/v1/namespaces/$NS/services/$1/proxy$2"; }

search_page() { curl -fsS -o /dev/null --max-time 15 "$BASE/search?city=Bangkok&checkIn=$(utc_date 7)&checkOut=$(utc_date 9)&guests=2"; }

# Every metric that the dashboards and the rules name has been seen in the last hours.
# The objectives need requests between two scrapes, so this searches until they exist.
metrics_exist() {
  local wanted found missing="" _
  local rules=("$here/base/monitoring/rules.yaml")
  [ "$ENV" = staging ] || rules+=("$here/overlays/production/monitoring/rules-production.yaml")
  wanted=$(cat "$here"/base/monitoring/dashboards/*.json "${rules[@]}" |
    grep -oE '\b(roomlock[_:]|redpanda_kafka_|traefik_|certmanager_|container_(memory|spec|fs)_)[a-z0-9_:]+' | sort -u)
  [ "$(wc -l <<<"$wanted")" -ge 20 ] || { echo "found too few metric names in $here/base/monitoring: $wanted"; return 1; }
  for _ in $(seq 12); do
    search_page || return 1
    found=$(in_cluster prometheus:9090 "/api/v1/label/__name__/values?start=$(date -d '-1 hour' +%s)" | grep -oE '"[a-z0-9_:]+"' | tr -d '"') || return 1
    missing=$(grep -vxF -f <(printf '%s\n' "$found") <<<"$wanted") || return 0
    sleep 15
  done
  echo "not in Prometheus: $missing"
  return 1
}

nobody_can_edit() {
  local count code
  count=$(in_cluster grafana:3000 "/api/search?type=dash-db" | grep -o '"type":"dash-db"' | wc -l)
  [ "$count" -eq 3 ] || { echo "a visitor sees $count dashboards, want 3"; return 1; }
  code=$(kubectl -n "$NS" exec deploy/grafana -- curl -sS -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
    -d '{"dashboard":{"title":"check"},"overwrite":true}' http://localhost:3000/api/dashboards/db) || return 1
  echo "saving a dashboard answered $code, want 403"
  [ "$code" = 403 ]
}

dashboards_work() { metrics_exist && nobody_can_edit; }

no_way_in() {
  local name type routes bad=0
  for name in prometheus tempo grafana $([ "$ENV" = staging ] || echo alertmanager); do
    type=$(kubectl -n "$NS" get service "$name" -o jsonpath='{.spec.type}') || return 1
    [ "$type" = ClusterIP ] || { echo "service $name is a $type"; bad=1; }
  done
  # Every Service name in every route of the cluster, one route a line.
  routes=$(kubectl get ingresses.networking.k8s.io,ingressroutes.traefik.io,ingressroutetcps.traefik.io,ingressrouteudps.traefik.io -A \
    -o jsonpath='{range .items[*]}{.kind}/{.metadata.name}: {..service.name} {..services[*].name}{"\n"}{end}') || return 1
  echo "$routes"
  grep -q '^Ingress/web: web' <<<"$routes" || { echo "the site's own route isn't in the list"; return 1; }
  ! grep -E ': .*\b(prometheus|tempo|grafana|alertmanager)\b' <<<"$routes" && [ "$bad" = 0 ]
}

# Prometheus has an Alertmanager, and that one has the alert that always fires and sent it
# to Discord without an error.
alerts_are_sent() {
  local alerts failures
  alerts=$(in_cluster alertmanager:9093 "/api/v2/alerts?filter=alertname%3DAlertingWorks") || return 1
  [[ "$alerts" = *'"receivers":[{"name":"discord-daily"}]'* ]] || { echo "Alertmanager doesn't have the alert AlertingWorks: $alerts"; return 1; }
  failures=$(in_cluster alertmanager:9093 /metrics | grep '^alertmanager_notifications_failed_total{integration="discord"' | grep -v ' 0$')
  [ -z "$failures" ] || { echo "Discord refused messages:"; echo "$failures"; return 1; }
}

prometheus_scope() {
  local bad=0 v as="--as=system:serviceaccount:$NS:prometheus"
  for v in "list nodes" "get nodes --subresource=metrics"; do
    # shellcheck disable=SC2086
    can $v "$as" || { echo "should be allowed: $v (re-run bootstrap.sh)"; bad=1; }
  done
  for v in "get nodes --subresource=proxy" "create nodes --subresource=proxy" "patch nodes" "get secrets" "list pods" \
    "create pods" "create pods --subresource=exec" "get configmaps"; do
    # shellcheck disable=SC2086
    can $v "$as" -n "$NS" && { echo "should be refused: $v"; bad=1; }
  done
  return $bad
}

# has_sample <time>: Prometheus knows whether the API answered at that time.
has_sample() { [[ "$(in_cluster prometheus:9090 "/api/v1/query?query=up%7Bjob%3D%22api%22%7D&time=$1")" = *'"value":'* ]]; }

# has_trace <request ID>: Tempo has it, within 40 seconds.
has_trace() {
  local _
  for _ in $(seq 20); do
    [[ "$(in_cluster tempo:3200 "/api/traces/$1" 2>/dev/null)" = *'"spanId"'* ]] && return 0
    sleep 2
  done
  return 1
}

# Restarts Prometheus and Tempo, then finds a sample and a trace from before.
monitoring_survives_restart() {
  local want settings line id at name
  settings=$(in_cluster prometheus:9090 /api/v1/status/runtimeinfo && in_cluster tempo:3200 /status/config) || return 1
  # Prometheus writes "1GB" as 1GiB. Tempo has the retention in two places.
  for want in '"storageRetention":"15d or 1GiB"' 'rate_limit_bytes: 20000$' 'burst_size_bytes: 2000000$'; do
    grep -qE "$want" <<<"$settings" || { echo "not set: $want"; return 1; }
  done
  [ "$(grep -cE '^ +block_retention: 168h0m0s$' <<<"$settings")" -eq 2 ] || { echo "Tempo doesn't keep 7 days"; return 1; }

  line=$(request_log) || { echo "$line"; return 1; }
  id=$(sed -n 's/.*"request_id":"\([0-9a-f]\{32\}\)".*/\1/p' <<<"$line")
  [ -n "$id" ] || { echo "no request ID in: $line"; return 1; }
  has_trace "$id" || { echo "Tempo didn't get trace $id"; return 1; }
  at=$(date +%s)
  has_sample "$at" || { echo "Prometheus has no sample of the API"; return 1; }

  kubectl -n "$NS" delete pod prometheus-0 tempo-0 --timeout=120s || return 1
  for name in prometheus tempo; do
    kubectl -n "$NS" rollout status "statefulset/$name" --timeout=180s || return 1
  done
  has_sample "$at" || { echo "the sample from before the restart is gone"; return 1; }
  has_trace "$id" || { echo "trace $id from before the restart is gone"; return 1; }
}
admin() {
  check "007 R17: a privileged pod is refused" privileged_refused
  check "007 R18: postgres secret exists and is not in git" secret_not_in_git
  check "007 R18: secrets are encrypted at rest" secrets_encrypted
  check "007 R20: inventory covers today to today plus 89" inventory_window
  if [ "$ENV" = staging ]; then
    check "007 R20: hotel ids survive a reseed" ids_survive_reseed
    check "012 R21: memory limits and node usage fit the budget" memory_budget
  else
    check "017 R6: memory budget" memory_budget
    check "017 R16: alerts are sent" alerts_are_sent
  fi
  check "012 R21: booking-events exists with 3 partitions" topic_has_3_partitions
  check "013 R13: search pages are cached in Redis" search_is_cached
  check "021 R3: Traefik keeps the client address" traefik_keeps_client_address
  check "014 R16: every metric exists and nobody can edit" dashboards_work
  check "014 R21: monitoring has no way in from outside" no_way_in
  check "014 R21: Prometheus can only read node metrics" prometheus_scope
  # Last, because it restarts two pods that the checks above read.
  check "014 R19: metrics and traces survive a restart" monitoring_survives_restart
}

case "${1:-}" in
  smoke) [ -n "${2:-}" ] || usage; smoke "$2" ;;
  deployer) deployer ;;
  github) [ "$ENV" = production ] || usage; github ;;
  outside) [ "$ENV" = production ] || usage; check "017 R17: the site works from outside" site_works_outside ;;
  bucket)
    [ "$ENV" = production ] || usage
    kubectl() { k3s kubectl "$@"; }
    check "017 R14: locked backups" locked_backups
    ;;
  admin)
    kubectl() { k3s kubectl "$@"; }
    admin
    ;;
  *) usage ;;
esac
echo "$failed check(s) failed"
exit "$failed"
