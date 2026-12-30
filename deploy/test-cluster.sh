#!/usr/bin/env bash
# Runs both environments on a throwaway k3s in Docker and checks them (spec 017 section 8,
# "Isolation"). CI runs it when deploy/ changes; on a computer it needs Docker and kubectl.
#
#   deploy/test-cluster.sh          about 10 minutes
#   KEEP=1 deploy/test-cluster.sh   leaves the cluster running, to look at a failure
#
# It uses the server's own scripts: the bootstrap, then a deploy of each environment with
# images built from this checkout. Pebble, Let's Encrypt's test server, issues the
# certificates. The checks run in this order, because later ones need the deploys.
# K3S_DOCKER_ARGS adds arguments to the cluster's `docker run`.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
name=roomlock-test-$$
work=$(mktemp -d)
failed=0
unset GITHUB_OUTPUT GITHUB_STEP_SUMMARY # deploy.sh would report these deploys as real ones
# shellcheck source=versions.env
. "$here/versions.env"

cleanup() {
  if [ -n "${KEEP:-}" ]; then
    echo "kept: docker rm -fv $name; export KUBECONFIG=$work/admin CURL_HOME=$work"
  else
    docker rm -fv "$name" >/dev/null 2>&1
    rm -rf "$work"
  fi
}
trap cleanup EXIT

step() { printf '\n== %s (%s s)\n' "$*" "$SECONDS"; }
die() { echo "FAIL  setup: $*"; kubectl get pods -A 2>/dev/null; exit 1; }

# check "<id: title>" <command...>: runs the command, prints PASS or FAIL.
check() {
  local title=$1 out
  shift
  if out=$("$@" 2>&1); then
    printf 'PASS  %s (%s s)\n' "$title" "$SECONDS"
  else
    printf 'FAIL  %s\n%s\n' "$title" "$(printf '%s' "$out" | tail -40 | sed 's/^/      /')"
    failed=$((failed + 1))
  fi
}

not() { ! "$@"; }

# until_ok <seconds> <command...>: repeats it until it works.
until_ok() {
  local end=$((SECONDS + $1))
  shift
  until "$@" >/dev/null 2>&1; do
    [ "$SECONDS" -lt "$end" ] || return 1
    sleep 1
  done
}

host_of() { sed -n 's/^HOST=//p' "$here/overlays/$1/$1.env"; }
as() { KUBECONFIG=$work/deployer-$1 kubectl "${@:2}"; } # as <environment>: its deploy credential

# --- setup ----------------------------------------------------------------------

sha=$(git -C "$here" rev-parse HEAD) || exit 1
step "Images of this checkout"
build() { docker image inspect "$1" >/dev/null 2>&1 || docker build -q -t "$1" "${@:2}"; }
build "ghcr.io/artaro/roomlock-api:$sha" "$here/../api" & api=$!
build "ghcr.io/artaro/roomlock-migrate:$sha" -f "$here/../api/migrations.Dockerfile" "$here/../api" & migrate=$!
build "ghcr.io/artaro/roomlock-web:$sha" --build-arg "COMMIT_SHA=$sha" "$here/../web" & web=$!
wait "$api" && wait "$migrate" && wait "$web" || die "an image doesn't build"

step "k3s $K3S_VERSION"
# shellcheck disable=SC2086
docker run -d --privileged --name "$name" ${K3S_DOCKER_ARGS:-} "rancher/k3s:${K3S_VERSION/+/-}" server --secrets-encryption >/dev/null || die "docker run"
ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name")
export KUBECONFIG=$work/admin
until_ok 60 docker exec "$name" test -s /etc/rancher/k3s/k3s.yaml || die "k3s didn't start"
docker exec "$name" cat /etc/rancher/k3s/k3s.yaml | sed "s/127.0.0.1/$ip/" >"$KUBECONFIG"
chmod 600 "$KUBECONFIG"
until_ok 60 docker exec "$name" ctr -n k8s.io version || die "containerd didn't start"
docker save "ghcr.io/artaro/roomlock-api:$sha" "ghcr.io/artaro/roomlock-migrate:$sha" "ghcr.io/artaro/roomlock-web:$sha" |
  docker exec -i "$name" ctr -n k8s.io images import - >/dev/null || die "import the images"
