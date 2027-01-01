#!/usr/bin/env bash
# Replaces production's database with a backup (spec 017 R15, section 6.4). Runs on your
# computer and works on the server over SSH. docs/runbooks/production.md, section 4.
#
#   deploy/restore.sh --list ubuntu@<server ip>             the backups there are
#   deploy/restore.sh --check ubuntu@<server ip> [name]     restore a copy, count, drop it
#   deploy/restore.sh ubuntu@<server ip> [name]             replace the database
#
# Without a name it takes the newest backup. It asks for the private key that opens the
# backups, or reads it from a pipe, and only passes it on through another pipe: the key is
# never in a file or in a command's arguments. Running it again after a failure is safe.
set -euo pipefail

usage() { echo "usage: $0 [--list | --check] <ssh-target> [backup name]" >&2; exit 2; }
mode=replace
case "${1:-}" in
  --list | --check) mode=${1#--}; shift ;;
  -*) usage ;;
esac
[ $# -ge 1 ] && [ $# -le 2 ] || usage
target=$1 name=${2:-}
# It becomes a part of the command on the server.
[[ "$name" =~ ^([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}Z)?$ ]] ||
  { echo "a backup's name looks like 2026-12-30T02-07-13Z; $0 --list shows them" >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)

key=""
if [ "$mode" != list ]; then
  if [ -t 0 ]; then
    read -rsp "Private key (AGE-SECRET-KEY-...), not shown: " key
    echo
  else
    key=$(grep -m 1 '^AGE-SECRET-KEY-' || true) # age's key file has comments too
  fi
  [[ "$key" =~ ^AGE-SECRET-KEY-(PQ-)?1[0-9A-Z]+$ ]] || { echo "that isn't an age private key; nothing changed" >&2; exit 1; }
fi

remote_dir=/tmp/roomlock-restore
ssh "$target" "rm -rf $remote_dir && mkdir -p $remote_dir" </dev/null
tar -C "$here" -cf - restore-cluster.sh verify.sh overlays/production/production.env |
  ssh "$target" "tar -C $remote_dir --warning=no-unknown-keyword -xf -" # macOS tar adds xattr headers GNU tar does not know
printf '%s\n' "$key" | ssh "$target" "sudo bash $remote_dir/restore-cluster.sh $mode $name"
