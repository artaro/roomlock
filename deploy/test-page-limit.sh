#!/usr/bin/env bash
# Spec 017 R18 on a throwaway k3s cluster in Docker, with its own Traefik and the
# Ingresses and middlewares that a deploy applies. In CI, and by `make test-page-limit`.
#
# Behind a proxy with its own CA, K3S_DOCKER_ARGS can mount that CA for image pulls.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=versions.env
. "$here/versions.env"
HOST=$(sed -n 's/^HOST=//p' "$here/overlays/staging/staging.env")
NS=roomlock-staging
run=roomlock-limit-$$
work=$(mktemp -d)
clients=("$run-a" "$run-b" "$run-c") # each has its own address
failed=0

cleanup() {
  docker rm -f "$run" "${clients[@]}" >/dev/null 2>&1
  docker network rm "$run" >/dev/null 2>&1
  rm -rf "$work"
}
trap cleanup EXIT

die() { echo "$*" >&2; exit 1; }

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

k() { docker exec -i "$run" kubectl "$@"; }

# retry <seconds> <command...>: until it works.
retry() {
  local end=$((SECONDS + $1))
  shift
  until "$@" >"$work/retry" 2>&1; do
    [ "$SECONDS" -lt "$end" ] || { cat "$work/retry" >&2; return 1; }
    sleep 2
  done
}

# --- The cluster ----------------------------------------------------------------

docker network create "$run" >/dev/null || die "no Docker network"
# shellcheck disable=SC2086 # several arguments
docker run -d --name "$run" --network "$run" --privileged --tmpfs /run --tmpfs /var/run ${K3S_DOCKER_ARGS:-} \
  "rancher/k3s:${K3S_VERSION/+/-}" server --disable=metrics-server >/dev/null || die "k3s didn't start"
for name in "${clients[@]}"; do
  docker run -d --name "$name" --network "$run" --entrypoint sleep curlimages/curl:8.17.0 1d >/dev/null || die "no client"
done
docker cp -q "$here" "$run:/deploy" || die "no manifests"

retry 90 k get serviceaccount default || die "the cluster isn't ready"
sed "s/NAMESPACE/$NS/; s/HOST/$HOST/" "$here/environment/namespace.yaml" | k apply -f - -f /deploy/cluster/traefik-config.yaml >/dev/null || die "no namespace"
retry 180 k get crd middlewares.traefik.io || die "Traefik has no CRDs"

openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=$HOST" -addext "subjectAltName=DNS:$HOST" \
  -keyout "$work/key" -out "$work/cert" 2>/dev/null || die "no certificate"
docker cp -q "$work" "$run:/tls"
k -n "$NS" create secret tls web-tls --cert=/tls/cert --key=/tls/key >/dev/null || die "no secret"

# What a deploy applies, without the pods: `web` is a server that logs each request.
k kustomize /deploy/overlays/staging | awk 'BEGIN { RS = "---\n"; ORS = "---\n" } /(^|\n)kind: (Ingress|Middleware)\n/' >"$work/routes.yaml"
k apply -f - <"$work/routes.yaml" >/dev/null || die "no routes"
k -n "$NS" apply -f - >/dev/null <<'YAML' || die "no web server"
apiVersion: v1
kind: Service
metadata:
  name: web
spec:
  selector:
    app: web
  ports:
    - port: 3000
---
apiVersion: v1
kind: Pod
metadata:
  name: web
  labels:
    app: web
spec:
  securityContext:
    runAsNonRoot: true
    runAsUser: 1000
    seccompProfile:
      type: RuntimeDefault
  containers:
    - name: web
      image: traefik/whoami:v1.11.0
      args: ["--port=3000", "--verbose"]
      securityContext:
        allowPrivilegeEscalation: false
        capabilities:
          drop: ["ALL"]
YAML
k -n "$NS" wait --for=condition=Ready pod/web --timeout=120s >/dev/null || die "the web server isn't ready"
address=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$run")

# visit <client> <curl option...>: from that client's address, with our certificate.
visit() {
  local client=$1
  shift
  docker exec "$client" curl -sS --cacert /tmp/cert --max-time 20 --resolve "$HOST:443:$address" "$@"
}
for name in "${clients[@]}"; do docker cp -q "$work/cert" "$name:/tmp/cert"; done
ready() { visit "$run-a" -f "https://$HOST/photos/ready" && visit "$run-a" -f "https://$HOST/ready"; }
retry 120 ready || die "Traefik doesn't answer"
sleep 2 # the first requests' tokens are back

# --- The checks -----------------------------------------------------------------

# burst <client> <path>: 130 quick requests; prints how many got each status, as "200:100 429:30".
burst() {
  visit "$1" --path-as-is --parallel --parallel-immediate --parallel-max 65 -o /dev/null -w '%{http_code}\n' "https://$HOST$2?n=[1-130]" |
    sort | uniq -c | awk '{ printf "%s%s:%s", sep, $2, $1; sep = " " }'
}

# is_limited <counts>: the first 100 pass, and few more while the requests are sent.
is_limited() {
  [[ "$1" =~ ^200:([0-9]+)\ 429:([0-9]+)$ ]] || return 1
  [ "${BASH_REMATCH[1]}" -ge 100 ] && [ "${BASH_REMATCH[1]}" -le 125 ]
}

page_limit() {
  local page other file static climb head want served bad=0
  page=$(burst "$run-a" /search)
  head=$(visit "$run-a" -D - -o /dev/null --parallel --parallel-max 20 "https://$HOST/refused?n=[1-20]" | tr -d '\r')
  other=$(burst "$run-b" /search)
  file=$(burst "$run-b" /photos/a.webp)
  static=$(burst "$run-b" /_next/static/a.js)
  climb=$(burst "$run-c" /photos/../login)
  echo "page: $page; a second address: $other; photo: $file; script: $static; /photos/../login: $climb"

  is_limited "$page" || { echo "a page isn't limited to 100"; bad=1; }
  is_limited "$other" || { echo "a second address has no limit of its own"; bad=1; }
  [ "$file" = 200:130 ] && [ "$static" = 200:130 ] || { echo "files count"; bad=1; }
  is_limited "$climb" || { echo "a path through /photos/ escapes the limit"; bad=1; }

  # The web app saw the pages that were answered, and none of the refused.
  served=$(k -n "$NS" logs web | grep -c 'GET /search ')
  echo "the web app served $served"
  [ "$served" = $(($(sed 's/200:\([0-9]*\).*/\1/' <<<"$page") + $(sed 's/200:\([0-9]*\).*/\1/' <<<"$other"))) ] || bad=1

  head=$(awk '/^HTTP\/2 429/ { f = 1 } f && /^$/ { exit } f' <<<"$head")
  echo "$head"
  for want in "retry-after: [0-9]+" "x-frame-options: DENY" "x-content-type-options: nosniff" \
    "referrer-policy: strict-origin-when-cross-origin" "permissions-policy: camera=\(\), microphone=\(\), geolocation=\(\)"; do
    grep -qixE "$want" <<<"$head" || { echo "the 429 lacks $want"; bad=1; }
  done
  return $bad
}

check "017 R18: page limit" page_limit
echo "$failed check(s) failed"
exit "$failed"