until_ok 180 kubectl -n kube-system get service traefik || die "Traefik wasn't installed"
until_ok 120 kubectl -n kube-system rollout status deploy/traefik --timeout=5s || die "Traefik isn't ready"

step "Pebble, and DNS inside the cluster for both hosts"
staging_host=$(host_of staging) production_host=$(host_of production)
traefik=$(kubectl -n kube-system get service traefik -o jsonpath='{.spec.clusterIP}')
kubectl apply -f - <<EOY || die "Pebble"
apiVersion: v1
kind: ConfigMap
metadata: {name: coredns-custom, namespace: kube-system}
data:
  roomlock.server: |
    $production_host:53 {
      hosts {
        $traefik $production_host $staging_host
      }
    }
---
apiVersion: v1
kind: Namespace
metadata: {name: pebble}
---
apiVersion: v1
kind: Pod
metadata: {name: pebble, namespace: pebble, labels: {app: pebble}}
spec:
  containers:
    - name: pebble
      image: ghcr.io/letsencrypt/pebble:2.8.0
      env: # it takes every answer; cert-manager itself checks that the site gives the right one
        - {name: PEBBLE_VA_ALWAYS_VALID, value: "1"}
        - {name: PEBBLE_VA_NOSLEEP, value: "1"}
        - {name: PEBBLE_AUTHZREUSE, value: "0"} # ask again for each certificate, never remember
---
apiVersion: v1
kind: Service
metadata: {name: pebble, namespace: pebble}
spec: {selector: {app: pebble}, ports: [{name: acme, port: 14000}, {name: manage, port: 15000}]}
EOY
kubectl -n kube-system rollout restart deploy/coredns >/dev/null
kubectl -n kube-system rollout status deploy/coredns --timeout=120s >/dev/null || die "CoreDNS"
kubectl -n pebble wait --for=condition=Ready pod/pebble --timeout=120s >/dev/null || die "Pebble isn't ready"

# The bootstrap as the server gets it, except for the address of the certificate authority.
cp -R "$here" "$work/deploy"
sed -i 's|^    server: https://acme.*|    server: https://pebble.pebble:14000/dir\n    skipTLSVerify: true|' "$work/deploy/cluster/issuers.yaml"
bootstrap() { KUBECTL=kubectl "$work/deploy/bootstrap-cluster.sh" "$ip" ci@example.com "$@"; }
both=("staging=$staging_host" "production=$production_host")

step "Bootstrap: staging alone, as the server has it today, then both"
bootstrap "${both[0]}" >"$work/bootstrap-1" 2>&1 || { tail -40 "$work/bootstrap-1"; die "bootstrap of staging"; }
bootstrap "${both[@]}" >"$work/bootstrap-2" 2>&1 || { tail -40 "$work/bootstrap-2"; die "bootstrap of both"; }
for env in staging production; do
  sed -n "/^----- $env: copy/,/^----- END $env/{/^-----/!p}" "$work/bootstrap-2" >"$work/deployer-$env"
  chmod 600 "$work/deployer-$env"
done
# curl reads its settings from here, in deploy.sh and verify.sh too.
kubectl get --raw /api/v1/namespaces/pebble/services/https:pebble:15000/proxy/roots/0 >"$work/ca.pem" || die "Pebble's root certificate"
export CURL_HOME=$work
cat >"$work/.curlrc" <<EOC
cacert = "$work/ca.pem"
noproxy = "$production_host,$staging_host"
resolve = "$production_host:443:$ip"
resolve = "$staging_host:443:$ip"
resolve = "$production_host:80:$ip"
resolve = "$staging_host:80:$ip"
EOC

