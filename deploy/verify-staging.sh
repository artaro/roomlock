#!/usr/bin/env bash
# Spec 007 checks, each named "007 Rn: …" so scripts/check_spec_tests.py can find
# it (R23). Three modes, each running only what its credential can run (6.8):
#
#   verify-staging.sh smoke <sha>   public HTTPS only            (deploy job, R10)
#   verify-staging.sh deployer      the deploy kubeconfig        (deploy job, after success)
#   verify-staging.sh admin         k3s admin, on the server     (runbook; `sudo` on the server)
#
# HOST defaults to the overlay's staging.env. Exit status: number of failed checks.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
HOST=${HOST:-$(sed -n 's/^HOST=//p' "$here/overlays/staging/staging.env")}
BASE="https://$HOST"
NS=roomlock-staging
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
  check "007 R10: home, search and hotel pages work on staging" smoke_pages "$sha"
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
  local sha name
  sha=$(live_sha)
  for name in api web migrate; do
    docker buildx imagetools inspect "ghcr.io/artaro/roomlock-$name:$sha" | grep -q 'linux/arm64' || { echo "$name: no arm64"; return 1; }
    docker buildx imagetools inspect "ghcr.io/artaro/roomlock-$name:$sha" | grep -q 'linux/amd64' || { echo "$name: no amd64"; return 1; }
  done
}

live_header_matches() { home_has_commit "$(live_sha)"; }

cert_trusted() {
  local end days
  curl -fsS --max-time 10 -o /dev/null "$BASE/" || return 1 # default CA bundle, no -k
  end=$(echo | openssl s_client -servername "$HOST" -connect "$HOST:443" 2>/dev/null | openssl x509 -noout -enddate | cut -d= -f2)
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
    "permissions-policy: camera=(), microphone=(), geolocation=()" \
    "content-security-policy: frame-ancestors 'none'"; do
    grep -qixF "$want" <<<"$got" || { echo "missing or different: $want"; bad=1; }
  done
  return $bad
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

# Asks for a hotel that doesn't exist with a chosen request ID, then finds that request
# in the API's log: it must be there, under another ID.
visitor_cannot_choose_id() {
  local id chosen line _
  id=$(shuf -i 100000000000000000-999999999999999999 -n 1)
  chosen=$(openssl rand -hex 16)
  curl -sS -o /dev/null --max-time 15 -H "traceparent: 00-$chosen-00f067aa0ba902b7-01" -H "tracestate: visitor=1" \
    "$BASE/hotels/$id" || return 1
  for _ in $(seq 10); do
    line=$(kubectl -n "$NS" logs -l app=api -c api --since=5m --tail=-1 | grep -F "\"path\":\"/hotels/$id\"") && break
    sleep 1
  done
  [ -n "$line" ] || { echo "the API logged no request for /hotels/$id"; return 1; }
  echo "$line"
  grep -Eq '"request_id":"[0-9a-f]{32}"' <<<"$line" || { echo "the line has no request ID"; return 1; }
  ! grep -qF "$chosen" <<<"$line"
}

only_public_ports() {
  local ip port open=()
  ip=$(getent ahostsv4 "$HOST" | awk 'NR==1{print $1}')
  for port in 22 80 443 6443 3000 5432 8080 10250 30000; do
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
    "patch middlewares.traefik.io" "patch configmaps" "create jobs" "delete jobs" "patch cronjobs" \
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
  can list nodes && { echo "should be refused: cluster-wide objects"; bad=1; }
  can create namespaces && { echo "should be refused: namespaces"; bad=1; }
  return $bad
}

environment_main_only() {
  # Needs GH_TOKEN (the deploy job's GITHUB_TOKEN can read this).
  local policy
  policy=$(gh api repos/artaro/roomlock/environments/staging --jq '.deployment_branch_policy | "\(.protected_branches) \(.custom_branch_policies)"') || return 1
  echo "deployment_branch_policy: $policy"
  # "true false" (protected branches) lets every branch deploy under Rulesets (spec 007 §11), so only a custom main policy passes.
  [ "$policy" = "false true" ] || return 1
  gh api repos/artaro/roomlock/environments/staging/deployment-branch-policies --jq '[.branch_policies[].name] | join(",")' | grep -qx main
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
  check "021 R7: spoofed forwarding headers don't escape the sign-in limit" sign_in_limit_holds
  check "014 R10: a visitor can't choose the request ID" visitor_cannot_choose_id
  check "007 R16: deployer can deploy and nothing more" deployer_scope
  check "007 R16: staging environment accepts main only" environment_main_only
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
  local limits used
  limits=$(kubectl -n "$NS" get deploy,statefulset -o jsonpath='{range .items[*]}{range .spec.template.spec.containers[*]}{.resources.limits.memory}{"\n"}{end}{end}' |
    awk '/Mi$/{s+=$1} /Gi$/{s+=$1*1024} END{print s}')
  used=$(kubectl top node --no-headers | awk '{v=$4; if (v ~ /Gi$/) v=v*1024; sub(/Mi$/,"",v); s+=v} END{print int(s)}')
  echo "limits ${limits} Mi (max 2560), node in use ${used} Mi (max 4608)"
  [ "$limits" -le 2560 ] && [ "$used" -le 4608 ]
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

admin() {
  check "007 R17: a privileged pod is refused" privileged_refused
  check "007 R18: postgres secret exists and is not in git" secret_not_in_git
  check "007 R18: secrets are encrypted at rest" secrets_encrypted
  check "007 R20: inventory covers today to today plus 89" inventory_window
  check "007 R20: hotel ids survive a reseed" ids_survive_reseed
  check "012 R21: memory limits and node usage fit the budget" memory_budget
  check "012 R21: booking-events exists with 3 partitions" topic_has_3_partitions
  check "013 R13: search pages are cached in Redis" search_is_cached
  check "021 R3: Traefik keeps the client address" traefik_keeps_client_address
}

case "${1:-}" in
  smoke) [ -n "${2:-}" ] || { echo "usage: $0 smoke <sha>" >&2; exit 2; }; smoke "$2" ;;
  deployer) deployer ;;
  admin)
    kubectl() { k3s kubectl "$@"; }
    admin
    ;;
  *) echo "usage: $0 smoke <sha> | deployer | admin" >&2; exit 2 ;;
esac
echo "$failed check(s) failed"
exit "$failed"
