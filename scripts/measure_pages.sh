#!/usr/bin/env bash
# Spec 006 R28: server time of the search and hotel pages under `next start`.
#
# Start the stack first, on the default seed (500 hotels, 90 days):
#   (cd api && go run ./cmd/seed -reset && go run ./cmd/api &)
#   (cd web && npm run build && API_URL=http://localhost:8080 npx next start -p 3000 &)
# Then:
#   scripts/measure_pages.sh [base-url]     # default http://localhost:3000
#
# For each page: 10 warm-up requests, then 100 sequential ones. Each time is
# curl's time_total for the whole streamed HTML. Prints p50, p95 and max in ms,
# and exits 1 if a p95 is 300 ms or more.
set -euo pipefail

BASE="${1:-http://localhost:3000}"
WARMUP=10
RUNS=100
LIMIT_MS=300

day() { date -u -d "+$1 day" +%F 2>/dev/null || date -u -v "+$1d" +%F; } # GNU, then BSD date
STAY="checkIn=$(day 7)&checkOut=$(day 10)&guests=2"
PAGES=("/search?city=Bangkok&$STAY" "/hotels/1?$STAY")

fail=0
for path in "${PAGES[@]}"; do
  url="$BASE$path"
  code=$(curl -s -o /dev/null -w '%{http_code}' "$url")
  if [ "$code" != 200 ]; then
    echo "$path: HTTP $code, is the stack running?" >&2
    exit 2
  fi
  for _ in $(seq "$WARMUP"); do curl -s -o /dev/null "$url"; done
  times=$(for _ in $(seq "$RUNS"); do curl -s -o /dev/null -w '%{time_total}\n' "$url"; done | sort -n)
  # Nearest-rank percentiles over the sorted times, in ms.
  read -r p50 p95 max < <(echo "$times" | awk -v n="$RUNS" '
    { t[NR] = $1 * 1000 }
    END { printf "%.0f %.0f %.0f\n", t[int(n * 0.50 + 0.999)], t[int(n * 0.95 + 0.999)], t[n] }')
  verdict=ok
  if [ "$p95" -ge "$LIMIT_MS" ]; then verdict="OVER ${LIMIT_MS} ms"; fail=1; fi
  echo "$path  p50 ${p50} ms  p95 ${p95} ms  max ${max} ms  ($verdict)"
done
exit "$fail"
