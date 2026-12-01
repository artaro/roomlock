# Roomlock

A hotel booking platform built to show how real booking systems avoid the hard failures: **a room can never be double-booked**, search stays fast under load, booking events are never lost, and product changes ship behind **A/B experiments**.

> Status: week 2 of a 10-week build. See the [roadmap](#roadmap).

## Stack

| Layer | Choice |
| --- | --- |
| Frontend | Next.js, React, TypeScript, Tailwind, shadcn/ui |
| API and workers | Go, chi, pgx |
| Data | Postgres (inventory and bookings), Redis (search cache) |
| Events | Redpanda (Kafka API) with a transactional outbox |
| Infra | Docker, k3s on a single VPS, GitHub Actions |
| Observability | Prometheus, Grafana, structured JSON logs |
| Testing | Go tests (unit, integration, concurrency), Playwright, k6 |

## Run it locally

Requires Docker.

```bash
make up            # postgres + migrations + api + web
make seed          # 500 hotels in 10 cities, 90 days of inventory
curl "localhost:8080/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12&guests=2"
curl localhost:8080/healthz
curl localhost:8080/readyz   # checks the database connection
open http://localhost:3000
```

Run tests with `make test`. Integration tests run against Postgres when `TEST_DATABASE_URL` is set (CI always sets it).

## Repository layout

```
api/          Go service: cmd/api, internal packages, SQL migrations
web/          Next.js frontend
docs/adr/     Architecture decision records
.github/      CI: lint, tests, migration check, Docker builds
```

## Design highlights

- **No overselling, enforced twice.** Inventory is stored per room type per night. Bookings lock exactly the nights they need inside one transaction, and a database `CHECK (held + booked <= total)` refuses an oversell even if application code is wrong.
- **Idempotent writes.** Booking requests carry an `Idempotency-Key`, so retries and double clicks never create duplicates.
- **Transactional outbox.** Events are written in the same transaction as the booking and relayed to Redpanda, so nothing is lost if the broker is down.
- **Deterministic experiment assignment.** `hash(user, experiment)` picks a variant with no lookup; results use a two-proportion z-test.

## Roadmap

- [x] Week 1–2: foundation (Go API, Postgres migrations, Docker Compose, CI)
- [ ] Week 2–3: hotel search and pages
- [ ] Week 4–5: booking flow with concurrency tests
- [ ] Week 6: Redis cache, outbox, Redpanda, email consumer
- [ ] Week 7–8: A/B experimentation service and dashboard
- [ ] Week 9–10: k3s deploy, Grafana, k6 load tests, results write-up
