# 001: Foundation

| | |
| --- | --- |
| Status | Done |
| Depends on | none |
| Implementation PRs | `bc1475c` (skeleton), #1 (PR workflow), #9 (requirement tests) |

## 1. Summary

The empty-but-real starting point for Roomlock: a Go API that starts, reports its health and shuts down cleanly; a versioned Postgres schema; one command to run everything locally; and a CI pipeline that blocks broken code from reaching `main`. There are no user features yet. Everything later is built on this.

**At a glance**

- **Key decision:** pgx with hand-written SQL instead of an ORM such as GORM, because an ORM hides the queries this project exists to show and makes locking harder to control.
- **Result:** All 16 requirements have proof, 13 of them automated. CI takes about 2 minutes per run, and migrations up, down and up take under 100 ms.
- **Read first:** section 6, **Schema** (the inventory table and its `CHECK (held + booked <= total)`).

## 2. Why

Every feature after this needs the same things: a place for the code to live, a database whose schema can change safely, a way to run the whole system on a laptop, and an automatic check that a change didn't break anything. Building these first, while there is almost no code, is cheap. Adding them later, under a pile of features, is expensive and is usually skipped, which is how projects end up with "works on my machine" bugs and untested `main` branches.

This spec is **retroactive**: the code was written before the project adopted spec-driven development (see [ADR 0003](../adr/0003-spec-driven-development.md)). It records what exists, why, and the small gaps found while writing it down.

## 3. Concepts

