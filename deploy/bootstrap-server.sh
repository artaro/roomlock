#!/usr/bin/env bash
# Runs ON the staging server as root, started by bootstrap.sh (spec 007 R22).
# Every step checks before it changes anything, so a second run changes nothing.
set -euo pipefail

host=$1 email=$2
dir=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=versions.env
. "$dir/versions.env"
ns=roomlock-staging
kubectl() { k3s kubectl "$@"; }
log() { printf '\n== %s\n' "$*"; }

log "1. SSH: password login must be off"
if sshd -T 2>/dev/null | grep -qi '^passwordauthentication yes'; then
  echo "SSH password login is on. Turn it off (PasswordAuthentication no) and run again." >&2
  exit 1
fi

log "1. Firewall on the server (Oracle images reject everything but SSH)"
# Oracle's Ubuntu images end INPUT and FORWARD with REJECT rules. Open 80, 443
# and 6443, let pod and service traffic through, and keep the rest closed.
changed=0
for rule in \
  "INPUT -p tcp --dport 80 -j ACCEPT" \
  "INPUT -p tcp --dport 443 -j ACCEPT" \
  "INPUT -p tcp --dport 6443 -j ACCEPT" \
  "INPUT -s 10.42.0.0/16 -j ACCEPT" \
  "INPUT -s 10.43.0.0/16 -j ACCEPT"; do
  # shellcheck disable=SC2086
  if ! iptables -C $rule 2>/dev/null; then iptables -I $rule; changed=1; fi
done
if iptables -C FORWARD -j REJECT --reject-with icmp-host-prohibited 2>/dev/null; then
  iptables -D FORWARD -j REJECT --reject-with icmp-host-prohibited
  changed=1
fi
if [ "$changed" = 1 ]; then
  if command -v netfilter-persistent >/dev/null; then netfilter-persistent save; fi
  echo "firewall rules updated"
else
  echo "firewall already set"
fi

log "1. Automatic security updates"
if ! dpkg -s unattended-upgrades >/dev/null 2>&1; then
  apt-get update -q && apt-get install -yq unattended-upgrades
fi
echo 'APT::Periodic::Unattended-Upgrade "1";' > /etc/apt/apt.conf.d/51roomlock-unattended

log "1. k3s $K3S_VERSION"
ip=$(curl -fsS -4 https://ifconfig.me || hostname -I | awk '{print $1}')
if command -v k3s >/dev/null && k3s --version | grep -qF "$K3S_VERSION"; then
  echo "k3s $K3S_VERSION already installed"
else
  curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="$K3S_VERSION" sh -s - server \
    --secrets-encryption --tls-san "$ip" --write-kubeconfig-mode 600
fi
for _ in $(seq 60); do kubectl get nodes >/dev/null 2>&1 && break; sleep 2; done
kubectl wait --for=condition=Ready node --all --timeout=180s

log "2. cert-manager $CERT_MANAGER_VERSION"
current=$(kubectl -n cert-manager get deploy cert-manager -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)
if [[ "$current" == *":$CERT_MANAGER_VERSION" ]]; then
  echo "cert-manager $CERT_MANAGER_VERSION already installed"
else
  kubectl apply -f "https://github.com/cert-manager/cert-manager/releases/download/$CERT_MANAGER_VERSION/cert-manager.yaml"
fi
kubectl -n cert-manager wait --for=condition=Available deploy --all --timeout=300s

log "3. Namespace, deployer, certificate issuers"
kubectl kustomize "$dir/cluster" | sed "s/ACME_EMAIL/$email/g" | kubectl apply -f -

log "4. Postgres password (created once, never leaves the server)"
if kubectl -n "$ns" get secret postgres >/dev/null 2>&1; then
  echo "secret postgres already exists"
else
  pw=$(openssl rand -hex 32)
  kubectl -n "$ns" create secret generic postgres \
    --from-literal=password="$pw" \
    --from-literal=database-url="postgres://roomlock:$pw@postgres:5432/roomlock?sslmode=disable"
  unset pw
fi

log "5. Prove a certificate can be issued for $host (Let's Encrypt staging authority)"
if kubectl -n "$ns" get certificate web-tls -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null | grep -q True; then
  echo "the real certificate already exists and is ready"
else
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
    echo "Test certificate failed: check that $host points at $ip and ports 80/443 are open (runbook)." >&2
    exit 1
  fi
  kubectl -n "$ns" delete certificate bootstrap-test
  kubectl -n "$ns" delete secret bootstrap-test-tls --ignore-not-found
  echo "test certificate issued and removed"
fi

log "6. Deploy credential for GitHub (Environment 'staging', secret STAGING_KUBECONFIG)"
for _ in $(seq 30); do
  token=$(kubectl -n "$ns" get secret deployer-token -o jsonpath='{.data.token}' 2>/dev/null | base64 -d || true)
  [ -n "$token" ] && break
  sleep 1
done
ca=$(kubectl -n "$ns" get secret deployer-token -o jsonpath='{.data.ca\.crt}')
cat <<EOF
----- copy from the next line to the END line -----
apiVersion: v1
kind: Config
clusters:
  - name: roomlock-staging
    cluster:
      server: https://$ip:6443
      certificate-authority-data: $ca
users:
  - name: deployer
    user:
      token: $token
contexts:
  - name: roomlock-staging
    context:
      cluster: roomlock-staging
      user: deployer
      namespace: $ns
current-context: roomlock-staging
----- END -----
EOF
