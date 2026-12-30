#!/usr/bin/env bash
# One-time setup of the server for one environment or both (spec 007 R22, spec 017 R2).
# Safe to run again.
#
#   deploy/bootstrap.sh staging|production|both ubuntu@<server ip> <acme email>
#
# Runs from your computer: copies deploy/ to the server over SSH and runs
# bootstrap-server.sh there with sudo. Each environment's host comes from its overlay.
# Prints the deploy credentials at the end, for GitHub's Environments: the secret
# STAGING_KUBECONFIG in `staging`, PRODUCTION_KUBECONFIG in `production`.
set -euo pipefail

usage() { echo "usage: $0 staging|production|both <ssh-target> <acme email>" >&2; exit 2; }
[ $# -eq 3 ] || usage
target=$2 email=$3
here=$(cd "$(dirname "$0")" && pwd)

case "$1" in
  staging | production) environments=$1 ;;
  both) environments="staging production" ;;
  *) usage ;;
esac
case "$email" in *@*.*) ;; *) echo "email looks wrong: '$email'" >&2; exit 2 ;; esac
pairs=""
for env in $environments; do
  pairs="$pairs '$env=$(sed -n 's/^HOST=//p' "$here/overlays/$env/$env.env")'"
done

remote_dir=/tmp/roomlock-deploy
ssh "$target" "rm -rf $remote_dir && mkdir -p $remote_dir"
tar -C "$here" -cf - cluster environment versions.env bootstrap-server.sh bootstrap-cluster.sh | ssh "$target" "tar -C $remote_dir --warning=no-unknown-keyword -xf -" # macOS tar adds xattr headers GNU tar does not know
ssh -t "$target" "sudo bash $remote_dir/bootstrap-server.sh '$email' $pairs"
