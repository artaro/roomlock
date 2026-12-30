#!/usr/bin/env bash
# The request loop for spec 007 R8: every 500 ms, GET / and one search page on the
# environment's host, until stopped with SIGTERM. A failure is a connection error, a
# 5 s timeout, a status other than 200, or a search page with no /hotels/<id> link.
#
#   probe.sh <environment> <out file>     writes "requests=N failures=M" there when stopped
#
# HOST defaults to the one in the environment's overlay.
set -uo pipefail

here=$(cd "$(dirname "$0")" && pwd)
ENV=${1:?usage: probe.sh <environment> <out file>}
out=${2:?usage: probe.sh <environment> <out file>}
HOST=${HOST:-$(sed -n 's/^HOST=//p' "$here/overlays/$ENV/$ENV.env")}
search="https://$HOST/search?city=Bangkok&checkIn=$(date -u -d '+7 day' +%F)&checkOut=$(date -u -d '+9 day' +%F)&guests=2"

requests=0 failures=0
finish() {
  echo "requests=$requests failures=$failures" >"$out"
  exit 0
}
trap finish TERM INT

fail() {
  failures=$((failures + 1))
  echo "probe: $(date -u +%T) $1" >&2
}

while :; do
  requests=$((requests + 1))
  code=$(curl -sS -o /dev/null --max-time 5 -w '%{http_code}' "https://$HOST/" 2>/dev/null) || code=000
  [ "$code" = 200 ] || fail "/ answered $code"

  requests=$((requests + 1))
  body=$(curl -sS --max-time 5 -w '\n%{http_code}' "$search" 2>/dev/null) || body=$'\n000'
  code=${body##*$'\n'}
  if [ "$code" != 200 ]; then
    fail "search answered $code"
  elif ! grep -q 'href="/hotels/[0-9]' <<<"$body"; then
    fail "search page has no /hotels/<id> link"
  fi

  # `sleep & wait` lets the TERM trap run at once instead of after the sleep.
  sleep 0.5 &
  wait $!
done