step "Deploy both, each with its own credential"
pids=()
for env in staging production; do
  KUBECONFIG=$work/deployer-$env "$here/deploy.sh" "$env" "$sha" >"$work/deploy-$env" 2>&1 &
  pids+=($!)
done
wait "${pids[0]}" || { tail -40 "$work/deploy-staging"; die "deploy of staging"; }
wait "${pids[1]}" || { tail -40 "$work/deploy-production"; die "deploy of production"; }
for env in staging production; do
  for workload in statefulset/redpanda statefulset/prometheus statefulset/tempo deploy/redis deploy/grafana; do
    kubectl -n "roomlock-$env" rollout status "$workload" --timeout=180s >/dev/null || die "$env: $workload isn't ready"
  done
done
step "Checks"

# --- R1 -------------------------------------------------------------------------

rendered_production() {
  kubectl kustomize "$here/overlays/production" || return 1
  local template
  for template in "$here"/jobs/*.yaml; do
    echo "---"
    "$here/render-job.sh" production "$(basename "$template")" some-name some-image | sed 's/ *#.*//' || return 1
  done
}

no_staging_names() {
  local all
  all=$(rendered_production) || return 1
  [ "$(grep -c "$production_host" <<<"$all")" -ge 2 ] || { echo "$production_host isn't in the overlay"; return 1; }
  [ "$(grep -cx '  namespace: roomlock-production' <<<"$all")" -ge 30 ] || { echo "few objects in roomlock-production"; return 1; }
  ! grep -inE 'staging|NAMESPACE$' <<<"$all"
}

# ingress <host> [path] [more YAML for spec] [annotation]: an Ingress like the site's.
ingress() {
  local rule="host: \"$1\""
  [ -n "$1" ] || rule=""
  cat <<EOY
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: check
  annotations: {${4:-cert-manager.io/cluster-issuer: letsencrypt}}
spec:
  ingressClassName: traefik
  ${3:-}
  rules:
    - $rule
      http: {paths: [{path: "${2:-/}", pathType: Prefix, backend: {service: {name: web, port: {number: 3000}}}}]}
EOY
}
service() { printf 'apiVersion: v1\nkind: Service\nmetadata: {name: check}\nspec: {ports: [{port: 80}], %s}\n' "$1"; }

# refused <environment> <what>: the policy, and nothing else, refuses the manifest on stdin.
refused() {
  local out
  if out=$(as "$1" -n "roomlock-$1" create --dry-run=server -f - 2>&1); then
    echo "$1's deployer may create $2"
    return 1
  fi
  [[ "$out" = *"ValidatingAdmissionPolicy 'own-host-only'"* ]] || { echo "$1, $2: refused for another reason: $out"; return 1; }
}

