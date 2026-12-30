#!/usr/bin/env bash
# The part of the bootstrap that only needs a cluster (spec 017 R2), run by
# bootstrap-server.sh on the server and by test-cluster.sh on a throwaway one:
#
#   bootstrap-cluster.sh <server address> <acme email> <environment>=<host>...
#
# KUBECTL is the command to use, `k3s kubectl` by default. Every step checks before it
# changes anything, so a second run changes nothing. Generated passwords are never shown.
set -euo pipefail

address=$1 email=$2
shift 2
dir=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=versions.env
. "$dir/versions.env"
read -ra kubectl_command <<<"${KUBECTL:-k3s kubectl}"
kubectl() { command "${kubectl_command[@]}" "$@"; }
log() { printf '\n== %s\n' "$*"; }

for pair in "$@"; do
  case "$pair" in
    staging=*.* | production=*.*) ;;
    *) echo "expected staging=<host> or production=<host>, got '$pair'" >&2; exit 2 ;;
  esac
done
[ $# -gt 0 ] || { echo "usage: $0 <server address> <acme email> <environment>=<host>..." >&2; exit 2; }

log "2. cert-manager $CERT_MANAGER_VERSION"
current=$(kubectl -n cert-manager get deploy cert-manager -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)
if [[ "$current" == *":$CERT_MANAGER_VERSION" ]]; then
  echo "cert-manager $CERT_MANAGER_VERSION already installed"
else
  kubectl apply -f "https://github.com/cert-manager/cert-manager/releases/download/$CERT_MANAGER_VERSION/cert-manager.yaml"
fi
kubectl -n cert-manager wait --for=condition=Available deploy --all --timeout=300s

log "3. Namespaces, deployers"
for pair in "$@"; do
  # The host is on the namespace before the policy below needs it.
  kubectl kustomize "$dir/environment" | sed "s/NAMESPACE/roomlock-${pair%%=*}/g; s/HOST/${pair#*=}/g" | kubectl apply -f -
done

log "3. Certificate issuers, own-host policy, priorities"
kubectl kustomize "$dir/cluster" | sed "s/ACME_EMAIL/$email/g" | kubectl apply -f -

# create_secret <namespace> <name> <key=value line>...: the values go through a pipe, so
# they never show up in a process's arguments.
create_secret() {
  local ns=$1 name=$2
  shift 2
  {
    printf 'apiVersion: v1\nkind: Secret\nmetadata:\n  name: %s\n  namespace: %s\nstringData:\n' "$name" "$ns"
    printf '  %s\n' "$@"
  } | kubectl create -f -
}

log "4. Postgres passwords (created once, never leave the server)"
for pair in "$@"; do
  ns=roomlock-${pair%%=*}
  if kubectl -n "$ns" get secret postgres >/dev/null 2>&1; then
    echo "$ns: secret postgres already exists"
  else
    pw=$(openssl rand -hex 32)
    create_secret "$ns" postgres "password: \"$pw\"" "database-url: \"postgres://roomlock:$pw@postgres:5432/roomlock?sslmode=disable\""
    unset pw
  fi
  # Only production has a superuser of its own (spec 017 R4).
  if [ "$ns" = roomlock-production ]; then
    if kubectl -n "$ns" get secret postgres-superuser >/dev/null 2>&1; then
      echo "$ns: secret postgres-superuser already exists"
    else
      create_secret "$ns" postgres-superuser "password: \"$(openssl rand -hex 32)\""
    fi
  fi
done

for pair in "$@"; do
  ns=roomlock-${pair%%=*} host=${pair#*=}
  log "5. Prove a certificate can be issued for $host (Let's Encrypt staging authority)"
  if kubectl -n "$ns" get certificate web-tls -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null | grep -q True; then
    echo "the real certificate already exists and is ready"
    continue
  fi
  kubectl apply -f - <<EOF
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: bootstrap-test
  namespace: $ns
spec:
  secretName: bootstrap-test-tls
  dnsNames: [$host]
  issuerRef:
    kind: ClusterIssuer
    name: letsencrypt-staging
EOF
  if ! kubectl -n "$ns" wait --for=condition=Ready certificate/bootstrap-test --timeout=300s; then
    kubectl -n "$ns" describe certificate bootstrap-test | tail -20
    echo "Test certificate failed: check that $host points at $address and ports 80/443 are open (runbook)." >&2
    exit 1
  fi
  kubectl -n "$ns" delete certificate bootstrap-test
  kubectl -n "$ns" delete secret bootstrap-test-tls --ignore-not-found
  echo "test certificate issued and removed"
done

for pair in "$@"; do
  env=${pair%%=*}
  ns=roomlock-$env
  log "6. Deploy credential for GitHub (Environment '$env', secret ${env^^}_KUBECONFIG)"
  token=""
  for _ in $(seq 30); do
    token=$(kubectl -n "$ns" get secret deployer-token -o jsonpath='{.data.token}' 2>/dev/null | base64 -d || true)
    [ -n "$token" ] && break
    sleep 1
  done
  [ -n "$token" ] || { echo "the deployer's token was not created within 30 seconds; run this again" >&2; exit 1; }
  ca=$(kubectl -n "$ns" get secret deployer-token -o jsonpath='{.data.ca\.crt}')
  cat <<EOF
----- $env: copy from the next line to the END line -----
apiVersion: v1
kind: Config
clusters:
  - name: $ns
    cluster:
      server: https://$address:6443
      certificate-authority-data: $ca
users:
  - name: deployer
    user:
      token: $token
contexts:
  - name: $ns
    context:
      cluster: $ns
      user: deployer
      namespace: $ns
current-context: $ns
----- END $env -----
EOF
done
