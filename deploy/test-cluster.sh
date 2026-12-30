#!/usr/bin/env bash
# Runs both environments on a throwaway k3s in Docker and checks them (spec 017 section 8,
# "Isolation"). CI runs it when deploy/ changes; on a computer it needs Docker and kubectl.
#
#   deploy/test-cluster.sh          about 20 minutes
#   KEEP=1 deploy/test-cluster.sh   leaves the cluster running, to look at a failure
#
# It uses the server's own scripts: the bootstrap, then a deploy of each environment with
# images built from this checkout. Pebble, Let's Encrypt's test server, issues the
# certificates. The checks run in this order, because later ones need the deploys. The
# committed files are deployed, so commit before you run it.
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
[ "$(git -C "$here" rev-parse --is-shallow-repository)" = false ] || die "needs the full git history: git fetch --unshallow"
step "Images of this checkout"
build() { docker image inspect "$1" >/dev/null 2>&1 || docker build -q -t "$1" "${@:2}"; }
build "ghcr.io/artaro/roomlock-api:$sha" "$here/../api" & api=$!
build "ghcr.io/artaro/roomlock-migrate:$sha" -f "$here/../api/migrations.Dockerfile" "$here/../api" & migrate=$!
build "ghcr.io/artaro/roomlock-web:$sha" --build-arg "COMMIT_SHA=$sha" "$here/../web" & web=$!
build "ghcr.io/artaro/roomlock-backup:$sha" "$here/backup" & backup=$!
wait "$api" && wait "$migrate" && wait "$web" && wait "$backup" || die "an image doesn't build"

step "k3s $K3S_VERSION"
# shellcheck disable=SC2086
docker run -d --privileged --name "$name" ${K3S_DOCKER_ARGS:-} "rancher/k3s:${K3S_VERSION/+/-}" server --secrets-encryption >/dev/null || die "docker run"
ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name")
export KUBECONFIG=$work/admin
until_ok 60 docker exec "$name" test -s /etc/rancher/k3s/k3s.yaml || die "k3s didn't start"
docker exec "$name" cat /etc/rancher/k3s/k3s.yaml | sed "s/127.0.0.1/$ip/" >"$KUBECONFIG"
chmod 600 "$KUBECONFIG"
until_ok 60 docker exec "$name" ctr -n k8s.io version || die "containerd didn't start"
docker save "ghcr.io/artaro/roomlock-api:$sha" "ghcr.io/artaro/roomlock-migrate:$sha" "ghcr.io/artaro/roomlock-web:$sha" "ghcr.io/artaro/roomlock-backup:$sha" |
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

step "A storage service and a Discord to talk to, in this checkout's own images"
kubectl apply -f - <<EOY || die "storage and Discord"
apiVersion: v1
kind: Namespace
metadata: {name: outside}
---
apiVersion: v1
kind: Pod
metadata: {name: storage, namespace: outside, labels: {app: storage}}
spec:
  containers:
    - name: storage
      image: ghcr.io/artaro/roomlock-backup:$sha
      command: ["sh", "-c", "mkdir -p /tmp/s3/backups && exec rclone serve s3 --addr :9000 --dir-cache-time 1s --auth-key right-id,right-key /tmp/s3"]
---
apiVersion: v1
kind: Service
metadata: {name: storage, namespace: outside}
spec: {selector: {app: storage}, ports: [{port: 9000}]}
---
# Prints each message on a line of its log, after the time.
apiVersion: v1
kind: Pod
metadata: {name: discord, namespace: outside, labels: {app: discord}}
spec:
  containers:
    - name: discord
      image: ghcr.io/artaro/roomlock-web:$sha
      command:
        - node
        - -e
        - |
          require("http").createServer((q, s) => {
            let b = "";
            q.on("data", (d) => (b += d)).on("end", () => {
              console.log(Math.floor(Date.now() / 1000), q.url, b.replace(/\\s+/g, " "));
              s.writeHead(204).end();
            });
          }).listen(8080);
---
apiVersion: v1
kind: Service
metadata: {name: discord, namespace: outside}
spec: {selector: {app: discord}, ports: [{port: 8080}]}
EOY
kubectl -n outside wait --for=condition=Ready pod --all --timeout=120s >/dev/null || die "storage or Discord isn't ready"
age_key=$(kubectl -n outside exec storage -- age-keygen 2>"$work/keygen" | grep '^AGE-SECRET-KEY-') || die "age-keygen: $(cat "$work/keygen")"
age_public=$(kubectl -n outside exec -i storage -- age-keygen -y <<<"$age_key") || die "age-keygen -y"