own_host_only() {
  local env other host theirs bad=0 verb
  for env in staging production; do
    other=production
    [ "$env" = production ] && other=staging
    host=$(host_of "$env") theirs=$(host_of "$other")

    # Its credential works at home and nowhere else.
    as "$env" -n "roomlock-$env" get pods >/dev/null || { echo "$env's deployer can't read its own pods"; bad=1; }
    for verb in "get pods" "get services" "patch deployments" "create jobs" "create ingresses" "patch networkpolicies"; do
      # shellcheck disable=SC2086
      [ "$(as "$env" auth can-i $verb -n "roomlock-$other" 2>/dev/null)" = no ] || { echo "$env's deployer may $verb in $other"; bad=1; }
    done
    for verb in "patch validatingadmissionpolicies" "delete validatingadmissionpolicybindings" "patch namespaces" "create priorityclasses" "get secrets"; do
      # shellcheck disable=SC2086
      [ "$(as "$env" auth can-i $verb -n "roomlock-$env" 2>/dev/null)" = no ] || { echo "$env's deployer may $verb"; bad=1; }
    done

    # What the site needs is allowed.
    ingress "$host" /login | as "$env" -n "roomlock-$env" create --dry-run=server -f - >/dev/null || { echo "$env's own host is refused"; bad=1; }

    # The ways to receive the other host's requests.
    ingress "$theirs" /login | refused "$env" "the other host" || bad=1
    ingress "" | refused "$env" "a rule without a host" || bad=1
    ingress "*.${production_host#*.}" | refused "$env" "a wildcard host" || bad=1
    ingress "$host" / "defaultBackend: {service: {name: web, port: {number: 3000}}}" | refused "$env" "a default backend" || bad=1
    ingress "$host" / "tls: [{hosts: [\"$theirs\"], secretName: x}]" | refused "$env" "the other TLS host" || bad=1
    ingress "$host" / "tls: [{secretName: x}]" | refused "$env" "TLS without a host" || bad=1
    ingress "$host" "/\`) || Host(\`$theirs" | refused "$env" "a second rule in the path" || bad=1
    ingress "$host" / "" "traefik.ingress.kubernetes.io/router.rulesyntax: v2" | refused "$env" "another Traefik annotation" || bad=1
    # cert-manager would put these names in the certificate, and Traefik would then show it
    # to the other host's visitors.
    ingress "$host" / "" "cert-manager.io/cluster-issuer: letsencrypt, cert-manager.io/alt-names: $theirs" | refused "$env" "a certificate for the other host" || bad=1
    ingress "$host" / "" "acme.cert-manager.io/http01-edit-in-place: \"true\"" | refused "$env" "another cert-manager annotation" || bad=1
    service "type: LoadBalancer" | refused "$env" "a LoadBalancer" || bad=1
    service "externalIPs: [\"$ip\"]" | refused "$env" "the server's address" || bad=1
    if as "$env" -n "roomlock-$env" patch ingress web --dry-run=server --type=json \
      -p "[{\"op\":\"replace\",\"path\":\"/spec/rules/0/host\",\"value\":\"$theirs\"}]" 2>/dev/null; then
      echo "$env's deployer may change its Ingress to $theirs"
      bad=1
    fi
  done

  # A certificate is still issued, with the network policies on: cert-manager's temporary
  # Ingress, Service and pod must all work.
  kubectl -n roomlock-staging delete secret web-tls && kubectl -n roomlock-production delete secret web-tls || return 1
  for env in staging production; do
    until_ok 150 kubectl -n "roomlock-$env" get secret web-tls || {
      echo "$env got no new certificate"
      kubectl -n "roomlock-$env" describe challenges,ingress | tail -30
      bad=1
    }
  done
  return $bad
}

check "017 R1: no staging names" no_staging_names
check "017 R1: own host only" own_host_only

# --- R2 -------------------------------------------------------------------------

secrets_now() { kubectl get secrets -A --field-selector type!=kubernetes.io/tls -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name} {.data}{"\n"}{end}' | grep '^roomlock-'; }

bootstrap_twice() {
  local before after bad=0 env secret password
  before=$(secrets_now)
  [ "$(grep -c '/postgres' <<<"$before")" -eq 3 ] || { echo "want 3 database secrets"; return 1; }
  bootstrap "${both[@]}" >"$work/bootstrap-3" 2>&1 || { tail -20 "$work/bootstrap-3"; return 1; }
  after=$(secrets_now)
  [ "$before" = "$after" ] || { echo "a secret changed"; bad=1; }
  if grep -aE ' (created|configured|deleted)$|" deleted' "$work/bootstrap-3"; then echo "the last run changed these"; bad=1; fi
  for env in staging production; do
    for secret in postgres postgres-superuser; do
      password=$(kubectl -n "roomlock-$env" get secret "$secret" --ignore-not-found -o jsonpath='{.data.password}' | base64 -d)
      [ -n "$password" ] || continue
      if grep -qF "$password" "$work"/bootstrap-[123]; then echo "$env: the password in $secret was shown"; bad=1; fi
    done
  done
  return $bad
}
check "017 R2: bootstrap twice" bootstrap_twice

theirs_refused() { ingress "$production_host" | refused staging "the other host"; }

