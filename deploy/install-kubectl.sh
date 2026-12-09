#!/usr/bin/env bash
# Installs kubectl at the k3s server's Kubernetes version (deploy/versions.env)
# into $1 and checks its published SHA-256. Used by the deploy jobs.
set -euo pipefail
dir=${1:?usage: install-kubectl.sh <bin dir>}
here=$(cd "$(dirname "$0")" && pwd)
version=$(sed -n 's/^K3S_VERSION=\(v[0-9.]*\)+k3s.*/\1/p' "$here/versions.env")
[ -n "$version" ] || { echo "no K3S_VERSION in versions.env" >&2; exit 1; }
case "$(uname -m)" in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; *) echo "unsupported $(uname -m)" >&2; exit 1 ;; esac
url=https://dl.k8s.io/release/$version/bin/linux/$arch/kubectl
mkdir -p "$dir"
curl -fsSL --retry 3 -o "$dir/kubectl" "$url"
echo "$(curl -fsSL --retry 3 "$url.sha256")  $dir/kubectl" | sha256sum -c -
chmod +x "$dir/kubectl"
"$dir/kubectl" version --client