# The bootstrap as the server gets it, except for the address of the certificate authority.
cp -R "$here" "$work/deploy"
sed -i 's|^    server: https://acme.*|    server: https://pebble.pebble:14000/dir\n    skipTLSVerify: true|' "$work/deploy/cluster/issuers.yaml"
bootstrap() { KUBECTL=kubectl "$work/deploy/bootstrap-cluster.sh" "$ip" ci@example.com "$@"; }
# What Art would enter for production, with two mistakes. The last two are secrets too.
hex() { openssl rand -hex "$1"; }
typed_endpoint=https://$(hex 16).r2.cloudflarestorage.com typed_id=$(hex 16) typed_key=$(hex 32)
typed_webhook=https://discord.com/api/webhooks/1234567890/$(hex 20)
typed="$typed_endpoint/
$typed_endpoint
backups
$typed_id
$typed_key
$age_key
$age_public
$typed_webhook"
both=("staging=$staging_host" "production=$production_host")

step "Bootstrap: staging alone, as the server has it today, then both"
bootstrap "${both[0]}" >"$work/bootstrap-1" 2>&1 </dev/null || { tail -40 "$work/bootstrap-1"; die "bootstrap of staging"; }
bootstrap "${both[@]}" >"$work/bootstrap-2" 2>&1 <<<"$typed" || { tail -40 "$work/bootstrap-2"; die "bootstrap of both"; }
for env in staging production; do
  sed -n "/^----- $env: copy/,/^----- END $env/{/^-----/!p}" "$work/bootstrap-2" >"$work/deployer-$env"
  chmod 600 "$work/deployer-$env"
done
entered=$(kubectl -n roomlock-production get secret backup discord -o jsonpath='{range .items[*]}{range .data.*}{@}{"\n"}{end}{end}' | while read -r value; do base64 -d <<<"$value"; echo; done)
# The storage and the Discord of this cluster take the place of the real ones.
storage_key() { kubectl -n roomlock-production patch secret backup --type=merge -p "{\"stringData\":{\"RCLONE_CONFIG_R2_SECRET_ACCESS_KEY\":\"$1\"}}" >/dev/null; }
kubectl -n roomlock-production patch secret backup --type=merge -p '{"stringData":{"RCLONE_CONFIG_R2_ENDPOINT":"http://storage.outside:9000","RCLONE_CONFIG_R2_ACCESS_KEY_ID":"right-id"}}' >/dev/null &&
  storage_key right-key &&
  kubectl -n roomlock-production patch secret discord --type=merge -p '{"stringData":{"webhook-url":"http://discord.outside:8080/hook"}}' >/dev/null || die "the Secrets backup and discord"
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

# Releases need version tags and GitHub's commit statuses: a copy of the repository and a
# fake `gh` have them.
export FAKE_GH=$work/github PATH=$here/fake-gh:$PATH
mkdir "$FAKE_GH"
releases=$work/repo
git clone -q --shared "$here/.." "$releases" && git -C "$releases" checkout -q --detach "$sha" && git -C "$releases" tag v0.1.0 "$sha" || die "copy the repository"
# release <sha> <state> [setting=value...]: deploy.sh as the release workflow runs it.
release() {
  (cd "$releases" && exec env "KUBECONFIG=$work/deployer-production" "GITHUB_RUN_ID=$(date +%s)" "${@:3}" "$here/deploy.sh" production "$1" "$2")
}

step "Deploy both, each with its own credential"
pids=()
KUBECONFIG=$work/deployer-staging "$here/deploy.sh" staging "$sha" >"$work/deploy-staging" 2>&1 &
pids+=($!)
release "$sha" "none none" >"$work/deploy-production" 2>&1 &
pids+=($!)
wait "${pids[0]}" || { tail -40 "$work/deploy-staging"; die "deploy of staging"; }
wait "${pids[1]}" || { tail -40 "$work/deploy-production"; die "deploy of production"; }
for env in staging production; do
  extra=""
  [ "$env" = staging ] || extra=statefulset/alertmanager
  for workload in $extra statefulset/redpanda statefulset/prometheus statefulset/tempo deploy/redis deploy/grafana; do
    kubectl -n "roomlock-$env" rollout status "$workload" --timeout=180s >/dev/null || die "$env: $workload isn't ready"
  done
