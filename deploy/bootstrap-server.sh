#!/usr/bin/env bash
# Runs ON the server as root, started by bootstrap.sh (spec 007 R22, spec 017 R2):
#
#   bootstrap-server.sh <acme email> <environment>=<host>...
#
# Every step checks before it changes anything, so a second run changes nothing.
set -euo pipefail

email=$1
shift
dir=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=versions.env
. "$dir/versions.env"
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

"$dir/bootstrap-cluster.sh" "$ip" "$email" "$@"
