#!/usr/bin/env bash
# One-time setup of the staging server (spec 007 R22, section 6.7). Safe to run again.
#
#   deploy/bootstrap.sh ubuntu@<server ip> staging.<domain> <acme email>
#
# Runs from your computer: copies deploy/ to the server over SSH and runs
# bootstrap-server.sh there with sudo. Prints the deploy credential at the end,
# for the `staging` Environment's STAGING_KUBECONFIG secret.
set -euo pipefail

if [ $# -ne 3 ]; then
  echo "usage: $0 <ssh-target> <staging host> <acme email>" >&2
  exit 2
fi
target=$1 host=$2 email=$3
here=$(cd "$(dirname "$0")" && pwd)

case "$host" in *.*) ;; *) echo "host must be a full domain name, got '$host'" >&2; exit 2 ;; esac
case "$email" in *@*.*) ;; *) echo "email looks wrong: '$email'" >&2; exit 2 ;; esac

remote_dir=/tmp/roomlock-deploy
ssh "$target" "rm -rf $remote_dir && mkdir -p $remote_dir"
tar -C "$here" -cf - cluster versions.env bootstrap-server.sh | ssh "$target" "tar -C $remote_dir --warning=no-unknown-keyword -xf -" # macOS tar adds xattr headers GNU tar does not know
ssh -t "$target" "sudo bash $remote_dir/bootstrap-server.sh '$host' '$email'"