done
# The checks count the backups, so none may start by itself. A deploy leaves this as it is.
kubectl -n roomlock-production patch cronjob backup --type=merge -p '{"spec":{"suspend":true}}' >/dev/null || die "the CronJob backup"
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
  # What Art entered is stored, without the mistakes, and wasn't shown. Nothing of it is
  # asked again: the run below has no input.
  [ "$(sort <<<"$entered")" = "$(printf '%s\n' "$typed_endpoint" backups "$typed_id" "$typed_key" "$age_public" "$typed_webhook" | sort)" ] ||
    { echo "the Secrets backup and discord don't have what was entered"; bad=1; }
  if grep -qF -e "$typed_id" -e "$typed_key" -e "$age_key" -e "$typed_webhook" "$work"/bootstrap-2; then echo "a secret that Art entered was shown"; bad=1; fi
  bootstrap "${both[@]}" >"$work/bootstrap-3" 2>&1 </dev/null || { tail -20 "$work/bootstrap-3"; return 1; }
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
  bootstrap "${both[@]}" >"$work/bootstrap-4" 2>&1 </dev/null || { tail -20 "$work/bootstrap-4"; return 1; }
  until_ok 30 theirs_refused || { echo "a second bootstrap didn't bring the rule back"; bad=1; }
  return $bad
}
check "017 R2: deploy needs the bootstrap" deploy_needs_bootstrap

# --- R3 -------------------------------------------------------------------------

# allowed <service:port> <environment>: section 6.2's table, who may connect to it. Nobody may to Grafana's,
# which is opened through the API server.
allowed() {
  case "$1" in
    api:8080) echo web ;;
    postgres:5432) echo api worker db ;;
    redis:6379) echo api ;;
    redpanda:9092) echo api worker ;;
    tempo:4318) echo web api worker ;;
    tempo:3200 | prometheus:9090) echo grafana ;;
    alertmanager:9093) [ "$2" = staging ] || echo prometheus ;; # staging has none
    api-metrics:9464 | worker-metrics:9464 | redpanda:9644) echo prometheus ;;
    web:3000 | grafana:3000) ;;
  esac
}
targets="web:3000 api:8080 postgres:5432 redis:6379 redpanda:9092 tempo:4318 tempo:3200 api-metrics:9464 worker-metrics:9464 redpanda:9644 prometheus:9090 grafana:3000 alertmanager:9093"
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
          [ "$env" = "$e" ] && [[ " $(allowed "$t" "$e") " = *" $source "* ]] && want=open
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

# --- R9, R11 and R12: releases ----------------------------------------------------

step "Two more versions, the second with a smoke test that fails"
# version <tag> <number>: a commit after the last one, whose manifests have that number.
version() {
  sed -i "s/^  progressDeadlineSeconds: .*/  progressDeadlineSeconds: $2/" "$releases/deploy/base/web.yaml"
  git -C "$releases" add -A &&
    git -C "$releases" -c user.name=test -c user.email=test@example.com commit -qm "$1" && git -C "$releases" tag "$1" && git -C "$releases" rev-parse HEAD
}
# images <sha>: this checkout's images as that version's, with its migrations and header.
images() {
  local reg=ghcr.io/artaro/roomlock
  docker tag "$reg-api:$sha" "$reg-api:$1" && docker tag "$reg-backup:$sha" "$reg-backup:$1" &&
    docker build -q -t "$reg-migrate:$1" -f "$releases/api/migrations.Dockerfile" "$releases/api" &&
    printf 'FROM %s\nUSER root\nRUN sed -i s/%s/%s/g .next/routes-manifest.json\nUSER node\n' "$reg-web:$sha" "$sha" "$1" | docker build -q -t "$reg-web:$1" - &&
    docker save "$reg-api:$1" "$reg-migrate:$1" "$reg-web:$1" "$reg-backup:$1" | docker exec -i "$name" ctr -n k8s.io images import - >/dev/null
}
echo "ALTER TABLE hotels ADD COLUMN release_test TEXT;" >"$releases/api/migrations/999999_release_test.up.sql"
second=$(version v0.2.0 241) && images "$second" >/dev/null || die "the second version"
printf '#!/bin/sh\nexit 1\n' >"$releases/deploy/verify.sh"
broken=$(version v0.3.0 242) && images "$broken" >/dev/null || die "the third version"

