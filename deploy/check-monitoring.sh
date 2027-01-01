#!/usr/bin/env bash
# Checks deploy/base/monitoring, and what production adds to it, without a cluster (spec 014
# R17, R18, R23 and 017 R16), in CI and by `make check-monitoring`. The tools run in
# docker-compose.yml's own containers, so their versions and the mounted files are the ones
# that `make up-monitoring` uses. Alertmanager isn't there; its version is the overlay's.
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

# --- production's alerts (spec 017 R16) -------------------------------------------

production=$PWD/deploy/overlays/production/monitoring

# Prometheus with production's files where the cluster has them.
production_promtool() {
  docker compose run --rm --no-deps -T --entrypoint promtool \
    -v "$production/rules-production.yaml:/etc/prometheus-cluster/rules-production.yaml:ro" \
    -v "$production/alertmanagers.yaml:/etc/prometheus-cluster/alertmanagers.yaml:ro" \
    -v "$PWD/deploy:/deploy:ro" prometheus "$@"
}
amtool() {
  docker run --rm -v "$production:/etc/alertmanager:ro" --entrypoint amtool \
    "$(sed -n 's/^ *image: \(prom\/alertmanager:.*\)/\1/p' "$production/alertmanager-pod.yaml")" "$@"
}

production_rules_fire() {
  local out
  production_promtool test rules /deploy/overlays/production/monitoring/rules-production-test.yaml || return 1
  # promtool also passes when a pattern finds no file.
  out=$(production_promtool check config /etc/prometheus/prometheus.yaml) || { echo "$out"; return 1; }
  grep -q rules-production.yaml <<<"$out" || { echo "Prometheus doesn't read production's rules: $out"; return 1; }
}

# goes_to <receiver> <label=value>...
goes_to() {
  local want=$1 got
  shift
  got=$(amtool config routes test --config.file=/etc/alertmanager/alertmanager.yaml "$@") || { echo "$got"; return 1; }
  [ "$got" = "$want" ] || { echo "$* goes to '$got', want '$want'"; return 1; }
}

alerts_go_where_they_should() {
  local bad=0
  amtool check-config /etc/alertmanager/alertmanager.yaml || bad=1
  goes_to discord alertname=ApiDown job=api || bad=1
  goes_to discord alertname=MemoryNearLimit namespace=roomlock-production pod=api-1 || bad=1
  goes_to discord alertname=MemoryNearLimit namespace=kube-system pod=traefik-1 || bad=1
  goes_to discord-daily alertname=AlertingWorks || bad=1
  goes_to nobody alertname=MemoryNearLimit namespace=roomlock-staging pod=api-1 || bad=1
  goes_to nobody alertname=CertificateExpiring namespace=roomlock-staging name=web-tls || bad=1
  return $bad
}

check "014 R18: alert rules fire when they should" rules_fire
check "014 R23: monitoring configuration is valid" configuration_valid
check "017 R16: production's rules fire when they should" production_rules_fire
check "017 R16: alerts go where they should" alerts_go_where_they_should
echo "$failed check(s) failed"
exit "$failed"
