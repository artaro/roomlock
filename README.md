# Roomlock

A hotel booking platform built to show how real booking systems avoid the hard failures: **a room can never be double-booked**, search stays fast under load, booking events are never lost, and product changes ship behind **A/B experiments**.

> Status: M1 to M4 are done (search, live staging, booking core, reliability and scale); M5 (experimentation) is in progress, with the experiment service done. **Staging: https://staging.roomlock.dev**, deployed from every commit on `main`. See the [roadmap](#roadmap).

## Stack

| Layer | Choice |
| --- | --- |
| Frontend | Next.js, React, TypeScript, Tailwind, shadcn/ui |
| API and workers | Go, chi, pgx |
| Data | Postgres (inventory and bookings); Redis (search cache, spec 013) |
| Events | Redpanda (Kafka API) with a transactional outbox |
| Infra | Docker, k3s on one Oracle Cloud ARM VM, cert-manager + Let's Encrypt, GitHub Actions |
| Observability | OpenTelemetry traces into Tempo, Prometheus metrics and alerts, Grafana dashboards, JSON logs that share one request ID (spec 014) |
| Testing | Go tests (unit, integration, concurrency), Vitest, Playwright; k6 planned (spec 018) |

## Run it locally

Requires Docker.

```bash
make up            # postgres + migrations + redpanda + redis + api + worker + web
make seed          # 500 hotels in 10 cities, 90 days of inventory
curl "localhost:8080/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2"
curl localhost:8080/healthz
curl localhost:8080/readyz   # checks the database connection
open http://localhost:3000
make up-monitoring # instead of make up: also Prometheus, Tempo and Grafana, on http://localhost:3001
# after a booking: the worker's fake mailbox (spec 012)
docker compose exec postgres psql -U roomlock -c "SELECT to_address, subject FROM sent_emails ORDER BY id DESC LIMIT 5"
```

Run tests with `make test`. Integration tests run against Postgres when `TEST_DATABASE_URL` is set, and the search cache's also need `TEST_REDIS_ADDR`, for example `localhost:6379` from `make up` (CI always sets both). The booking-to-email test (spec 012 R19) also needs a Kafka broker in `TEST_KAFKA_BROKERS`, for example `localhost:19092` from `make up`.

## Repository layout

```
api/                Go service: cmd/api, cmd/worker, cmd/seed, cmd/daily, cmd/promote, cmd/simulate, internal packages, SQL migrations
web/                Next.js frontend
docs/specs/         One spec per feature, and BACKLOG.md, the order they are built in
docs/adr/           Architecture decision records
docs/runbooks/      Operating staging and production by hand
docs/review-log.md  Every AI review finding, tagged so repeats become prevention rules
deploy/             k3s manifests, bootstrap, deploy and verification scripts
.github/            CI, image publishing, staging deploy and fire drills
scripts/            CI checks (spec-to-test, review log, change filter, JS budget) and measurement scripts
.claude/            Skills used by the Claude threads
```

## CI and deploys

Every pull request runs only the jobs its changes need, behind one required `CI ok` check; Playwright runs in 3 shards. Every commit on `main` runs everything, publishes multi-arch images tagged with the commit SHA, and deploys them to staging ([spec 007](docs/specs/007-staging-deployment.md)):

- **CI time for a pull request:** 6 min 15 s → **2 min 35 s** (median of 5 runs, `scripts/ci_timings.py`).
- **Deploy:** migration Job first, then a rolling update, a smoke test, and an automatic rollback if either fails. A probe hits the site every 500 ms during each deploy; the fire drill that ships a broken image rolled back with 0 failed requests out of 180.
- **Which commit is live:** every response carries `X-Roomlock-Commit`.

## Design highlights

These are the design targets. Each is built and proven by the spec named in brackets; see the [backlog](docs/specs/BACKLOG.md) for what is done.

- **No overselling, enforced twice.** Inventory is stored per room type per night. Bookings lock exactly the nights they need inside one transaction, and a database `CHECK (held + booked <= total)` refuses an oversell even if application code is wrong. (spec 009)
- **Idempotent writes.** Booking requests carry an `Idempotency-Key`, so retries and double clicks never create duplicates. (spec 009)
- **Transactional outbox.** Events are written in the same transaction as the booking and relayed to Redpanda, so nothing is lost if the broker is down. (spec 012)
- **Deterministic experiment assignment.** `hash(experiment, visitor)` picks a variant with no lookup; results use a two-proportion z-test. (spec 015)

## Roadmap

Built spec by spec, in the order of [docs/specs/BACKLOG.md](docs/specs/BACKLOG.md):

- M1: searchable catalog
- M2: first live demo (web pages, staging deployment)
- M3: booking core (auth, room holds, payment, checkout)
- M4: reliability and scale (outbox and events, caching, observability)
- M5: experimentation
- M6: production release, load testing, case study