# What release-checks.sh would find now.
state_now() { (cd "$releases" && HOST=$production_host bash -c '. "$1" && production_state' - "$here/release-state.sh"); }
state_is() { [ "$(state_now)" = "$1" ] || { echo "the state is '$(state_now)', want '$1'"; bad=1; }; }
# serves <sha> <number>: the site has that version's images and manifests.
serves() {
  local got
  got=$(kubectl -n roomlock-production get deploy web -o jsonpath='{.spec.template.spec.containers[0].image} {.spec.progressDeadlineSeconds}')
  [ "$got" = "ghcr.io/artaro/roomlock-web:$1 $2" ] || { echo "web is $got, want $1 $2"; bad=1; }
  got=$(curl -fsS -o /dev/null -D - --max-time 10 "https://$production_host/" | tr -d '\r' | sed -n 's/^x-roomlock-commit: //Ip')
  [ "$got" = "$1" ] || { echo "the site serves $got, want $1"; bad=1; }
}
# Everything that a deploy could have changed, for "nothing changed".
objects() {
  kubectl -n roomlock-production get deploy,statefulset,cronjob,networkpolicy,ingress,service,configmap,job \
    -o jsonpath='{range .items[*]}{.kind}/{.metadata.name} {.metadata.generation}{"\n"}{end}' | grep -vE "^Job/(backup|prepull|schema)-"
}
jobs_of() { kubectl -n roomlock-production get job -o name | grep -c "/$1-"; }
# must_fail <text> <command...>: it fails and says why.
must_fail() {
  local out
  if out=$("${@:2}" 2>&1) || [[ "$out" != *"$1"* ]]; then
    echo "want a failure with '$1': $(tail -25 <<<"$out")"
    bad=1
  fi
}

# must_work <command...>: it succeeds; only a failure's output is shown.
must_work() {
  local out
  out=$("$@" 2>&1) || { echo "failed: ${*:1:2}: $(tail -25 <<<"$out")"; bad=1; }
}

# The names of the stored backups, which are the real CronJob's.
stored() { kubectl -n outside exec storage -- find /tmp/s3 -type f | sort; }
born() { kubectl -n roomlock-production get "$1" -o jsonpath='{range .items[*]}{.metadata.creationTimestamp} {.metadata.name}{"\n"}{end}' | grep " $2" | sort | tail -1 | cut -d' ' -f1; }

# The newest version's migration breaks off, and then someone releases the version in between:
# production/schema says that the database is newer, and it isn't.
failed_migration() {
  local bad=0 before
  production_sql "ALTER TABLE hotels ADD COLUMN release_test TEXT" >/dev/null || return 1 # as the migration does
  must_fail "the migration failed" release "$broken" "$sha $sha"
  serves "$sha" 240
  state_is "$sha $broken"
  before="$(stored) $(objects)"
  must_fail "a migration broke off" release "$second" "$sha $broken"
  # Repaired by hand, as the runbook says.
  production_sql "ALTER TABLE hotels DROP COLUMN release_test; UPDATE schema_migrations SET version = $newest, dirty = false" >/dev/null || return 1
  must_fail "needs 999999, but" release "$second" "$sha $broken"
  [ "$before" = "$(stored) $(objects)" ] || { echo "a refused version changed something"; diff <(echo "$before") <(echo "$(stored) $(objects)"); bad=1; }
  # The live version needs no migration, so it can still be released again.
  must_work release "$sha" "$sha $broken"
  serves "$sha" 240

  # The other way round: a newer schema that GitHub knows nothing about.
  echo '[]' >"$FAKE_GH/repos/artaro/roomlock/commits/$broken/statuses.json"
  production_sql "UPDATE schema_migrations SET version = 1000000" >/dev/null
  must_fail "GitHub doesn't know which version made it" release "$second" "$sha $sha"
  production_sql "UPDATE schema_migrations SET version = $newest" >/dev/null
  state_is "$sha $sha"
  return $bad
}

failed_release() {
  local bad=0 before seen newest
  newest=$(production_sql "SELECT version FROM schema_migrations")
  state_is "$sha $sha"
  before=$(objects)
  storage_key wrong-key
  must_fail "the backup failed" release "$second" "$sha $sha"
  storage_key right-key
  [ "$before" = "$(objects)" ] || { echo "a failed backup changed something"; diff <(echo "$before") <(objects); bad=1; }
  [ -z "$(stored)" ] || { echo "a failed backup was stored: $(stored)"; bad=1; }
  state_is "$sha $sha"

  # Data for the restore below, which every stored backup has: two visitors, one of them
  # in two experiments, their bookings, an experiment that runs, and someone signed in.
  production_sql "INSERT INTO users (email, password_hash) VALUES ('visitor@example.com', 'x');
    INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, expires_at, idempotency_key)
      SELECT id, 1, current_date + 9, current_date + 10, 1, 1, 'booked', now() + interval '1 minute', 'x' FROM users;
    INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation, idempotency_key, charge_ref, created_at, confirmed_at, visitor_id)
      SELECT user_id, id, 'confirmed', 'pm_card_visa', 1, false, 'x', 'x', now(), now(), 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa' FROM holds;
    INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps, planned_control, planned_treatment, started_at)
      VALUES ('one', 'x', 50, 1000, 100, 100, 100, now()), ('two', 'x', 50, 1000, 100, 100, 100, now());
    INSERT INTO experiment_exposures SELECT id, 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', 'control', now() FROM experiments;
    INSERT INTO experiment_exposures SELECT max(id), 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb', 'treatment', now() FROM experiments;
    INSERT INTO visitor_bookings VALUES (gen_random_uuid(), 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa', now());
    INSERT INTO sessions (token_hash, user_id, expires_at) SELECT sha256('x'), id, now() + interval '7 days' FROM users" >/dev/null || return 1

  failed_migration || bad=1
  must_work release "$second" "$sha $sha"
  serves "$second" 241
  state_is "$second $second"
  seen="$(born job backup-) $(born job migrate-) $(born replicaset web-)"
  [ "$(xargs -n1 <<<"$seen" | sort -c 2>&1)" = "" ] && [ "$(wc -w <<<"$seen")" = 3 ] || { echo "backup, migration and rollout started at $seen"; bad=1; }

  # 007's drills.
  must_fail "the migration failed" release --drill failing-migration
  serves "$second" 241
  must_fail "rolled back" release --drill missing-image ROLLOUT_SECONDS=30
  serves "$second" 241
  return $bad
}
check "017 R9: a failed release" failed_release

