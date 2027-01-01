#!/usr/bin/env bash
# Spec 006 R28, 011 R23 and 016 R9: server time of the pages under `next start`.
#
# Start the stack first, on the default seed (500 hotels, 90 days):
#   (cd api && go run ./cmd/seed -reset && go run ./cmd/api &)
#   (cd web && npm run build && API_URL=http://localhost:8080 npx next start -p 3000 &)
# Then:
#   DATABASE_URL=postgres://... scripts/measure_pages.sh [base-url] [api-url]
#   # defaults http://localhost:3000 and http://localhost:8080
#
# 006 R28 measures the search and hotel pages. For 016 R9 the script then
# starts a price experiment with psql, measures the hotel page again as a
# visitor with a cookie, and stops the experiment. For 011 R23 it then
# sets room type 1's inventory for [today+7, today+13) to total 100, held 0,
# booked 0 with psql, signs up one user through the API, books the 1-night
# stays starting today+7 to today+11 with pm_card_ok, holds today+12, and
# measures /trips, /trips/<newest booking> and /checkout/<hold> with that
# user's session cookie.
#
# For each page: 10 warm-up requests, then 100 sequential ones. Each time is
# curl's time_total for the whole streamed HTML. Prints p50, p95 and max in ms,
# and exits 1 if a p95 is 300 ms or more.
set -euo pipefail

BASE="${1:-http://localhost:3000}"
API="${2:-http://localhost:8080}"
: "${DATABASE_URL:?set DATABASE_URL to the stack's database (011 R23 resets room type 1's inventory)}"
WARMUP=10
RUNS=100
LIMIT_MS=300

day() { date -u -d "+$1 day" +%F 2>/dev/null || date -u -v "+$1d" +%F; } # GNU, then BSD date
STAY="checkIn=$(day 7)&checkOut=$(day 10)&guests=2"

fail=0
# measure PATH [CURL-ARGS...]: warm up, time RUNS requests, print the numbers.
measure() {
  local path="$1" url="$BASE$1" code times p50 p95 max verdict
  shift
  code=$(curl -s -o /dev/null -w '%{http_code}' "$@" "$url")
  if [ "$code" != 200 ]; then
    echo "$path: HTTP $code, is the stack running?" >&2
    exit 2
  fi
  for _ in $(seq "$WARMUP"); do curl -s -o /dev/null "$@" "$url"; done
  times=$(for _ in $(seq "$RUNS"); do curl -s -o /dev/null -w '%{time_total}\n' "$@" "$url"; done | sort -n)
  # Nearest-rank percentiles over the sorted times, in ms.
  read -r p50 p95 max < <(echo "$times" | awk -v n="$RUNS" '
    { t[NR] = $1 * 1000 }
    END { printf "%.0f %.0f %.0f\n", t[int(n * 0.50 + 0.999)], t[int(n * 0.95 + 0.999)], t[n] }')
  verdict=ok
  if [ "$p95" -ge "$LIMIT_MS" ]; then verdict="OVER ${LIMIT_MS} ms"; fail=1; fi
  echo "$path  p50 ${p50} ms  p95 ${p95} ms  max ${max} ms  ($verdict)"
}

# 006 R28
measure "/search?city=Bangkok&$STAY"
measure "/hotels/1?$STAY"

jar=$(mktemp)
experiment="price-display-$(date +%s)" # new in each run: a key is used once
sql() { psql "$DATABASE_URL" -qtA -v ON_ERROR_STOP=1 -c "$1"; }
cleanup() {
  rm -f "$jar"
  sql "UPDATE experiments SET stopped_at = now() WHERE key = '$experiment' AND stopped_at IS NULL"
}
trap cleanup EXIT

# 016 R9: the hotel page with a running experiment and one visitor.
if [ "$(sql "SELECT count(*) FROM experiments WHERE key LIKE 'price-display%' AND stopped_at IS NULL")" != 0 ]; then
  echo "a price experiment is already running: stop it first" >&2
  exit 2
fi
sql "INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
       planned_control, planned_treatment, started_at)
     VALUES ('$experiment', 'scripts/measure_pages.sh', 50, 1000, 200, 3841, 3841, now())"
visitor="roomlock_consent=allow; roomlock_visitor=$(uuidgen -r 2>/dev/null || cat /proc/sys/kernel/random/uuid)"
visitor=$(echo "$visitor" | tr '[:upper:]' '[:lower:]')
# Both variants have the average in their HTML, so its absence means no experiment.
if ! curl -s -H "Cookie: $visitor" "$BASE/hotels/1?$STAY" | grep -c 'avg ' >/dev/null; then
  echo "/hotels/1 shows no price experiment" >&2
  exit 2
fi
echo "with the price experiment running:"
measure "/hotels/1?$STAY" -H "Cookie: $visitor"

# 011 R23: one user with 5 confirmed bookings and one active hold.
psql "$DATABASE_URL" -q -v ON_ERROR_STOP=1 -c "
  UPDATE inventory SET total = 100, held = 0, booked = 0
  WHERE room_type_id = 1 AND night >= '$(day 7)' AND night < '$(day 13)'"

# post PATH JSON: a signed-in JSON POST to the API with a fresh Idempotency-Key; prints the body.
post() {
  curl -sf -b "$jar" -c "$jar" -H 'Content-Type: application/json' \
    -H "Idempotency-Key: $(uuidgen 2>/dev/null || cat /proc/sys/kernel/random/uuid)" \
    -d "$2" "$API$1"
}
post /auth/signup "{\"email\":\"measure-$(date +%s)-$RANDOM@example.com\",\"password\":\"correct horse battery\"}" >/dev/null
hold() { post /holds "{\"roomTypeId\":1,\"checkIn\":\"$(day "$1")\",\"checkOut\":\"$(day $(($1 + 1)))\",\"guests\":1}" | jq -r .data.id; }
booking=
for d in 7 8 9 10 11; do
  booking=$(post /bookings "{\"holdId\":$(hold "$d"),\"paymentMethod\":\"pm_card_ok\"}" | jq -r .data.id)
done
held=$(hold 12)
cookie="roomlock_session=$(awk '$6 == "roomlock_session" { print $7 }' "$jar")"

measure /trips -H "Cookie: $cookie"
measure "/trips/$booking" -H "Cookie: $cookie"
measure "/checkout/$held" -H "Cookie: $cookie"
exit "$fail"