# As when the bootstrap stopped before its last step: the deployer has its rights, but
# nothing keeps it to its host.
deploy_needs_bootstrap() {
  local out bad=0
  kubectl delete validatingadmissionpolicybinding own-host-only >/dev/null || return 1
  until_ok 30 not theirs_refused || { echo "the rule is still there"; bad=1; }
  if out=$(KUBECONFIG=$work/deployer-staging timeout 60 "$here/deploy.sh" staging "$sha" 2>&1) || [[ "$out" != *"nothing changed: run"* ]]; then
    echo "the deploy didn't stop at once: $out"
    bad=1
  fi
  bootstrap "${both[@]}" >"$work/bootstrap-4" 2>&1 || { tail -20 "$work/bootstrap-4"; return 1; }
  until_ok 30 theirs_refused || { echo "a second bootstrap didn't bring the rule back"; bad=1; }
  return $bad
}
check "017 R2: deploy needs the bootstrap" deploy_needs_bootstrap

# --- R3 -------------------------------------------------------------------------

# Section 6.2's table: who may connect to a service's port. Nobody may to Grafana's,
# which is opened through the API server.
allowed() {
  case "$1" in
    api:8080) echo web ;;
    postgres:5432) echo api worker db ;;
    redis:6379) echo api ;;
    redpanda:9092) echo api worker ;;
    tempo:4318) echo web api worker ;;
    tempo:3200 | prometheus:9090) echo grafana ;;
    api-metrics:9464 | worker-metrics:9464 | redpanda:9644) echo prometheus ;;
    web:3000 | grafana:3000) ;;
  esac
}
targets="web:3000 api:8080 postgres:5432 redis:6379 redpanda:9092 tempo:4318 tempo:3200 api-metrics:9464 worker-metrics:9464 redpanda:9644 prometheus:9090 grafana:3000"
sources="web api worker prometheus grafana db traefik stranger"

# A pod with the labels of a real one. It is never ready, so no Service sends it requests.
connection_pod() {
  local env=$1 source=$2 label="app: $2" t e all=""
  case "$source" in db) label='db: "true"' ;; traefik) label="app.kubernetes.io/name: traefik" ;; esac
  for e in staging production; do for t in $targets; do all="$all ${t%:*}.roomlock-$e:${t#*:}"; done; done
  cat <<EOY
---
apiVersion: v1
kind: Pod
metadata: {name: from-$source, namespace: roomlock-$env, labels: {$label, check: connections}}
spec:
  restartPolicy: Never
  securityContext: {runAsNonRoot: true, runAsUser: 70, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: nc
      image: postgres:17-alpine
      # The sleep: network rules reach a new pod up to a second after it starts.
      command: ["sh", "-c", "sleep 10; for t in $all; do nc -z -w 2 \${t%:*} \${t#*:} 2>/dev/null && echo \$t open || echo \$t closed; done"]
      readinessProbe: {exec: {command: ["false"]}}
      securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
EOY
}

created() { kubectl -n roomlock-production get "$1" -o jsonpath='{.metadata.creationTimestamp}'; }