back_and_forward() {
  local bad=0 migrations backups before
  migrations=$(jobs_of migrate) backups=$(stored)
  must_work release "$sha" "$second $second"
  serves "$sha" 240
  state_is "$sha $second"
  [ "$migrations $backups" = "$(jobs_of migrate) $(stored)" ] || { echo "a rollback made a backup or a migration"; bad=1; }
  # A run whose checks were done before that rollback.
  before=$(objects)
  must_fail "production changed after the checks" release "$second" "$second $second"
  [ "$before" = "$(objects)" ] || { echo "a stopped deploy changed something"; bad=1; }
  must_work release "$second" "$sha $second"
  serves "$second" 241
  state_is "$second $second"
  return $bad
}
check "017 R11: back and forward" back_and_forward

# It runs after R11's, which needs a database that no newer version has migrated.
failed_smoke_test() {
  local bad=0
  must_fail "rolled back" release "$broken" "$second $second" SMOKE_TRIES=1
  serves "$second" 241
  state_is "$second $broken"
  return $bad
}
check "017 R9: a version that fails its own smoke test" failed_smoke_test

live_changed() {
  local bad=0 pid state before
  # The database has changed since the checks, although the same version is live.
  before=$(objects)
  must_fail "production changed after the checks" release "$sha" "$second $sha"
  must_fail "production changed after the checks" release "$sha" "$sha $second"
  [ "$before" = "$(objects)" ] || { echo "a stopped deploy changed something"; bad=1; }

  # GitHub's runner dies in the middle of a deploy. The next one must work.
  set -m
  release "$broken" "$second $broken" >"$work/killed" 2>&1 &
  pid=$!
  set +m
  until_ok 120 grep -q "^- migrated" "$work/killed" || { cat "$work/killed"; bad=1; }
  sleep 3
  kill -9 -- "-$pid"
  state=$(state_now)
  echo "after the kill: $state"
  must_work release "$second" "$state"
  serves "$second" 241
  return $bad
}
check "017 R12: live changed" live_changed

# --- R13 --------------------------------------------------------------------------

ended() { [[ "$(kubectl -n roomlock-production get job "$1" -o jsonpath='{.status.conditions[*].type}')" =~ Complete|Failed ]]; }
# backup_of <database> <name> [lines of shell]: a backup as the CronJob makes it, of another
# database of the same server, after those lines. Tried once, without the CronJob's retry.
backup_of() {
  local code=0
  kubectl -n roomlock-production create job "$2" --from=cronjob/backup --dry-run=client -o json |
    DB=$1 LINES="${3:-}" python3 -c '
import json, os, sys
job = json.load(sys.stdin)
job["spec"]["backoffLimit"] = 0
container = job["spec"]["template"]["spec"]["containers"][0]
container["command"] = ["bash", "-c", "DATABASE_URL=${DATABASE_URL/\\/roomlock\\?//%s?}\n%s\nexec backup" % (os.environ["DB"], os.environ["LINES"])]
json.dump(job, sys.stdout)' | kubectl -n roomlock-production apply -f - >/dev/null || return 2
  until_ok 120 ended "$2"
  kubectl -n roomlock-production wait --for=condition=Complete "job/$2" --timeout=1s >/dev/null 2>&1 || code=1
  kubectl -n roomlock-production logs "job/$2" 2>&1
  return $code
}
last_backup() { production_sql "SELECT last_success_at FROM job_runs WHERE job = 'backup'" "$1"; }