**Monorepo.** One Git repository holds the API (`api/`), the web app (`web/`), and the docs. One PR can change the API and the page that uses it together, and CI tests them together. The trade-off is that CI must be smart about what to run as the repo grows. Read: [monorepo.tools](https://monorepo.tools/).

**Configuration from the environment (12-factor).** The program reads settings such as the database address from environment variables, not from files baked into the code. The same container image then runs locally, in CI and in production, with only the environment differing. Read: [The Twelve-Factor App, III. Config](https://12factor.net/config).

**Liveness vs readiness.** Two different health questions. *Liveness* (`/healthz`) asks "is the process alive?" If not, restart it. *Readiness* (`/readyz`) asks "can it serve traffic right now?", for example "can it reach the database?" If not, stop sending it requests, but don't restart it, because restarting won't fix a database outage. Kubernetes uses both (spec 007). Read: [Kubernetes probes](https://kubernetes.io/docs/concepts/configuration/liveness-readiness-startup-probes/).

**Graceful shutdown.** When a server is told to stop (SIGTERM, which is what Docker and Kubernetes send), it should stop accepting new requests but finish the ones in flight before exiting. Otherwise every deploy cuts off some users mid-request. Read: [`http.Server.Shutdown`](https://pkg.go.dev/net/http#Server.Shutdown).

**Structured logging.** Logs are JSON objects (`{"msg":"request","status":200,"duration_ms":3,...}`), not free text, so tools can search and aggregate them, for example "all 500s for request ID X". Every request gets an ID that appears in its log line. Read: [Go `log/slog`](https://go.dev/blog/slog).

**Database migrations.** The schema is changed only by numbered SQL files (`000001_init.up.sql`), each with a matching `down` file that undoes it. Every environment runs the same files in the same order, so all databases end up with identical schemas, and the history of the schema lives in Git. Read: [golang-migrate](https://github.com/golang-migrate/migrate).

**Constraints as a safety net.** The database itself can refuse bad data. `CHECK (held + booked <= total)` on the inventory table means that even if application code has a bug, Postgres will reject a write that oversells a room. This is "defence in depth": the application is the first guard, and the database is the last. Spec 009 relies on it.

**Multi-stage, distroless containers.** The Dockerfile compiles Go in a full image, then copies only the finished binary into a tiny image that has no shell or package manager, running as a non-root user. That makes a smaller download and fewer things an attacker could use. Read: [distroless](https://github.com/GoogleContainerTools/distroless).

**CI as a gate.** Every push and PR runs lint, tests and builds automatically. Together with branch rules (PRs required, checks must pass), `main` can only receive code that passed. Read: [GitHub Actions](https://docs.github.com/actions) and [ADR 0002](../adr/0002-trunk-based-development.md).

## 4. Scope

**In scope**

- Go API process: configuration, Postgres connection, health endpoints, request logging, panic recovery, graceful shutdown
- Initial schema: `users`, `hotels`, `room_types`, `inventory`
- Dockerfiles for the API and the web app; Docker Compose for local development
- An empty Next.js app (default starter page) so the web build is part of CI from day one
- CI workflow, PR template, contributing guide, trunk-based workflow (ADR 0002)

**Out of scope**

- Any user-facing endpoint or page (002 onwards)
- OpenAPI document (starts with 002, per rule 7)
- Deployment to any server (007, 017)
- Metrics and tracing (014)

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | WHEN the API starts without `DATABASE_URL`, THE system SHALL exit with a non-zero code and log the reason. |
| R2 | WHEN `PORT` is unset or empty, THE system SHALL listen on port 8080. |
| R3 | WHEN the database cannot be reached at startup, THE system SHALL exit with a non-zero code instead of serving requests. |
| R4 | WHEN `GET /healthz` is called, THE system SHALL return 200 `{"status":"ok"}`, whether or not the database is reachable. |
| R5 | WHEN `GET /readyz` is called and the database answers a ping within 2 seconds, THE system SHALL return 200 `{"status":"ready","database":"up"}`. |
| R6 | WHEN `GET /readyz` is called and the database ping fails or takes longer than 2 seconds, THE system SHALL return 503 `{"status":"unavailable","database":"down"}`. |
| R7 | WHEN a route does not exist, THE system SHALL return 404. |
| R8 | WHEN any request completes, THE system SHALL write one JSON log line with method, path, status, duration in ms and a request ID. |
| R9 | WHEN a handler panics, THE system SHALL return 500 and keep serving other requests. |
| R10 | WHEN the process receives SIGTERM or SIGINT, THE system SHALL stop accepting new connections and wait up to 10 seconds for in-flight requests before exiting. |
| R11 | WHEN migrations run, THE schema SHALL apply fully with `up`, remove fully with `down`, and apply again with `up`, with no errors. |
| R12 | WHEN a write would make `held + booked` exceed `total` for an inventory row, THE database SHALL reject it. |
| R13 | WHEN a developer runs `make up` with Docker installed, THE system SHALL start Postgres, run migrations, then start the API on :8080 and the web app on :3000. The API starts only after migrations succeed. |
| R14 | WHEN a commit is pushed or a PR is opened, CI SHALL run Go lint, the migration up/down/up check, Go tests with the race detector, the Go build, web lint, the TypeScript check, the web build, and both Docker image builds. |
| R15 | WHEN a PR targets `main`, THE repository SHALL block merging until the three CI jobs pass, and SHALL block direct pushes and force pushes to `main`. |
| R16 | THE API container SHALL run as a non-root user in an image with no shell. |

### Edge cases and failure modes

- Database goes down while the API is running: `/healthz` stays 200 (R4) and `/readyz` turns 503 (R6). Requests that need the database fail. How they fail is defined by each feature spec.
- Database is slow rather than down: `/readyz` times out at 2 seconds and reports 503 (R6), so a probe can't hang.
- `PORT` set to an empty string: treated as unset (R2).
- Shutdown with a request that takes longer than 10 seconds: that request is cut off when the timeout expires. Accepted for now. No endpoint is expected to take that long.
- Panic inside a handler: recovered per request (R9). A panic outside a handler, such as at startup, crashes the process, which is the desired behaviour.

### Assumptions

- Developers have Docker for `make up`; Go and Node are only needed to work outside containers.
- Branch rules (R15) are configured by hand in GitHub settings, since they can't be set from a PR. They were set up on 2026-12-01.

## 6. Design

**Process startup** (`api/cmd/api/main.go`): load config (R1, R2) → connect and ping Postgres (R3) → build the router → listen. A signal context cancels on SIGTERM/SIGINT, and `srv.Shutdown` then drains with a 10-second deadline (R10).

**Router** (`api/internal/httpapi/router.go`): chi with middleware in this order: `RequestID` → request logger (R8) → `Recoverer` (R9). The handlers depend on a one-method `Pinger` interface, not on the Postgres pool, so tests can pass a fake.

**Schema** (`api/migrations/000001_init.*.sql`):

```
users       (id, email UNIQUE, password_hash, role ∈ {guest, admin}, created_at)
hotels      (id, name, city, stars 1–5, rating 0–10, lat, lng, description, created_at)
              index on lower(city)
room_types  (id, hotel_id → hotels, name, capacity > 0, base_price ≥ 0)
inventory   (room_type_id → room_types, night, total, held, booked, price)
              PRIMARY KEY (room_type_id, night)
              CHECK (held + booked <= total)        -- R12
```

Inventory is stored **one row per room type per night**. A 3-night booking touches exactly 3 rows. That's what makes locking in spec 009 precise.

**Local stack** (`docker-compose.yml`): `postgres` (with health check) → `migrate` (runs once, waits for a healthy Postgres) → `api` (waits for `migrate` to complete successfully) → `web` (R13).

**CI** (`.github/workflows/ci.yml`): three jobs. `API (Go)` uses a Postgres service container. `Web (Next.js)` runs lint, `tsc --noEmit` and the build. `Docker images build` runs only after both pass (R14).

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| chi vs Gin vs Echo vs standard library only | chi: thin over `net/http`, idiomatic and transferable. Gin: most popular. Standard library: zero dependencies | Gin has its own context type. Standard library routing lacks middleware helpers | chi ([ADR 0001](../adr/0001-initial-stack.md)) |
| ORM (GORM) vs pgx + SQL | ORM: less SQL to write | Hides the queries this project exists to show; harder to control locking | pgx + hand-written SQL; sqlc considered later |
| Migrations run by the API at startup vs a separate step | At startup: one fewer moving part | Several API replicas race to migrate; a bad migration crashes the app | Separate `migrate` step before the API |
| Separate repos for API and web | Independent deploys | Cross-cutting changes need two PRs; harder to keep the contract in sync | Monorepo |
| Alpine vs distroless runtime image | Alpine has a shell for debugging | Bigger attack surface | Distroless for the API (R16); Node Alpine for web, which needs a runtime |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Unit | `TestConfig_R1_RequiresDatabaseURL` |
| R2 | Unit | `TestConfig_R2_DefaultPort`, `TestConfig_R2_ExplicitPort` |
| R3 | Unit (connects to a refused port) | `TestDB_R3_ConnectFailsWhenUnreachable` |
| R4 | Unit with a fake `Pinger` | `TestHealth_R4_LivenessIgnoresDatabase` |
| R5 | Unit | `TestHealth_R5_ReadyWhenDatabaseUp` |
| R6 | Unit, including a ping that never answers | `TestHealth_R6_NotReadyWhenDatabaseDown`, `TestHealth_R6_ReadinessTimesOutAfterTwoSeconds` |
| R7 | Unit | `TestRouter_R7_UnknownRouteIs404` |
| R8 | Unit, capturing the JSON log output | `TestRouter_R8_LogsEachRequestAsJSON` |
| R9 | Unit, adding a route that panics | `TestRouter_R9_RecoversFromPanics` |
| R10 | Real listener on a random port | `TestServe_R10_GracefulShutdownFinishesInFlightRequests`, `TestServe_R10_ShutdownRespectsTimeout` |
| R11 | CI step "Migrations apply cleanly (up, down, up)" | Green on every run |
| R12 | Postgres integration, rolled back | `TestSchema_R12_RejectsOversell` |
| R13 | Manual on a developer machine | CI builds both images (R14) as a proxy |
| R14 | The workflow file and its runs | Green on #1, #6, #7, #9 |
| R15 | GitHub ruleset "main-ruleset" | Verified on 2026-12-01 via the API: deletion, non_fast_forward, pull_request, required_status_checks and required_linear_history rules active |
| R16 | Dockerfile: `distroless/static-debian12:nonroot`, `USER nonroot` | Image builds in CI |

## 9. Tasks

The original work is merged. Writing this spec found gaps in proof, so one follow-up PR closes them:

- [x] Skeleton: API, schema, Compose, CI (`bc1475c`) (R1–R14, R16)
- [x] PR workflow and branch rules (#1, plus manual settings) (R15)
- [x] PR #9: requirement-named tests and missing tests for R3, R6 timeout, R8, R9, R10, R12 (R1–R12)

## 10. Risks and open questions

- The web Dockerfile runs `next build` with no API URL configured. Spec 006 decides how the web app finds the API in each environment.
- `golangci-lint` runs with `version: latest` in CI, so a new linter release can turn CI red without a code change. Low risk. Pin it if that happens.

No [BLOCKING] questions.

## 11. Outcome

- **All 16 requirements have proof.** 13 have automated tests or CI checks, R13 is manual, and R15 and R16 are verified by configuration.
- **Six gaps were found by writing the spec, not by bugs.** R3, R6's timeout, R8, R9, R10 and R12 all worked, but nothing would have caught a regression. Writing requirements first makes missing tests visible.
- **One refactor was needed for testability:** the serve-and-shutdown loop moved from `main.go` into `internal/server.Serve`, which takes a `net.Listener`. A test can then start a real server on a random port, which `main()` can't. No behaviour changed.
- **Numbers:** CI takes about 2 minutes per run. Migrations up, down and up take under 100 ms. The full Go test suite takes about 7 seconds locally, and the slowest test is the 2-second readiness timeout, which is deliberate.
- **Would do differently:** write the requirement IDs before the code. Retrofitting names onto table-driven tests meant splitting one test into four.

## 12. Interview notes

"Before any features I set up the boring parts properly: a Go service with separate liveness and readiness probes and graceful shutdown, versioned reversible migrations, one-command local setup, and CI that lints, runs race-detector tests against a real Postgres and builds the images. `main` is protected, so nothing merges red. The inventory table stores one row per room per night, with a CHECK constraint so the database refuses an oversell even if my code has a bug. That design is what makes the no-double-booking feature later clean."

## 13. Further reading

- [The Twelve-Factor App](https://12factor.net/)
- [Kubernetes liveness, readiness and startup probes](https://kubernetes.io/docs/concepts/configuration/liveness-readiness-startup-probes/)
- [Go blog: Structured logging with slog](https://go.dev/blog/slog)
- [Postgres CHECK constraints](https://www.postgresql.org/docs/current/ddl-constraints.html)

## Changelog

- 2026-12-04: Retroactive draft created from the code on `main`. Six proof gaps found and listed in section 8.
- 2026-12-04: Approved (PR #8).
- 2026-12-04: Follow-up tests merged (#9). Test plan updated to the real test names. Outcome recorded. Status Done.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
