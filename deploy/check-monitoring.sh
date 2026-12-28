#!/usr/bin/env bash
# Checks deploy/base/monitoring without a cluster (spec 014 R17, R18, R23), in CI and by
# `make check-monitoring`. The tools run in docker-compose.yml's own containers, so their
# versions and the mounted files are the ones that `make up-monitoring` uses.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 1
failed=0

# check "<id: title>" <command...>: runs the command, prints PASS or FAIL.
check() {
  local name=$1
  shift
  local out
  if out=$("$@" 2>&1); then
    printf 'PASS  %s\n' "$name"
  else
    printf 'FAIL  %s\n%s\n' "$name" "$(printf '%s' "$out" | tail -15 | sed 's/^/      /')"
    failed=$((failed + 1))
  fi
}

promtool() { docker compose run --rm --no-deps -T --entrypoint promtool prometheus "$@"; }

rules_fire() { promtool test rules /etc/prometheus/rules-test.yaml; }

configuration_valid() {
  local usual all added
  usual=$(docker compose config --services | sort) || return 1
  all=$(docker compose --profile monitoring config --services | sort) || return 1
  added=$(comm -13 <(echo "$usual") <(echo "$all") | paste -sd' ' -)
  echo "the monitoring profile adds: $added"
  [ "$added" = "grafana prometheus tempo" ] || return 1
  promtool check config /etc/prometheus/prometheus.yaml || return 1
  # Staging's own scrape jobs. Syntax only: the service account's files exist only in a pod.
  promtool check config --syntax-only /etc/prometheus/prometheus-cluster.yaml || return 1
  docker compose run --rm --no-deps -T tempo -config.file=/etc/tempo/tempo.yaml -config.verify=true
}

check "014 R18: alert rules fire when they should" rules_fire
check "014 R23: monitoring configuration is valid" configuration_valid
echo "$failed check(s) failed"
exit "$failed"