restorable_only() {
  local bad=0 name before out
  # A small database with what a backup looks at, and one mistake in each copy.
  production_sql "CREATE DATABASE good OWNER roomlock" postgres
  production_sql "SET ROLE roomlock; CREATE TABLE schema_migrations (version bigint, dirty bool); INSERT INTO schema_migrations VALUES (9, false);
    CREATE TABLE hotels (id int); INSERT INTO hotels SELECT generate_series(1, 20000);
    CREATE TABLE job_runs (job text, last_success_at timestamptz); INSERT INTO job_runs VALUES ('backup', '2001-01-01Z')" good
  for name in no_hotels dirty; do production_sql "CREATE DATABASE $name OWNER roomlock TEMPLATE good" postgres; done
  production_sql "DELETE FROM hotels" no_hotels
  production_sql "UPDATE schema_migrations SET dirty = true" dirty

  # not_stored <text> <database> <name> [lines]: it fails with that text, stores and records nothing.
  not_stored() {
    before=$(stored)
    if out=$(backup_of "${@:2}") || [[ "$out" != *"$1"* ]]; then echo "$3: want a failure with '$1': $out"; bad=1; fi
    [ "$(stored)" = "$before" ] || { echo "$3 was stored"; bad=1; }
    [[ "$(last_backup "$2")" = 2001-* ]] || { echo "$3 counts as a good backup"; bad=1; }
  }
  not_stored "'9 f f'" no_hotels check-no-hotels
  not_stored "'9 t t'" dirty check-dirty
  not_stored "pg_restore: error" good check-cut 'pg_dump() { command pg_dump "$@" && f=/work/db.dump && head -c $(($(stat -c %s $f) * 4 / 10)) $f >$f.cut && mv $f.cut $f; }; export -f pg_dump'
  storage_key wrong-key
  not_stored Forbidden good check-refused
  storage_key right-key

  before=$(stored)
  out=$(backup_of good check-good) || { echo "a good database: $out"; bad=1; }
  name=$(comm -13 <(echo "$before") <(stored))
  [[ "$name" =~ ^/tmp/s3/backups/production/20[0-9-]{8}T[0-9]{2}-[0-9]{2}-[0-9]{2}Z\.dump\.age$ ]] || { echo "stored as '$name'"; return 1; }
  [[ "$(last_backup good)" != 2001-* ]] || { echo "the good backup isn't recorded"; bad=1; }
  # Only the private key opens it.
  kubectl -n outside exec -i storage -- sh -c "head -c 21 $name; echo; age -d -i - $name | pg_restore -l | grep -c 'TABLE DATA'" <<<"$age_key" >"$work/opened"
  [ "$(cat "$work/opened")" = "age-encryption.org/v1"$'\n'3 ] || { echo "the stored file has: $(cat "$work/opened")"; bad=1; }
  kubectl -n outside exec storage -- rm "$name" # the restores below take the newest
  for name in good no_hotels dirty; do production_sql "DROP DATABASE $name WITH (FORCE)" postgres; done
  return $bad
}
check "017 R13: restorable only" restorable_only

# --- R14 --------------------------------------------------------------------------

# This storage has no lock, so the check for the real bucket must fail here.
unlocked_noticed() {
  local out
  mkdir -p "$work/bin"
  printf '#!/bin/sh\nexec "$@"\n' >"$work/bin/k3s" # `k3s kubectl`, as on the server
  chmod +x "$work/bin/k3s"
  if out=$(PATH=$work/bin:$PATH "$here/verify.sh" production bucket 2>&1); then echo "it passed: $out"; return 1; fi
  [[ "$out" = *"could be changed"*"could be deleted"* ]] || { echo "$out"; return 1; }
  kubectl -n roomlock-production delete pod bucket-check >/dev/null
}
check "017 R14: an unlocked bucket is noticed" unlocked_noticed

# --- R15 --------------------------------------------------------------------------

restore() { KUBECTL=kubectl "$here/restore-cluster.sh" "$@" <<<"$age_key"; }
databases() { production_sql "SELECT datname FROM pg_database WHERE datname LIKE 'roomlock%' ORDER BY 1" postgres | xargs; }
# What a restore must not change before it has the whole backup.
live_data() { production_sql "SELECT md5(string_agg(u::text, ',' ORDER BY id)) FROM users u" "${1:-roomlock}"; production_sql "SELECT count(*) FROM pg_stat_user_tables" "${1:-roomlock}"; }
site_answers() { while :; do curl -s -o /dev/null -w "$(date +%s) %{http_code}\n" --max-time 5 "https://$production_host/login"; sleep 0.3; done; }