listed_connections_only() {
  local env source e t got want bad=0 open=0 log path
  # The rules are there before the first pod that listens.
  [[ ! "$(created networkpolicy/refuse-everything-else)" > "$(created statefulset/postgres)" ]] || { echo "Postgres started before the network rules"; bad=1; }
  for env in staging production; do for source in $sources; do connection_pod "$env" "$source"; done; done | kubectl apply -f - >/dev/null || return 1
  for env in staging production; do
    kubectl -n "roomlock-$env" wait --for=jsonpath='{.status.phase}'=Succeeded pod -l check=connections --timeout=240s >/dev/null || return 1
    for source in $sources; do
      log=$(kubectl -n "roomlock-$env" logs "from-$source") || return 1
      for e in staging production; do
        for t in $targets; do
          want=closed
          [ "$env" = "$e" ] && [[ " $(allowed "$t") " = *" $source "* ]] && want=open
          got=$(awk -v t="${t%:*}.roomlock-$e:${t#*:}" '$1 == t {print $2}' <<<"$log")
          [ "$got" = "$want" ] || { echo "$env's $source to $e's $t: $got, want $want"; bad=1; }
          [ "$got" = open ] && open=$((open + 1))
        done
      done
    done
    kubectl -n "roomlock-$env" delete pod -l check=connections --wait=false >/dev/null
  done
  echo "$open connections open"
  # What no pod may open answers all the same: the site through Traefik, Grafana through the API server.
  for env in staging production; do
    curl -fsS -o /dev/null --max-time 10 "https://$(host_of "$env")/" || { echo "$env's site doesn't answer"; bad=1; }
    # Pages and files have an Ingress each, and both add the security headers.
    for path in / /photos/unknown.webp; do
      curl -sS -o /dev/null -D - --max-time 10 "https://$(host_of "$env")$path" | grep -qi '^x-frame-options: DENY' || { echo "$env's $path has no security headers"; bad=1; }
    done
    kubectl get --raw "/api/v1/namespaces/roomlock-$env/services/grafana:3000/proxy/api/health" >/dev/null || { echo "$env's Grafana doesn't answer"; bad=1; }
  done
  return $bad
}
check "017 R3: listed connections only" listed_connections_only

jobs_wait() {
  local i bad=0 job
  # Migrations never retry, so one refused connection fails its Job.
  for i in $(seq 20); do
    "$here/render-job.sh" staging migrate.yaml "check-migrate-$i" "ghcr.io/artaro/roomlock-migrate:$sha"
    echo "---"
  done | kubectl apply -f - >/dev/null || return 1
  # And the scheduled Jobs, which a deploy doesn't run.
  kubectl -n roomlock-staging create job check-reseed --from=cronjob/reseed >/dev/null || return 1
  kubectl -n roomlock-production create job check-daily --from=cronjob/daily >/dev/null || return 1
  for i in $(seq 20); do
    kubectl -n roomlock-staging wait --for=condition=Complete "job/check-migrate-$i" --timeout=100s >/dev/null || { kubectl -n roomlock-staging logs "job/check-migrate-$i" --all-containers; bad=1; }
  done
  for job in "roomlock-staging job/check-reseed" "roomlock-production job/check-daily"; do
    # shellcheck disable=SC2086
    kubectl wait --for=condition=Complete --timeout=100s -n $job >/dev/null || { kubectl logs --all-containers -n $job; bad=1; }
  done
  return $bad
}
check "017 R3: jobs wait" jobs_wait

# --- R4 -------------------------------------------------------------------------

production_sql() { kubectl -n roomlock-production exec postgres-0 -c postgres -- psql -U postgres -d "${2:-roomlock}" -tAc "$1"; }