restore_works() {
  local bad=0 half oldest newest_backup before out pid old days name
  # The first one was made just before the migration that failed, and can't be migrated.
  half=$(stored | sed -n 1p | sed 's|.*/||; s|\.dump\.age$||')
  oldest=$(stored | sed -n 2p | sed 's|.*/||; s|\.dump\.age$||')
  newest_backup=$(stored | tail -1 | sed 's|.*/||; s|\.dump\.age$||')
  [ "$oldest" != "$newest_backup" ] || { echo "want two backups"; return 1; }
  production_sql "INSERT INTO users (email, password_hash) VALUES ('after@example.com', 'x')" >/dev/null
  before="$(live_data) $(databases)"

  # What can't be restored touches nothing, and the site answers all the time.
  site_answers >"$work/during" &
  pid=$!
  must_fail "there is no backup '2001-01-01T00-00-00Z'" restore replace 2001-01-01T00-00-00Z
  must_fail "the key doesn't open this backup" env KUBECTL=kubectl "$here/restore-cluster.sh" replace "$oldest" <<<"$(kubectl -n outside exec storage -- age-keygen 2>/dev/null | tail -1)"
  kubectl -n outside exec storage -- sh -c "cd /tmp/s3/backups/production && head -c 100000 $oldest.dump.age >2001-01-02T00-00-00Z.dump.age"
  must_fail "the file is damaged" restore replace 2001-01-02T00-00-00Z
  kubectl -n outside exec storage -- rm /tmp/s3/backups/production/2001-01-02T00-00-00Z.dump.age
  must_fail "The live database wasn't touched" restore replace "$half"
  out=$(restore check "$oldest") || { echo "--check failed: $out"; bad=1; }
  [[ "$out" = *"restored copy: hotels 500, users 1, bookings 1, newest booking 20"*"Nothing changed"* ]] || { echo "--check says: $out"; bad=1; }
  out=$(restore check) || bad=1
  grep -qx "$newest_backup" <<<"$out" || { echo "without a name it doesn't take $newest_backup: $out"; bad=1; }
  [ "$(restore list | sed '1,/Look for/d')" = "$(stored | sed 's|.*/||; s|\.dump\.age$||')" ] || { echo "the list isn't what is stored"; bad=1; }
  kill "$pid"
  wait "$pid" 2>/dev/null
  [ "$(grep -c ' 200$' "$work/during")" -gt 50 ] && ! grep -v ' 200$' "$work/during" || { echo "the site didn't answer all the time"; bad=1; }
  [ "$before" = "$(live_data) $(databases)" ] || { echo "the live database changed: $before, now $(live_data) $(databases)"; bad=1; }
  [ "$bad" = 0 ] || return 1

  # The real one. The backup is from before a migration, a withdrawal and another account.
  site_answers >"$work/during" &
  pid=$!
  restore replace "$oldest" >"$work/restore" 2>&1 || { cat "$work/restore"; bad=1; }
  kill "$pid"
  wait "$pid" 2>/dev/null
  echo "the site didn't answer for $(grep -vc ' 200$' "$work/during") tries"
  old=$(databases | tr ' ' '\n' | grep '^roomlock_before_')
  [[ "$(databases)" =~ ^roomlock\ roomlock_before_[0-9]{8}t[0-9]{6}z$ ]] || { echo "databases: $(databases)"; bad=1; }
  [ "$before" = "$(live_data "$old") roomlock" ] || { echo "the old database isn't what it was"; bad=1; }
  [ "$(production_sql "SELECT string_agg(email, ' ') FROM users")" = visitor@example.com ] || { echo "the site doesn't have the backup's accounts"; bad=1; }
  [ "$(production_sql "SELECT version FROM schema_migrations")" = 999999 ] && production_sql "SELECT release_test FROM hotels LIMIT 1" >/dev/null || { echo "the backup wasn't migrated"; bad=1; }
  # The withdrawn ID is nowhere, its records are, and one visitor is still one.
  out=$(production_sql "SELECT concat_ws(' ', (SELECT count(*) FROM experiment_exposures), (SELECT count(DISTINCT substr(visitor_id::text, 1)) FROM experiment_exposures),
    (SELECT count(*) FROM visitor_bookings b JOIN experiment_exposures e USING (visitor_id)), (SELECT count(*) FROM bookings WHERE visitor_id IS NULL),
    (SELECT count(*) FROM experiment_exposures WHERE substr(visitor_id::text, 15, 1) <> '8'), (SELECT count(*) FROM experiments WHERE stopped_at IS NULL), (SELECT count(*) FROM sessions))")
  [ "$out" = "3 2 2 1 0 0 0" ] || { echo "exposures, visitors, their bookings, bookings without an ID, visitors' own IDs, running experiments, sessions: $out"; bad=1; }
  [ "$(production_sql "SELECT count(*) FROM job_runs WHERE last_success_at > now() - interval '10 minutes'")" = 2 ] || { echo "the jobs look stale"; bad=1; }
  [ "$(kubectl -n roomlock-production get cronjob -o jsonpath='{.items[*].spec.suspend}')" = "false false" ] || { echo "a job is still paused"; bad=1; }
  [ -z "$(kubectl -n roomlock-production get pod restore --ignore-not-found -o jsonpath='{.metadata.deletionTimestamp}{.metadata.name}' | grep -x restore)" ] || { echo "the pod with the decrypted copy is still there"; bad=1; }
  if grep -qF "$age_key" "$work/restore"; then echo "the private key was shown"; bad=1; fi

  # /daily keeps the replaced databases for 7 days. Two more, from 6 and from 8 days ago.
  for days in 6 8; do production_sql "CREATE DATABASE roomlock_before_$(date -u -d "-$days days" +%Y%m%dt%H%M%Sz) OWNER roomlock" postgres; done
  kubectl -n roomlock-production create job check-daily-drops --from=cronjob/daily >/dev/null
  kubectl -n roomlock-production wait --for=condition=Complete job/check-daily-drops --timeout=100s >/dev/null || { kubectl -n roomlock-production logs job/check-daily-drops; bad=1; }
  name=$(production_sql "SELECT string_agg(datname, ' ' ORDER BY datname) FROM pg_database WHERE datname LIKE 'roomlock_before%'" postgres)
  [[ "$name" =~ ^roomlock_before_$(date -u -d "-6 days" +%Y%m%d)t[0-9]+z\ $old$ ]] || { echo "after /daily there are: $name"; bad=1; }

  # A second restore keeps both old databases.
  out=$(restore replace) || { echo "$out"; bad=1; }
  [ "$(databases | tr ' ' '\n' | grep -c "^roomlock_before_")" = 3 ] || { echo "after a second restore: $(databases)"; bad=1; }
  return $bad
}
check "017 R15: restore" restore_works

# --- R16 --------------------------------------------------------------------------

messages() { kubectl -n outside logs discord; }
# message_after <time> <text>: Discord got it after that time.
message_after() { messages | awk -v t="$1" '$1 >= t' | grep -F -- "$2"; }

alerts_on_discord() {
  local bad=0 start
  # The daily sign of life came with the first deploy, once.
  [ "$(messages | grep -c 'Alerting works')" = 1 ] || { echo "'Alerting works' came $(messages | grep -c 'Alerting works') times"; bad=1; }
  # An alert of the other environment's pod, and then a real one of production's.
  kubectl -n roomlock-production exec alertmanager-0 -- amtool alert add MemoryNearLimit namespace=roomlock-staging pod=api-1 --alertmanager.url=http://localhost:9093 || bad=1
  # One that began long ago and ends now: its last message has the time of the end.
  kubectl -n roomlock-production exec alertmanager-0 -- amtool alert add TestAlert --alertmanager.url=http://localhost:9093 \
    --start=2001-01-01T03:17:00Z --end="$(date -u -d '+30 seconds' +%Y-%m-%dT%H:%M:%SZ)" || bad=1
  production_sql "UPDATE job_runs SET last_success_at = now() - interval '2 hours 1 second' WHERE job = 'backup'"
  start=$(date +%s)
  until_ok 120 message_after "$start" "🔴 BackupStale" || { echo "no message within 2 minutes that the alert fires"; bad=1; }
  production_sql "UPDATE job_runs SET last_success_at = now() WHERE job = 'backup'"
  start=$(date +%s)
  until_ok 120 message_after "$start" "🟢 BackupStale is over" || { echo "no message within 2 minutes that the alert has ended"; bad=1; }
  until_ok 60 message_after 0 "🟢 TestAlert is over" || { echo "no message that the test alert has ended"; bad=1; }
  message_after 0 "🔴 TestAlert" | grep -F "Since 2001-01-01 03:17 UTC" >/dev/null || { echo "a new alert doesn't say when it began"; bad=1; }
  message_after 0 "🟢 TestAlert is over" | grep -F "Over since $(date -u +%Y-%m-%d)" >/dev/null || { echo "an alert that is over doesn't say when it ended"; bad=1; }
  if messages | grep -E "staging|MemoryNearLimit"; then echo "Art was told about staging"; bad=1; fi
  messages
  return $bad
}
check "017 R16: Discord" alerts_on_discord

step "Done"
echo "$failed check(s) failed"
exit "$failed"