never_reset() {
  local bad=0 got
  if rendered_production | grep -nE 'reseed|-reset'; then echo "production can reset its data"; bad=1; fi
  got=$(production_sql "SELECT concat_ws(' ', rolsuper, rolcreaterole, rolcreatedb, rolreplication, rolbypassrls) FROM pg_roles WHERE rolname = 'roomlock'")
  [ "$got" = "f f f f f" ] || { echo "the application's role has rights: $got"; bad=1; }
  got=$(production_sql "SELECT count(*) FROM pg_auth_members WHERE member = 'roomlock'::regrole")
  [ "$got" = 0 ] || { echo "the application's role is in $got other roles"; bad=1; }
  got=$(production_sql "SELECT string_agg(datname, ' ') FROM pg_database WHERE datdba = 'roomlock'::regrole")
  [ "$got" = roomlock ] || { echo "the application's role owns: $got"; bad=1; }
  got=$(production_sql "SELECT count(*) FROM pg_stat_activity WHERE datname = 'roomlock' AND usename = 'roomlock'")
  [ "$got" -ge 1 ] || { echo "the application isn't connected as roomlock"; bad=1; }
  # The superuser's password is only in the database's own pod.
  got=$(kubectl -n roomlock-production get deploy,statefulset,cronjob,job -o json | python3 -c '
import json, sys
print(" ".join(i["metadata"]["name"] for i in json.load(sys.stdin)["items"] if "postgres-superuser" in json.dumps(i["spec"])))')
  [ "$got" = postgres ] || { echo "postgres-superuser is used by: $got"; bad=1; }
  return $bad
}
check "017 R4: never reset" never_reset

# --- R6 -------------------------------------------------------------------------

# The pods as Kubernetes runs them: requests equal limits, the class and the sum.
memory_budget() {
  kubectl get pods -A -o json | python3 -c '
import json, sys
def mib(v):
    return float(v[:-2]) * {"Mi": 1, "Gi": 1024}[v[-2:]]
bad, total, count, highest = 0, 0, 0, None
for p in json.load(sys.stdin)["items"]:
    ns, name, spec = p["metadata"]["namespace"], p["metadata"]["name"], p["spec"]
    if ns == "roomlock-staging":
        highest = max(spec.get("priority", 0), highest if highest is not None else -1)
    if ns != "roomlock-production":
        continue
    count += 1
    if spec.get("priority") != 1000:
        print(name, "has priority", spec.get("priority")); bad = 1
    for c in spec["containers"] + spec.get("initContainers", []):
        r = c["resources"]
        if "memory" not in r.get("limits", {}) or r.get("requests", {}).get("memory") != r["limits"]["memory"]:
            print(name, c["name"], "requests less than its limit:", r); bad = 1
    if not any(o["kind"] == "Job" for o in p["metadata"]["ownerReferences"]):
        total += sum(mib(c["resources"]["limits"]["memory"]) for c in spec["containers"])
print(f"{count} production pods, {total:.0f} MiB without Jobs (max 3712); staging: highest priority {highest}")
sys.exit(bad or count < 12 or total > 3712 or highest != 0)'
}
check "017 R6: memory budget" memory_budget

# --- 007 R8 -----------------------------------------------------------------------

# A deploy that changes one middleware and adds another, which the site's Ingress names, as
# #193 did: Traefik takes the second change later than the first. deploy.sh's own probe asks
# twice a second and can miss the gap, so this asks all the time.
web_middlewares() { kubectl -n roomlock-staging get ingress web -o jsonpath='{.metadata.annotations.traefik\.ingress\.kubernetes\.io/router\.middlewares}'; }

new_middleware() {
  local pid bad=0 names lost
  names=$(web_middlewares)
  [[ "$names" = *,roomlock-staging-limit@kubernetescrd ]] || { echo "unexpected middlewares: $names"; return 1; }
  kubectl -n roomlock-staging annotate --overwrite ingress web "traefik.ingress.kubernetes.io/router.middlewares=${names%,*}" || return 1
  sleep 3
  kubectl -n roomlock-staging delete middleware limit || return 1
  kubectl -n roomlock-staging patch middleware headers --type=merge -p '{"spec":{"headers":{"stsSeconds":1}}}' || return 1
  sleep 3
  while :; do curl -s -o /dev/null -w '%{http_code}\n' --max-time 5 "https://$staging_host/login"; done >"$work/codes" &
  pid=$!
  KUBECONFIG=$work/deployer-staging "$here/deploy.sh" staging "$sha" || bad=1
  kill "$pid"
  wait "$pid" 2>/dev/null
  # 429 is the new limit at work, when this asks more often than it allows.
  lost=$(grep -cvxE '200|429' "$work/codes")
  sort "$work/codes" | uniq -c
  [ "$(web_middlewares)" = "$names" ] || { echo "the deploy didn't bring the limit back"; bad=1; }
  [ "$lost" -eq 0 ] || { echo "$lost requests failed"; bad=1; }
  return $bad
}
check "007 R8: a new middleware loses no request" new_middleware

step "Done"
echo "$failed check(s) failed"
exit "$failed"
