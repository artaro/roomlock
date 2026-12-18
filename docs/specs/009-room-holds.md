# 009: Room holds: no double booking

| | |
| --- | --- |
| Status | Done |
| Depends on | 002, 004, 006, 008 |
| Implementation PRs | [#83](https://github.com/artaro/roomlock/pull/83), [#84](https://github.com/artaro/roomlock/pull/84) |

## 1. Summary

Roomlock gains authenticated, transactional room holds that lock one room of a chosen room type across every night of a stay for 10 minutes (`POST /holds`) and let the owning guest inspect their hold (`GET /holds/{id}`). Using PostgreSQL row-level locks (`SELECT ... FOR UPDATE`) in deterministic key order, per-user idempotency keys and a 5-active-hold-per-user cap serialized with per-user transaction-scoped advisory locks, and a multi-pod-safe background expiry sweeper (`FOR UPDATE SKIP LOCKED`), the API guarantees zero oversells, zero deadlocks, and automatic inventory recovery when holds expire.

**At a glance**

- **Key decision:** `SELECT … FOR UPDATE` on the per-night inventory rows, always in the same key order, under `READ COMMITTED`, instead of `SERIALIZABLE` with retries. `CHECK (held + booked <= total)` backs it up, and expiry claims holds with `FOR UPDATE SKIP LOCKED` so two pods never expire the same hold.
- **Result:** 100 users racing for the last room got exactly 1 hold and 99 `409` answers. `POST /holds` p95 of 1.22 ms (target under 25 ms).
- **Read first:** 6.3 Package layout (`api/internal/hold`, `api/internal/hotel`).

## 2. Why

With accounts and authentication in place (spec 008), a guest can sign in and browse available rooms (specs 002–006), but clicking "Reserve" still does nothing. Before collecting payment and confirming a booking (spec 010), the system must reserve a room exclusively for the guest for 10 minutes while they complete checkout (spec 011).

Naively checking `total - held - booked > 0` in Go and then running `UPDATE inventory SET held = held + 1` breaks immediately under load: two concurrent requests both read `1 room left`, both increment `held`, and either oversell the room or crash on the `CHECK (held + booked <= total)` constraint with `500` errors. Retries over flaky networks create a second failure mode—holding two rooms for one click unless requests are idempotent. Finally, without reliable hold expiry, abandoned checkouts leak inventory permanently. Spec 009 solves all three problems at the database and HTTP boundary before payment enters the picture.

## 3. Concepts

**Database transactions and `READ COMMITTED` with `SELECT ... FOR UPDATE`.** A transaction groups multiple SQL statements into one all-or-nothing unit: either every night of a 3-night stay increments `inventory.held` and inserts a `holds` row, or none of them does. In PostgreSQL's default `READ COMMITTED` isolation level, a plain `SELECT` does not stop another transaction from modifying the same row before you `UPDATE` it (a lost update / check-then-act race). Adding `FOR UPDATE` acquires an exclusive row lock on every matching `inventory` row for the lifetime of the transaction. Any concurrent transaction targeting the same night blocks until the first commits, then PostgreSQL re-evaluates the row against the newly committed version (`EvalPlanQual`)—so the second transaction sees the updated `held` count, observes `0` rooms left, and fails cleanly with `409 Conflict` instead of overselling or triggering serialization retries. Read: [PostgreSQL 17 Documentation: Explicit Locking](https://www.postgresql.org/docs/17/explicit-locking.html).

**Lock ordering and deadlock prevention.** A deadlock happens when Transaction A locks row 1 and waits for row 2 while Transaction B locks row 2 and waits for row 1; PostgreSQL detects the cycle after `deadlock_timeout` (1 s) and aborts one transaction with SQLSTATE `40P01`. Because multi-night stays lock multiple `(room_type_id, night)` rows—and the background expiry job updates holds across multiple room types—every query that locks `inventory` rows MUST lock them in the same global total order: `ORDER BY room_type_id ASC, night ASC`. Across tables, lock acquisition is acyclic: `CreateHold` acquires the per-user advisory lock and then locks `inventory` rows in `(room_type_id, night)` order (it only reads `holds` with a plain `SELECT` and inserts a brand-new `holds` row after locking `inventory`, so it never waits on an existing `holds` row lock), while `ExpireHolds` locks expired `holds` rows with `FOR UPDATE SKIP LOCKED` and then locks `inventory` rows in the same `(room_type_id, night)` order without taking any advisory lock. Because no cycle can form between per-user advisory locks, `holds` row locks, and sorted `inventory` row locks, deadlocks are impossible. Read: [PostgreSQL 17 Documentation: Deadlocks](https://www.postgresql.org/docs/17/explicit-locking.html#LOCKING-DEADLOCKS).

**Isolation levels (`READ COMMITTED` vs `REPEATABLE READ` vs `SERIALIZABLE`).** `REPEATABLE READ` freezes a transaction's snapshot at its first query; if a locked row was updated concurrently, PostgreSQL aborts the waiting transaction with SQLSTATE `40001` (`could not serialize access due to concurrent update`) rather than re-reading the new value. `SERIALIZABLE` (Serializable Snapshot Isolation) detects read/write cycles without explicit row locks but also aborts contending transactions with `40001`, forcing retry loops that amplify thundering herds on a last-room rush. Because `inventory` rows are pre-populated per night (no phantom inserts during holds), `READ COMMITTED` + `SELECT ... FOR UPDATE` + the table-level `CHECK (held + booked <= total)` constraint serializes writers on the contested `inventory` rows with zero `40001` retries. Read: [PostgreSQL 17 Documentation: Transaction Isolation](https://www.postgresql.org/docs/17/transaction-iso.html).

**Idempotency keys, active-hold caps, and concurrent replays.** Mobile networks drop responses after the server commits. If a client retries `POST /holds` with a caller-generated `Idempotency-Key` header (for example, a UUID tied to one "Reserve" click), the server must return the already-created hold instead of reserving a second room. Scoping keys to `(user_id, idempotency_key)` prevents one user from probing or colliding with another user's key. Taking a transaction-scoped advisory lock (`pg_advisory_xact_lock`) keyed per user (`"hold:user:<user_id>"`) before reading `holds` or locking `inventory` closes two races at once without blocking different users: (1) if two identical retries arrive at the exact same millisecond for the last free room, the second waits for the first to commit and replays the created hold (`200 OK`) instead of falsely seeing `0` rooms left (`409 no_availability`); and (2) if one user fires concurrent `POST /holds` requests with distinct keys, they serialize on the user lock so the 5-active-hold-per-user cap cannot be bypassed by parallel requests. Read: [Stripe Engineering: Designing robust and predictable APIs with idempotency](https://stripe.com/blog/idempotency).

**Background expiry with `FOR UPDATE SKIP LOCKED` and partial indexes.** Holding inventory for 10 minutes means a background job must flip expired active holds to `expired` and decrement `inventory.held`. During a zero-downtime Kubernetes rolling deploy (`maxSurge: 1` in `deploy/base/api.yaml`), two API pods run simultaneously. Selecting expired holds with `FOR UPDATE SKIP LOCKED` lets each pod claim a disjoint batch without blocking or double-releasing inventory. Indexing active holds with a partial index (`ON holds (expires_at, id) WHERE status = 'active'`) keeps the index tiny forever: once holds expire, they leave the index, so the 15-second sweeper never scans historical rows. Read: [PostgreSQL 17 Documentation: Partial Indexes](https://www.postgresql.org/docs/17/indexes-partial.html).

## 4. Scope

**In scope**

- Migration `000004_room_holds`: `holds` table with `CHECK` constraints, `UNIQUE (user_id, idempotency_key)`, and partial active-expiry index `holds_active_expires_at_idx`.
- Exporting `hotel.ParseStay` from `api/internal/hotel` so search, hotel detail, and holds share one stay-validation rule.
- New domain package `api/internal/hold`: `Idempotency-Key` validator, transactional `CreateHold` (per-user advisory lock, idempotency replay/conflict, 5-active-hold-per-user cap, `SELECT ... FOR UPDATE` in `(room_type_id, night)` order, Postgres `SUM(price)` snapshot), owner-scoped `GetHold` (with immediate effective-expiry status), `ExpireHolds` (`FOR UPDATE SKIP LOCKED` + deterministic inventory lock order), and `RunExpiry` background loop.
- Authenticated HTTP endpoints behind `noStore` + `RequireAuth`: `POST /holds` and `GET /holds/{id}`.
- Wiring the 15-second hold expiry goroutine in `api/cmd/api/main.go` using the existing `cleanupCtx` + `wg` graceful-shutdown lifecycle.
- Concurrency, deadlock-freedom, idempotency-replay, active-hold-cap, multi-worker expiry, cross-endpoint (`GET /hotels`, `GET /hotels/{id}`), `seed -reset`, and no-secret-leak tests.
- OpenAPI `0.7.0` updates (`POST /holds`, `GET /holds/{id}`, `no_availability`, `idempotency_conflict`, and `too_many_holds` error codes), `contract_test.go` coverage for every documented status, and regenerated `web/src/lib/api/schema.ts`.
- Latency measurements for `POST /holds` and `GET /holds/{id}` (R14).

**Out of scope**

- Payment processing, confirming a hold into a booking (`held` → `booked`), explicit guest-triggered hold release (`DELETE /holds/{id}` or `POST /holds/{id}/release`), booking cancellation, and "My trips" listing (`GET /bookings`): spec 010 (`Payment, confirmation and cancellation`).
- Checkout UI, hold countdown timer, and wiring the hotel page's "Reserve" button to `POST /holds`: spec 011 (`Checkout and account pages`).
- Publishing `hold.created` / `hold.expired` events to Redpanda: spec 012 (`Events with a transactional outbox`).
- Search cache invalidation on hold creation/expiry: spec 013 (`Search caching`).
- Multi-room holds (`rooms > 1` in one hold): Roomlock's catalog, search, and hotel detail model 1 room per hold/booking; multi-room holds are not planned.
- IP/account rate limiting and bot protection (Cloudflare Turnstile on signup): spec 017 (`Production release`).

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE system SHALL add migration `000004_room_holds` creating table `holds` (`id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY`, `user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT`, `room_type_id BIGINT NOT NULL REFERENCES room_types (id) ON DELETE CASCADE`, `check_in DATE NOT NULL`, `check_out DATE NOT NULL`, `guests SMALLINT NOT NULL CHECK (guests BETWEEN 1 AND 10)`, `total_price NUMERIC(12, 2) NOT NULL CHECK (total_price >= 0)`, `status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired'))`, `idempotency_key TEXT NOT NULL CHECK (octet_length(idempotency_key) BETWEEN 1 AND 128)`, `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`, `expires_at TIMESTAMPTZ NOT NULL`, `CHECK (check_out > check_in)`, `CHECK (check_out - check_in <= 30)`, `CHECK (expires_at > created_at)`, `CONSTRAINT holds_user_idempotency_key_uniq UNIQUE (user_id, idempotency_key)`) with partial index `holds_active_expires_at_idx ON holds (expires_at, id) WHERE status = 'active'`. Its down migration SHALL drop `holds` while keeping `users`, `sessions`, `hotels`, `room_types`, and `inventory` intact. |
| R2 | `POST /holds` SHALL sit behind `RequireAuth` (missing, empty, repeated, malformed, unknown, or expired `roomlock_session` cookie returns `401 {"error": "unauthorized"}`; unexpected session lookup DB error returns `500 {"error": "internal_error"}`; all `/holds` and `/holds/{id}` responses carry `Cache-Control: no-store`). Once authenticated, `POST /holds` SHALL validate inputs in this exact order, returning `400 {"error": "invalid_request", "details": {"field": ..., "message": ...}}` on the first failure: (1) exactly one `Idempotency-Key` header (`len(r.Header.Values("Idempotency-Key")) == 1`), not trimmed, matching `^[A-Za-z0-9._:-]{1,128}$` (`field: "Idempotency-Key"`); (2) exactly one `Content-Type` header (`len(r.Header.Values("Content-Type")) == 1`) whose media type (`mime.ParseMediaType`) is `application/json` (`field: "body"`); (3) raw body at most 4,096 bytes (`http.MaxBytesReader`), valid UTF-8 (`utf8.Valid(bodyBytes)`), starting with `'{'` after optional JSON whitespace, decoding as a single JSON object with `DisallowUnknownFields()` (rejecting `null`, arrays, primitives, unknown fields, wrong JSON types such as string/float/exponent/int64-overflow numbers or non-string dates, and trailing JSON tokens) (`field: "body"`); (4) `roomTypeId` present, non-`null`, and `>= 1` (`field: "roomTypeId"`); (5) `checkIn` present, non-`null`, non-empty, and a valid calendar `YYYY-MM-DD` date (`field: "checkIn"`); (6) `checkOut` present, non-`null`, non-empty, and a valid calendar `YYYY-MM-DD` date (`field: "checkOut"`); (7) stay range against `today := Deps.Now().UTC()` using shared `hotel.ParseStay` rules: `checkIn < today` (`field: "checkIn"`), `checkOut <= checkIn` (`field: "checkOut"`), `nights > 30` (`field: "checkOut"`); (8) `guests` present, non-`null`, and in `1..10` (`field: "guests"`). |
| R3 | WHEN an authenticated user sends a valid `POST /holds` with a fresh `(user_id, Idempotency-Key)` for an existing `room_type` with `capacity >= guests` and an `inventory` row with `total - held - booked >= 1` for every night `checkIn <= night < checkOut`, THE API SHALL execute one `READ COMMITTED` transaction that locks all matching `inventory` rows via `ORDER BY room_type_id ASC, night ASC FOR UPDATE`, increments `inventory.held` by `1` on every night of the stay, computes `total_price = SUM(inventory.price)` in Postgres over those locked nights, inserts a `holds` row with `status = 'active'`, `created_at = Deps.Now().UTC().Truncate(time.Second)`, and `expires_at = created_at + 10 minutes`, and returns `201 Created` with `Cache-Control: no-store` and `{"data": Hold}` (`id`, `hotelId`, `roomTypeId`, `checkIn`, `checkOut`, `nights`, `guests`, `totalPrice`, `status`, `createdAt`, `expiresAt` with RFC 3339 UTC `Z` timestamps and `YYYY-MM-DD` dates). |
| R4 | Inside the hold transaction, after checking idempotency (R5) and the per-user active-hold cap (R15): (a) WHEN `roomTypeId` does not exist in `room_types`, THE API SHALL roll back without changing `inventory` or `holds` and return `404 {"error": "not_found"}`; (b) WHEN `guests > room_types.capacity`, THE API SHALL roll back and return `400 {"error": "invalid_request", "details": {"field": "guests", "message": "exceeds room type capacity"}}`; (c) WHEN any night in `[checkIn, checkOut)` has no `inventory` row OR has `total - held - booked < 1`, THE API SHALL roll back without modifying `inventory` or recording the idempotency key and return `409 {"error": "no_availability"}`. Unexpected Postgres errors SHALL return `500 {"error": "internal_error"}` with `Cache-Control: no-store`. |
| R5 | Idempotency keys SHALL be case-sensitive and scoped per `(user_id, idempotency_key)`. R2 input validation (steps 1–8) runs before the hold transaction, so R5 applies to requests that pass R2 (a replay whose `checkIn` is now `< today` UTC—for example, retried after UTC midnight—or a reused key with an R2-invalid payload fails R2 with `400 invalid_request` before R5 runs). Inside the hold transaction, BEFORE querying `holds` or locking `inventory`, THE API SHALL acquire `pg_advisory_xact_lock(hashtextextended($1, 0))` on the per-user key `fmt.Sprintf("hold:user:%d", userID)`. WHEN a `holds` row already exists for `(user_id, idempotency_key)` with identical `(room_type_id, check_in, check_out, guests)`, THE API SHALL NOT modify `inventory` and SHALL return `200 OK` with `{"data": Hold}` (reporting `status: "expired"` when `status == 'active'` and `expires_at <= Deps.Now().UTC()`), even if `0` rooms remain, the user already has 5 active holds (R15), or the hold has already expired (subject to passing R2). WHEN a `holds` row already exists for `(user_id, idempotency_key)` with any different `(room_type_id, check_in, check_out, guests)`, THE API SHALL NOT modify `inventory` and SHALL return `409 {"error": "idempotency_conflict", "details": {"field": "Idempotency-Key", "message": "this idempotency key was already used with different request parameters"}}`. Failed requests (`400`, `401`, `404`, `409 no_availability`, `409 too_many_holds`, `500`) SHALL NOT record an idempotency key. Two different users sending the same `Idempotency-Key` SHALL NOT collide. |
| R6 | (a) WHEN 100 concurrent authenticated `POST /holds` requests from distinct users with distinct `Idempotency-Key`s are released simultaneously via a barrier against real Postgres for the same `room_type_id` and 3-night stay whose bottleneck night has `total - booked = 1` (while other nights have more free rooms), **exactly 1** SHALL return `201 Created`, **exactly 99** SHALL return `409 {"error": "no_availability"}`, **zero** SHALL return `500` or fail with Postgres deadlock (`40P01`), `holds` SHALL contain 1 active row for that room type, and every night of the stay SHALL have `inventory.held == 1` and `held + booked <= total`. (b) WHEN 100 concurrent authenticated `POST /holds` requests from distinct users target a 3-night stay whose bottleneck night has `total - booked = 3`, **exactly 3** SHALL return `201 Created`, **exactly 97** SHALL return `409 {"error": "no_availability"}`, **zero** SHALL return `500`, `holds` SHALL contain 3 active rows, and every night of the stay SHALL have `inventory.held == 3`. |
| R7 | WHEN 40 concurrent authenticated `POST /holds` requests (from 40 distinct users with distinct `Idempotency-Key`s) target the same `room_type_id` (`total = 100, booked = 0`) across mixed overlapping stays (`[D, D+3)`, `[D+1, D+4)`, `[D+2, D+5)`, `[D, D+5)`), all 40 SHALL return `201 Created` with **zero** deadlocks (`40P01`) and **zero** `500` errors, and each night's `inventory.held` SHALL equal the exact number of holds covering that night. |
| R8 | WHEN 50 concurrent authenticated `POST /holds` requests from the same user with the **same `Idempotency-Key`** and identical payload target a room type with **only 1 free room** (`total = 1, booked = 0`), **exactly 1** SHALL return `201 Created`, **exactly 49** SHALL return `200 OK`, **zero** SHALL return `409` or `500`, all 50 responses SHALL return the identical `id`, `totalPrice`, `createdAt`, and `expiresAt`, `holds` SHALL contain 1 row, and every night of the stay SHALL have `inventory.held == 1`. |
| R9 | `GET /holds/{id}` SHALL sit behind `RequireAuth` (`Cache-Control: no-store`), validate `{id}` with `hotel.ParseID` (`^[1-9][0-9]{0,18}$` fitting `int64`, `1..9223372036854775807`, rejecting `0`, negative, leading zero, `+1`, non-digits, and overflow with `400 {"error": "invalid_request", "details": {"field": "id", "message": "must be a positive whole number, like 42"}}` before querying Postgres), and return `200 OK` with `{"data": Hold}` ONLY when `holds.user_id == Principal.UserID` (reporting `status: "expired"` immediately when `status == 'active'` and `expires_at <= Deps.Now().UTC()`, without mutating Postgres). WHEN `{id}` does not exist OR belongs to another user (including when the caller has `role = 'admin'`), THE API SHALL return `404 {"error": "not_found"}`. Unexpected Postgres errors SHALL return `500 {"error": "internal_error"}`. |
| R10 | `internal/hold` SHALL provide `ExpireHolds(ctx, now, batchSize)` (normalizing `batchSize <= 0` to `ExpiryBatchSize = 100`) that atomically transitions up to `batchSize` active holds with `expires_at <= now` (boundary `expires_at == now` IS expired) to `status = 'expired'` using `ORDER BY expires_at ASC, id ASC LIMIT $2 FOR UPDATE SKIP LOCKED` and decrements `inventory.held` across all covered nights in deterministic `(room_type_id ASC, night ASC)` lock order. `cmd/api` SHALL run a background expiry loop (`RunExpiry`, normalizing `batchSize <= 0` to `100` and `interval <= 0` to `15s`, running once immediately at startup, then every 15 seconds, draining batches until a batch expires fewer than `batchSize` holds or context cancels), sharing `cleanupCtx` and `wg` so it stops cleanly before `pool.Close()` even when `server.Serve` returns early. Under 5 concurrent `ExpireHolds` workers (`batchSize = 10`) sweeping 25 expired holds across multiple room types, the summed expired count SHALL be **exactly 25** with zero errors/deadlocks and `inventory.held == 0` on every night; under concurrent `ExpireHolds` and `POST /holds` (from distinct users) on the same room types, zero deadlocks (`40P01`) and zero `500`s SHALL occur and `inventory.held` SHALL equal the exact count of remaining `'active'` holds on every night. |
| R11 | Creating a hold SHALL immediately decrement `roomsLeft` by `1` on `GET /hotels/{id}` (flipping `available` to `false` and `totalPrice` to `null` when `roomsLeft` reaches `0`), exclude the hotel from `GET /hotels` when no room type fitting `guests` remains available, and produce `hold.totalPrice == availability.totalPrice` from `GET /hotels/{id}` before the hold. Expiring that hold via `ExpireHolds` SHALL restore `roomsLeft` on `GET /hotels/{id}`, make the hotel appear in `GET /hotels` again, and allow a new `POST /holds` with a fresh `Idempotency-Key` to succeed. Running `seed -reset` (`TRUNCATE hotels RESTART IDENTITY CASCADE`) SHALL clear `holds` along with `hotels`, `room_types`, and `inventory` while preserving `users` and `sessions` untouched (spec 008 R13). |
| R12 | Neither `Cookie`, `Set-Cookie`, `roomlock_session`, nor raw database error strings SHALL appear in HTTP response bodies, and neither `Cookie`, `Set-Cookie`, nor `roomlock_session` SHALL appear in structured `slog` logs across `POST /holds`, `GET /holds/{id}`, and the background expiry loop. |
| R13 | `api/openapi.yaml` SHALL bump `info.version` to `0.7.0`, document `POST /holds` (required `Idempotency-Key` header, `CreateHoldRequest`, `Hold`, `HoldResponse`, responses `200`, `201`, `400`, `401`, `404`, `409`, `500`) and `GET /holds/{id}` (`200`, `400`, `401`, `404`, `500`), both with `security: [{ sessionCookie: [] }]`, and extend `Error.error` with `no_availability`, `idempotency_conflict`, and `too_many_holds`. Redocly lint (`make lint-api`) SHALL pass with zero errors. `contract_test.go` SHALL cover every documented status of `POST /holds` (including all three `409` codes: `no_availability`, `idempotency_conflict`, and `too_many_holds`) and `GET /holds/{id}`, assert `info.version == "0.7.0"` in `TestContract_R13_HoldEndpoints`, and relax `TestContract_R15_AuthAndAdminEndpoints`'s hardcoded `"0.6.0"` version check so past-spec tests remain valid on version bumps. `web/src/lib/api/schema.ts` SHALL be regenerated in the same PR so `main`'s web job stays green. |
| R14 | Against a local API and Postgres 17 holding the default seed (500 hotels, ~136,000 `inventory` rows) plus 1,000 rows in `users`, 1,000 active `sessions`, and 1,000 historical `expired` rows in `holds`, with `room_type_id = 1`'s `inventory` rows for `[today+7, today+10)` set to `total = 100, held = 0, booked = 0` (because `cmd/seed` caps `inventory.total` at 20): (a) `POST /holds` (`roomTypeId: 1`, 3-night stay `[today+7, today+10)`, `guests: 2`, distinct `Idempotency-Key` per request, rotating across 55 distinct active user `roomlock_session` cookies from the 1,000 seeded sessions so every request creates a hold without hitting R15's 5-hold cap; 5 uncounted warm-up requests, then 50 sequential requests, all returning `201 Created`) SHALL complete with **p95 < 25 ms**; (b) `GET /holds/{id}` (fetching the last hold created in part (a) with its owning user's `roomlock_session` cookie; 5 uncounted warm-up requests, then 100 sequential requests, all returning `200 OK`) SHALL complete with **p95 < 15 ms**. |
| R15 | Each user SHALL have at most **5** active, unexpired holds at once (`MaxActiveHoldsPerUser = 5`), counted inside the per-user advisory-locked `CreateHold` transaction (`status = 'active' AND expires_at > now`) after the R5 idempotency check and before R4 `room_types`/`inventory` checks. WHEN a fresh `POST /holds` would exceed 5 active, unexpired holds for that user, THE API SHALL roll back without locking or modifying `inventory` and without recording an idempotency key, returning `409 {"error": "too_many_holds"}` with `Cache-Control: no-store`. Matching idempotent replays (R5) SHALL still return `200 OK` even when the user already has 5 active holds. Holds with `expires_at <= now` SHALL NOT count toward the limit (even before `ExpireHolds` runs). WHEN 20 concurrent authenticated `POST /holds` requests from the **same user** with distinct `Idempotency-Key`s target a room type with sufficient free inventory (`>= 20`), **exactly 5** SHALL return `201 Created`, **exactly 15** SHALL return `409 {"error": "too_many_holds"}`, **zero** SHALL return `500`, and `holds` SHALL contain 5 active rows for that user. |

### Edge cases and failure modes

- **Unauthenticated requests:** Missing, empty, repeated (`> 1`), malformed, unknown, or expired `roomlock_session` cookies fail at `RequireAuth` with `401 {"error": "unauthorized"}` and `Cache-Control: no-store` before `Idempotency-Key` or JSON body validation runs (R2, R9).
- **Repeated, missing, empty, padded, or oversized `Idempotency-Key`:** Missing header, two `Idempotency-Key` headers, `""`, `"   "`, `" key-1"` (leading space), `"key with space"`, non-ASCII bytes, or a 129-byte key all fail step (1) with `400 invalid_request` (`field: "Idempotency-Key"`). A 1-byte key (`"a"`) and a 128-byte key of `[A-Za-z0-9._:-]` pass. Keys are case-sensitive (`"Key-1"` and `"key-1"` are distinct) (R2, R5).
- **Repeated `Content-Type`, oversized body, invalid UTF-8, mass assignment, wrong JSON types, or trailing tokens:** Two `Content-Type` headers fail step (2); bodies `> 4,096` bytes, raw invalid UTF-8 bytes, empty body, `null`, `[]`, unknown fields (such as `status`, `userId`, `totalPrice`, `expiresAt`), wrong JSON types (`{"roomTypeId": "7"}`, `{"roomTypeId": 7.5}`, `{"roomTypeId": 1e2}`, `{"roomTypeId": 9223372036854775808}`, `{"guests": "2"}`, `{"checkIn": 20270110}`), or trailing JSON tokens fail step (3) with `400 invalid_request` (`field: "body"`). Duplicate JSON keys follow Go `encoding/json` last-key-wins semantics and lone UTF-16 surrogates (`\uD800`) become `U+FFFD` (same standard behavior as spec 008) (R2).
- **Missing or `null` body fields and boundary values:** Missing or `null` `roomTypeId`, `roomTypeId <= 0` fail step (4); missing/`null`/`""`/malformed/impossible `checkIn` (`"2027-02-30"`, `" 2027-01-10"`) fail step (5); same for `checkOut` at step (6); `checkIn == today` (UTC) is allowed, `checkIn == today - 1` fails step (7) (`field: "checkIn"`), `checkOut == checkIn` fails step (7) (`field: "checkOut"`), 30 nights is allowed, 31 nights fails step (7) (`field: "checkOut"`); missing/`null` `guests`, `guests = 0`, or `guests = 11` fail step (8) (`field: "guests"`) (R2).
- **Query parameters on `POST /holds` and `GET /holds/{id}`:** Neither endpoint declares query parameters; stray query parameters are ignored, matching `POST /auth/signup`, `POST /auth/login`, and `GET /auth/me`.
- **Idempotency key reused with different parameters:** When a request passes R2 validation and reuses an existing `(user_id, Idempotency-Key)` with a different `roomTypeId`, `checkIn`, `checkOut`, or `guests`, it returns `409 idempotency_conflict` (`field: "Idempotency-Key"`) without touching `inventory`, even if the original hold has already expired (if the payload itself fails R2—such as `guests: 11` or `checkIn < today` UTC—R2 returns `400 invalid_request` before R5 runs) (R2, R5).
- **Idempotency key reused after a failure:** If a request fails with `400` (including `guests > capacity`), `404` (unknown `roomTypeId`), `409 no_availability`, `409 too_many_holds`, or `500`, the transaction rolls back and stores no hold; retrying the same `Idempotency-Key` later (after fixing the request, after another guest's hold expires, or after one of the user's own holds expires) is treated as a fresh attempt (R4, R5, R15).
- **Idempotency key reused after expiry (identical parameters):** Because expired rows stay in `holds`, replaying the same `(user_id, Idempotency-Key)` with identical parameters returns `200 OK` with the original hold (`status: "expired"`) rather than creating a second hold—provided the request still passes R2 validation (if `checkIn` was "today" and the retry arrives after UTC midnight so `checkIn < today` UTC, R2 step (7) returns `400 invalid_request` before R5 runs) (R2, R5).
- **Cross-user `Idempotency-Key`:** User A and User B sending the exact same `Idempotency-Key` (for example, `"hold-1"`) are isolated by `UNIQUE (user_id, idempotency_key)` and by the per-user advisory lock key `"hold:user:<user_id>"` (R5).
- **Per-user active-hold cap (`409 too_many_holds`):** A user may hold at most 5 active, unexpired holds at once (`status = 'active' AND expires_at > now`). A 6th fresh `POST /holds` returns `409 {"error": "too_many_holds"}` without locking `inventory` or recording the key. Replaying any of the user's existing keys still returns `200 OK` even at 5 active holds, and once any hold reaches `expires_at <= now` (even before `ExpireHolds` sweeps it), it no longer counts toward the 5-hold limit (R5, R15).
- **Missing inventory rows on one night of a multi-night stay:** If a 3-night stay has `inventory` rows for nights 1 and 2 but no row for night 3, `len(lockedRows) == 2 != 3` rolls back and returns `409 no_availability`—matching `GET /hotels` and `GET /hotels/{id}` (R4, R11).
- **Bottleneck night vs non-bottleneck nights:** If nights 1 and 3 have 5 rooms free and night 2 has 0 rooms free, the entire hold fails with `409 no_availability` and nights 1 and 3 are NOT incremented (R3, R4, R6).
- **Hold expiry boundary (`expires_at == now`) and sweeper lag:** At `now == expires_at`, `GET /holds/{id}` and idempotent `POST /holds` replays immediately report `status: "expired"` without mutating Postgres, and the next `ExpireHolds` sweep (within 15 seconds) transitions the DB row to `'expired'` and decrements `inventory.held`. Returning inventory to `GET /hotels`, `GET /hotels/{id}`, and `POST /holds` happens on the sweeper tick (R9, R10).
- **User deletion while holds exist:** `holds.user_id` uses `ON DELETE RESTRICT`, so deleting a user who has holds fails with SQLSTATE `23503` instead of silently deleting holds without decrementing `inventory.held`. Deleting a user with no holds (as in spec 008's tests) still succeeds (R1).
- **Rolling deploy with two API pods:** During a Kubernetes rolling update (`maxSurge: 1`), two pods run the 15-second expiry loop concurrently; `FOR UPDATE SKIP LOCKED` ensures each pod claims disjoint expired holds and deterministic `(room_type_id ASC, night ASC)` inventory locking prevents deadlocks (R10).
- **Database down:** `POST /holds` and `GET /holds/{id}` return `500 {"error": "internal_error"}` with `Cache-Control: no-store` and no internal details; the expiry loop logs the error and retries on the next 15-second tick without crashing the API process (R4, R9, R10, R12).
- **Zero-downtime staging rollout:** Migration `000004` only adds a new table (`holds`) and indexes; the previously running API pod does not query `holds` and stays healthy during the rolling update.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: every input (`roomlock_session` cookie, `Idempotency-Key`, `Content-Type`, JSON body, `roomTypeId`, `checkIn`, `checkOut`, `guests`, and `GET /holds/{id}` path `{id}`) specifies empty, repeated, malformed, oversized, and boundary behavior plus the exact check order when several fail at once (R2, R4, R5, R9, R15).
- [x] P4: R14 names the exact requests (`POST /holds`, `GET /holds/{id}`), dataset (default 500-hotel seed + 1,000 users + 1,000 active sessions + 1,000 historical expired holds on local API + Postgres 17), warm-up (5 uncounted requests), and measured counts (50 and 100 sequential requests); R6, R7, R8, R10, and R15 fix exact concurrency counts and batch sizes.

### Assumptions

- One hold reserves **1 room** of the requested `roomTypeId` for `[checkIn, checkOut)` accommodating `guests` (`1 <= guests <= room_types.capacity`), matching search (002/003) and hotel detail (004).
- `inventory` rows are pre-populated by the catalog/seed; `POST /holds` never inserts or deletes `inventory` rows.
- Expired holds remain in the `holds` table (no purge job in 009) so idempotent replays never double-hold and spec 010 can evolve the hold lifecycle cleanly.
- A 15-second maximum delay between `expires_at` and releasing `inventory.held` back to search/detail is acceptable; `GET /holds/{id}` reports `status: "expired"` immediately at `expires_at <= now`.
- Local dev containers may run Postgres 16 while Docker Compose and staging run `postgres:17-alpine`; all SQL used here (`FOR UPDATE SKIP LOCKED`, `AS MATERIALIZED`, `hashtextextended`, partial indexes) behaves identically on PostgreSQL 16 and 17.

## 6. Design

### 6.1 Migration (`api/migrations/000004_room_holds.{up,down}.sql`)

`000004_room_holds.up.sql`:

```sql
-- Spec 009 R1: room holds with per-user idempotency and active-hold expiry index.

CREATE TABLE holds (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id         BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    room_type_id    BIGINT NOT NULL REFERENCES room_types (id) ON DELETE CASCADE,
    check_in        DATE NOT NULL,
    check_out       DATE NOT NULL,
    guests          SMALLINT NOT NULL CHECK (guests BETWEEN 1 AND 10),
    total_price     NUMERIC(12, 2) NOT NULL CHECK (total_price >= 0),
    status          TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired')),
    idempotency_key TEXT NOT NULL CHECK (octet_length(idempotency_key) BETWEEN 1 AND 128),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    CHECK (check_out > check_in),
    CHECK (check_out - check_in <= 30),
    CHECK (expires_at > created_at),
    CONSTRAINT holds_user_idempotency_key_uniq UNIQUE (user_id, idempotency_key)
);

-- Keeps the 15-second expiry sweeper on a tiny index of active holds only.
CREATE INDEX holds_active_expires_at_idx
    ON holds (expires_at, id)
    WHERE status = 'active';
```

`000004_room_holds.down.sql`:

```sql
DROP TABLE IF EXISTS holds;
```

Foreign-key and index semantics:
- `user_id REFERENCES users (id) ON DELETE RESTRICT`: blocks deleting a user who has holds, preventing leaked `inventory.held` counts. `holds_user_idempotency_key_uniq (user_id, idempotency_key)` already provides a `user_id`-leading index for both this foreign-key check and R15's per-user active-hold `COUNT(*)`, so no separate `holds_user_id_idx` is added in 009 (spec 010 can add a user-history listing index when "My trips" lands).
- `room_type_id REFERENCES room_types (id) ON DELETE CASCADE`: keeps `TRUNCATE hotels RESTART IDENTITY CASCADE` (`seed -reset`) working automatically—cascading to `room_types`, `inventory`, and `holds` while preserving `users` and `sessions`.

### 6.2 Null handling (P3)

| Value | Can be NULL or missing? | Go representation | JSON / HTTP output |
| --- | --- | --- | --- |
| `holds.id`, `user_id`, `room_type_id`, `guests`, `total_price`, `status`, `idempotency_key` | No (`NOT NULL` in `000004`) | `int64`, `int64`, `int64`, `int`, `string` (from `total_price::text AS total_price_text`), `Status` (`string`), `string` | All `Hold` fields present (`user_id` and `idempotency_key` never serialized) |
| `room_types.hotel_id` (from `JOIN room_types`) | No (`NOT NULL`, enforced by FK) | `int64` | `hotelId` integer always present |
| `holds.check_in`, `check_out` (`DATE`) | No (`NOT NULL`) | `time.Time` (UTC midnight from `pgx`) | `checkIn`, `checkOut` formatted as `"2006-01-02"` (`YYYY-MM-DD`); `nights` as `int` (`check_out - check_in`) |
| `holds.created_at`, `expires_at` (`TIMESTAMPTZ`) | No (`NOT NULL`) | `time.Time` (normalized with `.UTC()`, truncated to `time.Second` on insert) | RFC 3339 UTC `Z` strings (`time.RFC3339`) |
| `CreateHoldRequest` fields (`roomTypeId`, `checkIn`, `checkOut`, `guests`) | Missing or JSON `null` in client input | Pointer fields `*int64`, `*string`, `*string`, `*int` in HTTP decode struct | Nil pointers fail steps (4)–(8) with `400 invalid_request` on the specific field |
| `Error.details` | Optional (present on `400` and `409 idempotency_conflict`; absent on `401`, `404`, `409 no_availability`, `409 too_many_holds`, `500`) | `*FieldError` with `json:"details,omitempty"` | Omitted when `nil`; `{"field":"...","message":"..."}` when set |
| Missing `room_types` row, missing `holds` row, or another user's hold (`pgx.ErrNoRows`) | Missing at runtime | `ErrNotFound` | `404 {"error": "not_found"}`, never nil dereference |
| `CreateHold` active-hold count & `ExpireHolds` counts (`expired_holds`, `updated_nights`) | No (`COUNT(*)` returns `0` on zero matching rows / empty CTE) | `int` | Used internally or returned to Go caller/logger; never NULL |

### 6.3 Package layout (`api/internal/hold`, `api/internal/hotel`)

1. **`api/internal/hotel/hotel.go`:** Export `ParseStay(checkIn, checkOut string, today time.Time) (Stay, error)` (wrapping the existing `parseStay` helper). Existing search and detail callers and tests remain unchanged.
2. **New domain package `api/internal/hold`:**
   - `hold.go`:
     - Constants: `HoldTTL = 10 * time.Minute`, `ExpiryInterval = 15 * time.Second`, `ExpiryBatchSize = 100`, `MaxGuests = 10`, `MaxIdempotencyKeyBytes = 128`, `MaxActiveHoldsPerUser = 5`.
     - Types: `Status` (`StatusActive = "active"`, `StatusExpired = "expired"`), `Hold` (`ID`, `HotelID`, `RoomTypeID`, `CheckIn`, `CheckOut`, `Nights`, `Guests`, `TotalPrice`, `Status`, `CreatedAt`, `ExpiresAt`), `CreateInput` (`UserID`, `RoomTypeID`, `CheckIn`, `CheckOut`, `Guests`, `IdempotencyKey`), `CreateResult` (`Hold`, `Created bool`).
     - Sentinel errors: `ErrNotFound`, `ErrCapacityExceeded`, `ErrNoAvailability`, `ErrIdempotencyConflict`, `ErrTooManyHolds`.
     - `EffectiveStatus(status Status, expiresAt, now time.Time) Status`: returns `StatusExpired` when `status == StatusActive && !expiresAt.After(now)`, otherwise `status`.
   - `validate.go`:
     - `ValidateIdempotencyKey(raw string) error`: rejects empty, `> 128` bytes, or any byte outside `[A-Za-z0-9._:-]` (no trimming).
     - `ValidateCreateInput(roomTypeID *int64, checkIn, checkOut *string, guests *int, today time.Time)` returning a structured `*ValidationError{Field, Message}` in the exact R2 order: (4) `roomTypeId` (`roomTypeID == nil || *roomTypeID < 1`), then maps `nil` `checkIn`/`checkOut` pointers to `""` (`ci`, `co`) and calls `hotel.ParseStay(ci, co, today.UTC())` so (5) `checkIn` format is validated before (6) `checkOut` format even when `checkIn` is malformed and `checkOut` is missing/`null`, followed by (7) stay range (`checkIn < today`, `checkOut <= checkIn`, `nights > 30`), and finally (8) `guests` (`guests == nil || *guests < 1 || *guests > MaxGuests`).
   - `repository.go`: `Repository` backed by `*pgxpool.Pool` (every `TIMESTAMPTZ` scan normalizes `.UTC()`):
     - **`CreateHold(ctx context.Context, in CreateInput, now time.Time) (CreateResult, error)`** runs inside one `pgx.BeginFunc` (`READ COMMITTED`) transaction:
       1. Serialize same-user callers before reading `holds` or locking `inventory`, passing a single pre-formatted Go string `fmt.Sprintf("hold:user:%d", in.UserID)` as `$1` (so Postgres infers `$1` as `text` cleanly under `pgx/v5`):
          ```sql
          SELECT pg_advisory_xact_lock(hashtextextended($1, 0))
          ```
          This serializes both concurrent same-key replays (R8) and concurrent distinct-key hold attempts from the same user (R15) without blocking different users.
       2. Check for an existing hold with `(user_id, idempotency_key)`:
          ```sql
          SELECT h.id, rt.hotel_id, h.room_type_id, h.check_in, h.check_out,
                 (h.check_out - h.check_in)::int AS nights, h.guests,
                 h.total_price::text AS total_price_text, h.status,
                 h.created_at, h.expires_at
          FROM holds h
          JOIN room_types rt ON rt.id = h.room_type_id
          WHERE h.user_id = $1 AND h.idempotency_key = $2
          ```
          If found: compare `(room_type_id, check_in, check_out, guests)` against `in`. If identical, apply `EffectiveStatus(h.Status, h.ExpiresAt, nowUTC)` and return `CreateResult{Hold: h, Created: false}, nil`. If any field differs, return `ErrIdempotencyConflict`.
       3. Enforce the per-user active-hold cap (R15) before touching `room_types` or locking `inventory`:
          ```sql
          SELECT COUNT(*)::int
          FROM holds
          WHERE user_id = $1
            AND status = 'active'
            AND expires_at > $2
          ```
          (`$2 = nowUTC`). If `activeCount >= MaxActiveHoldsPerUser` → return `ErrTooManyHolds` (transaction rolls back cleanly without locking `inventory` or recording an idempotency key).
       4. Verify `room_types` exists and fits `guests`:
          ```sql
          SELECT hotel_id, capacity FROM room_types WHERE id = $1
          ```
          On `pgx.ErrNoRows` → `ErrNotFound`. If `in.Guests > capacity` → `ErrCapacityExceeded`.
       5. Lock all `inventory` rows for the stay in deterministic primary-key order:
          ```sql
          SELECT night, total, held, booked
          FROM inventory
          WHERE room_type_id = $1
            AND night >= $2
            AND night <  $3
          ORDER BY room_type_id ASC, night ASC
          FOR UPDATE
          ```
          Check `len(rows) == expectedNights` AND every row has `total - held - booked >= 1`. If not → return `ErrNoAvailability` (transaction rolls back cleanly).
       6. Increment `inventory.held` on the already-locked rows and assert `RowsAffected() == int64(expectedNights)`:
          ```sql
          UPDATE inventory
          SET held = held + 1
          WHERE room_type_id = $1
            AND night >= $2
            AND night <  $3
          ```
       7. Insert the `holds` row with `createdAt := now.UTC().Truncate(time.Second)`, `expiresAt := createdAt.Add(HoldTTL)`, and exact Postgres `SUM(price)`:
          ```sql
          INSERT INTO holds (
              user_id, room_type_id, check_in, check_out, guests,
              total_price, status, idempotency_key, created_at, expires_at
          )
          VALUES (
              $1, $2, $3, $4, $5,
              (SELECT SUM(price) FROM inventory
               WHERE room_type_id = $2 AND night >= $3 AND night < $4),
              'active', $6, $7, $8
          )
          RETURNING id, total_price::text AS total_price_text, status, created_at, expires_at
          ```
       8. Commit and return `CreateResult{Hold: h, Created: true}, nil`.
     - **`GetHold(ctx context.Context, id, userID int64, now time.Time) (Hold, error)`**:
       ```sql
       SELECT h.id, rt.hotel_id, h.room_type_id, h.check_in, h.check_out,
              (h.check_out - h.check_in)::int AS nights, h.guests,
              h.total_price::text AS total_price_text, h.status,
              h.created_at, h.expires_at
       FROM holds h
       JOIN room_types rt ON rt.id = h.room_type_id
       WHERE h.id = $1 AND h.user_id = $2
       ```
       Maps `pgx.ErrNoRows` to `ErrNotFound`; normalizes timestamps with `.UTC()`; computes `h.Status = EffectiveStatus(h.Status, h.ExpiresAt, now.UTC())`.
     - **`ExpireHolds(ctx context.Context, now time.Time, batchSize int) (int, error)`**:
       Normalizes `batchSize <= 0` to `ExpiryBatchSize` (`100`) before querying, then runs one atomic statement in a transaction (`pgx.BeginFunc`):
       ```sql
       WITH expired AS (
           SELECT id
           FROM holds
           WHERE status = 'active'
             AND expires_at <= $1
           ORDER BY expires_at ASC, id ASC
           LIMIT $2
           FOR UPDATE SKIP LOCKED
       ),
       marked AS (
           UPDATE holds h
           SET status = 'expired'
           FROM expired e
           WHERE h.id = e.id
           RETURNING h.id, h.room_type_id, h.check_in, h.check_out
       ),
       decrements AS (
           SELECT m.room_type_id,
                  gs::date AS night,
                  COUNT(*)::int AS release_count
           FROM marked m
           CROSS JOIN LATERAL generate_series(m.check_in, m.check_out - 1, INTERVAL '1 day') AS gs
           GROUP BY m.room_type_id, gs::date
       ),
       locked_inv AS MATERIALIZED (
           SELECT i.room_type_id, i.night, d.release_count
           FROM inventory i
           JOIN decrements d
             ON d.room_type_id = i.room_type_id AND d.night = i.night
           ORDER BY i.room_type_id ASC, i.night ASC
           FOR UPDATE OF i
       ),
       released AS (
           UPDATE inventory i
           SET held = i.held - l.release_count
           FROM locked_inv l
           WHERE i.room_type_id = l.room_type_id AND i.night = l.night
           RETURNING i.room_type_id
       )
       SELECT (SELECT COUNT(*)::int FROM marked) AS expired_holds,
              (SELECT COUNT(*)::int FROM released) AS updated_nights
       ```
       Returns `expired_holds`.
   - `expiry.go`:
     - `RunExpiry(ctx context.Context, expirer Expirer, interval time.Duration, batchSize int, now func() time.Time, logger *slog.Logger)`:
       Normalizes `interval <= 0` to `ExpiryInterval` (`15s`) and `batchSize <= 0` to `ExpiryBatchSize` (`100`) so `time.NewTicker` never panics and the drain loop can never spin on `0 < 0`. Runs one drain cycle immediately at startup (matching spec 008's session cleanup lesson so frequent redeploys never postpone expiry), then on every `interval` tick until `ctx.Done()`. Each drain cycle loops `ExpireHolds(ctx, now().UTC(), batchSize)` until `expired < batchSize`, an error occurs (logged only when `ctx.Err() == nil`, matching `auth.RunSessionCleanup`, and retried on the next tick), or `ctx` cancels.

```mermaid
sequenceDiagram
    participant C as Client (cookie + Idempotency-Key)
    participant API as Go API (POST /holds)
    participant PG as Postgres 17 (READ COMMITTED)

    C->>API: POST /holds (roomTypeId, checkIn, checkOut, guests)
    API->>API: RequireAuth + R2 validation (steps 1..8)
    API->>PG: BEGIN
    API->>PG: pg_advisory_xact_lock(hashtextextended("hold:user:" || user_id, 0))
    API->>PG: SELECT hold WHERE (user_id, key)
    alt Existing hold found
        PG-->>API: existing hold
        alt Same parameters
            API->>PG: COMMIT
            API-->>C: 200 OK (existing Hold)
        else Different parameters
            API->>PG: ROLLBACK
            API-->>C: 409 idempotency_conflict
        end
    else Fresh key
        API->>PG: SELECT COUNT(*) FROM holds WHERE user_id = $1 AND status = 'active' AND expires_at > $2
        alt active_holds >= 5
            API->>PG: ROLLBACK
            API-->>C: 409 too_many_holds
        else active_holds < 5
            API->>PG: SELECT hotel_id, capacity FROM room_types WHERE id = $1
            API->>PG: SELECT night, total, held, booked FROM inventory ... ORDER BY room_type_id, night FOR UPDATE
            alt Every night present and total - held - booked >= 1
                API->>PG: UPDATE inventory SET held = held + 1 ...
                API->>PG: INSERT INTO holds (..., total_price = SUM(price), expires_at = created_at + 10m)
                API->>PG: COMMIT
                API-->>C: 201 Created (new Hold)
            else Missing night or 0 free
                API->>PG: ROLLBACK
                API-->>C: 409 no_availability
            end
        end
    end
```

### 6.4 HTTP layer and server wiring (`api/internal/httpapi`, `api/cmd/api`)

- **`Deps` (`api/internal/httpapi/router.go`)** gains `Holds HoldService`.
- **Routes in `NewRouter(d Deps)`:**
  ```go
  r.Route("/holds", func(r chi.Router) {
      r.Use(noStore, requireAuth)
      r.Post("/", createHold(logger, d.Holds, d.Now))
      r.Get("/{id}", getHold(logger, d.Holds, d.Now))
  })
  ```
  Existing public routes (`/healthz`, `/readyz`, `/hotels`, `/hotels/{id}`) and `/auth`, `/admin` routes stay unchanged.
- **Strict JSON helper (`decodeJSONObject`)**: generalize the strict decoder from `api/internal/httpapi/auth.go` (checks `len(Content-Type) == 1` with `application/json`, `http.MaxBytesReader(w, r.Body, 4096)`, `utf8.Valid(b)`, leading `'{'`, `DisallowUnknownFields()`, single JSON value) so both auth and hold handlers reuse the exact same battle-tested parser.
- **`POST /holds` handler (`api/internal/httpapi/holds.go`)**:
  - Reads `Principal` from context (guaranteed by `RequireAuth`).
  - Step (1): validates `r.Header.Values("Idempotency-Key")` (must have length 1 and pass `hold.ValidateIdempotencyKey`).
  - Steps (2)–(3): decodes JSON object into `struct { RoomTypeID *int64; CheckIn *string; CheckOut *string; Guests *int }` via `decodeJSONObject`.
  - Captures `now := d.Now().UTC()` once per request so stay validation and `CreateHold` observe the same instant.
  - Steps (4)–(8): calls `hold.ValidateCreateInput(..., now)`.
  - Calls `d.Holds.CreateHold(ctx, input, now)`:
    - `ErrIdempotencyConflict` → `409 {"error": "idempotency_conflict", "details": {"field": "Idempotency-Key", "message": "this idempotency key was already used with different request parameters"}}`.
    - `ErrTooManyHolds` → `409 {"error": "too_many_holds"}`.
    - `ErrNotFound` → `404 {"error": "not_found"}`.
    - `ErrCapacityExceeded` → `400 {"error": "invalid_request", "details": {"field": "guests", "message": "exceeds room type capacity"}}`.
    - `ErrNoAvailability` → `409 {"error": "no_availability"}`.
    - Other error → logs `"err"` (never cookie/token) and returns `500 {"error": "internal_error"}`.
    - Success: `201 Created` when `res.Created` is `true`, `200 OK` when `res.Created` is `false`, body `{"data": toHoldJSON(res.Hold)}`.
- **`GET /holds/{id}` handler (`api/internal/httpapi/holds.go`)**:
  - Reads `Principal` from context.
  - Validates `chi.URLParam(r, "id")` via `hotel.ParseID`; on error returns `400` via `writeValidationError` (`field: "id"`).
  - Calls `d.Holds.GetHold(ctx, id, p.UserID, d.Now().UTC())`:
    - `ErrNotFound` → `404 {"error": "not_found"}`.
    - Other error → logs `"id"` and `"err"` and returns `500 {"error": "internal_error"}`.
    - Success → `200 OK` with `{"data": toHoldJSON(h)}`.
- **`api/cmd/api/main.go`**:
  Constructs `holds := hold.NewRepository(pool)`, passes `Holds: holds` into `httpapi.Deps`, and launches the hold expiry goroutine inside the existing `cleanupCtx` + `wg` block:
  ```go
  wg.Add(1)
  go func() {
      defer wg.Done()
      hold.RunExpiry(cleanupCtx, holds, hold.ExpiryInterval, hold.ExpiryBatchSize, time.Now, logger)
  }()
  ```
  Because `defer pool.Close()`, `defer wg.Wait()`, and `defer cancelCleanup()` run in LIFO order, both cleanup loops always stop before `pool.Close()`, even if `server.Serve` fails before a signal arrives.

### 6.5 Consistency with search and hotel detail

Spec 004 noted that search (`api/internal/hotel/repository.go`) and hotel detail (`api/internal/hotel/detail.go`) hold two copies of the availability rule (`i.total - i.held - i.booked > 0`). Because `POST /holds` increments `inventory.held` and `ExpireHolds` decrements `inventory.held` inside Postgres transactions, **neither hotel query needs to change**: both queries read `inventory.held` directly and always agree with each other and with holds.

### 6.6 Prototype against PostgreSQL + seed data (P1)

Run on 2026-12-11 against local PostgreSQL 16.4 after applying `000001_init.up.sql`, `000002_photos_and_perks.up.sql`, `000003_auth_sessions.up.sql`, the `000004_room_holds.up.sql` statements above, and seeding with `go run ./cmd/seed -hotels-per-city 50 -days 90 -seed 42` (`500 hotels`, `1,509 room_types`, `135,810 inventory` rows):

```sql
-- 1. Hotel 1 availability before hold (same query as GET /hotels/1, [today+7, today+10), guests=2)
WITH stay_dates AS (
    SELECT (now() AT TIME ZONE 'UTC')::date + 7 AS ci,
           (now() AT TIME ZONE 'UTC')::date + 10 AS co
),
rooms AS (
    SELECT rt.id, rt.hotel_id, rt.name, rt.capacity, rt.base_price,
           COUNT(i.night) FILTER (WHERE i.total - i.held - i.booked > 0) = 3 AS available,
           MIN(i.total - i.held - i.booked) AS min_free,
           SUM(i.price) AS stay_total
    FROM room_types rt
    CROSS JOIN stay_dates d
    LEFT JOIN inventory i ON i.room_type_id = rt.id
                         AND i.night >= d.ci AND i.night < d.co
    WHERE rt.hotel_id = 1 AND rt.capacity >= 2
    GROUP BY rt.id
)
SELECT id, hotel_id, name, capacity, available,
       CASE WHEN available THEN COALESCE(min_free, 0) ELSE 0 END AS rooms_left,
       CASE WHEN available THEN stay_total::text END AS total_price_text
FROM rooms
ORDER BY available DESC, CASE WHEN available THEN stay_total END NULLS LAST, base_price, id;
```

```
 id | hotel_id |      name       | capacity | available | rooms_left | total_price_text
----+----------+-----------------+----------+-----------+------------+------------------
  1 |        1 | Standard Double |        2 | t         |          1 | 6732.00
(1 row)
```

```sql
-- 2. Create hold transaction for room_type_id = 1, [today+7, today+10)
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('1:req-001', 0));
SELECT night, total, held, booked, price::text AS price_text
FROM inventory
WHERE room_type_id = 1
  AND night >= (now() AT TIME ZONE 'UTC')::date + 7
  AND night <  (now() AT TIME ZONE 'UTC')::date + 10
ORDER BY room_type_id ASC, night ASC
FOR UPDATE;

UPDATE inventory
SET held = held + 1
WHERE room_type_id = 1
  AND night >= (now() AT TIME ZONE 'UTC')::date + 7
  AND night <  (now() AT TIME ZONE 'UTC')::date + 10;

INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
VALUES (
    1, 1,
    (now() AT TIME ZONE 'UTC')::date + 7,
    (now() AT TIME ZONE 'UTC')::date + 10,
    2,
    (SELECT SUM(price) FROM inventory
     WHERE room_type_id = 1
       AND night >= (now() AT TIME ZONE 'UTC')::date + 7
       AND night <  (now() AT TIME ZONE 'UTC')::date + 10),
    'active', 'req-001',
    date_trunc('second', now()),
    date_trunc('second', now()) + interval '10 minutes'
)
RETURNING id, user_id, room_type_id, check_in, check_out, (check_out - check_in) AS nights,
          guests, total_price::text AS total_price_text, status;
COMMIT;
```

```
   night    | total | held | booked | price_text
------------+-------+------+--------+------------
 2026-12-18 |     3 |    0 |      0 | 2376.00
 2026-12-19 |     3 |    0 |      2 | 2376.00
 2026-12-20 |     3 |    0 |      0 | 1980.00
(3 rows)

UPDATE 3
 id | user_id | room_type_id |  check_in  | check_out  | nights | guests | total_price_text | status
----+---------+--------------+------------+------------+--------+--------+------------------+--------
  1 |       1 |            1 | 2026-12-18 | 2026-12-21 |      3 |      2 | 6732.00          | active
(1 row)
```

`hold.total_price` (`6732.00`) matches `GET /hotels/1`'s `total_price_text` (`6732.00`) exactly. Immediately after commit, both `GET /hotels/1` and `GET /hotels` reflect the held room:

```sql
-- 2b. GET /hotels/1 availability after hold (rooms_left decremented 1 -> 0)
WITH stay_dates AS (
    SELECT (now() AT TIME ZONE 'UTC')::date + 7 AS ci,
           (now() AT TIME ZONE 'UTC')::date + 10 AS co
),
rooms AS (
    SELECT rt.id, rt.name,
           COUNT(i.night) FILTER (WHERE i.total - i.held - i.booked > 0) = 3 AS available,
           MIN(i.total - i.held - i.booked) AS min_free,
           SUM(i.price) AS stay_total
    FROM room_types rt
    CROSS JOIN stay_dates d
    LEFT JOIN inventory i ON i.room_type_id = rt.id
                         AND i.night >= d.ci AND i.night < d.co
    WHERE rt.id = 1
    GROUP BY rt.id
)
SELECT id, name, available,
       CASE WHEN available THEN COALESCE(min_free, 0) ELSE 0 END AS rooms_left,
       CASE WHEN available THEN stay_total::text END AS total_price_text
FROM rooms;
```

```
 id |      name       | available | rooms_left | total_price_text
----+-----------------+-----------+------------+------------------
  1 | Standard Double | f         |          0 |
(1 row)
```

```sql
-- 2c. GET /hotels search query for hotel 1 before vs after holding room_type_id = 1
SELECT h.id, h.name, COUNT(*) AS bookable_room_types
FROM hotels h
JOIN room_types rt ON rt.hotel_id = h.id AND rt.capacity >= 2
JOIN (
    SELECT i.room_type_id, COUNT(*) AS free_nights
    FROM inventory i
    WHERE i.night >= (now() AT TIME ZONE 'UTC')::date + 7
      AND i.night <  (now() AT TIME ZONE 'UTC')::date + 10
      AND i.total - i.held - i.booked > 0
    GROUP BY i.room_type_id
) s ON s.room_type_id = rt.id AND s.free_nights = 3
WHERE h.id = 1
GROUP BY h.id;
```

```
-- Before hold:
 id |           name            | bookable_room_types
----+---------------------------+---------------------
  1 | Harbour Bangkok Residence |                   1
(1 row)

-- After hold:
 id | name | bookable_room_types
----+------+---------------------
(0 rows)
```

```sql
-- 3. ExpireHolds plan with 1,000 historical expired holds + 1 active expired hold (verifies partial index + LockRows order)
EXPLAIN (ANALYZE, COSTS OFF)
WITH expired AS (
    SELECT id
    FROM holds
    WHERE status = 'active'
      AND expires_at <= now()
    ORDER BY expires_at ASC, id ASC
    LIMIT 100
    FOR UPDATE SKIP LOCKED
),
marked AS (
    UPDATE holds h
    SET status = 'expired'
    FROM expired e
    WHERE h.id = e.id
    RETURNING h.id, h.room_type_id, h.check_in, h.check_out
),
decrements AS (
    SELECT m.room_type_id,
           gs::date AS night,
           COUNT(*)::int AS release_count
    FROM marked m
    CROSS JOIN LATERAL generate_series(m.check_in, m.check_out - 1, INTERVAL '1 day') AS gs
    GROUP BY m.room_type_id, gs::date
),
locked_inv AS MATERIALIZED (
    SELECT i.room_type_id, i.night, d.release_count
    FROM inventory i
    JOIN decrements d
      ON d.room_type_id = i.room_type_id AND d.night = i.night
    ORDER BY i.room_type_id ASC, i.night ASC
    FOR UPDATE OF i
),
released AS (
    UPDATE inventory i
    SET held = i.held - l.release_count
    FROM locked_inv l
    WHERE i.room_type_id = l.room_type_id AND i.night = l.night
    RETURNING i.room_type_id
)
SELECT (SELECT COUNT(*)::int FROM marked) AS expired_holds,
       (SELECT COUNT(*)::int FROM released) AS updated_nights;
```

```
   CTE expired
     ->  Limit (actual time=0.003..0.004 rows=1 loops=1)
           ->  LockRows (actual time=0.003..0.003 rows=1 loops=1)
                 ->  Index Scan using holds_active_expires_at_idx on holds (actual time=0.002..0.002 rows=1 loops=1)
                       Index Cond: (expires_at <= now())
                       Filter: (status = 'active'::text)
   ...
   CTE locked_inv
     ->  LockRows (actual time=0.036..0.037 rows=3 loops=1)
           ->  Sort (actual time=0.034..0.034 rows=3 loops=1)
                 Sort Key: i.room_type_id, i.night
   CTE released
     ->  Update on inventory i_1 (actual time=0.056..0.062 rows=3 loops=1)
           ->  Nested Loop (actual time=0.042..0.046 rows=3 loops=1)
                 ->  CTE Scan on locked_inv l (actual time=0.038..0.040 rows=3 loops=1)
                 ->  Index Scan using inventory_pkey on inventory i_1 (actual time=0.002..0.002 rows=1 loops=3)
                       Index Cond: ((room_type_id = l.room_type_id) AND (night = l.night))
 Execution Time: 0.211 ms
```

After running `ExpireHolds`, `holds.status` is `'expired'` and all 3 nights return to `held = 0`. Additional checks verified in the same session:
- `DELETE FROM users WHERE id = 1` failed with SQLSTATE `23503` (`foreign_key_violation`), confirming `ON DELETE RESTRICT`.
- `TRUNCATE hotels RESTART IDENTITY CASCADE` cascaded to `room_types`, `inventory`, and `holds` (`0` rows each) while preserving `users = 1` and `sessions = 1`.
- `000004_room_holds.down.sql` (`DROP TABLE IF EXISTS holds;`) executed cleanly with `ON_ERROR_STOP=1`.

*(Post-review note: the follow-up review dropped the unused `holds_user_id_idx` index and changed the advisory lock input string from `'1:req-001'` to `'hold:user:1'`. None of the prototype queries above used `holds_user_id_idx`, `holds_user_idempotency_key_uniq` still provides the `user_id`-leading index for `ON DELETE RESTRICT` and R15's `COUNT(*)`, and `pg_advisory_xact_lock(hashtextextended(text, 0))` keeps the identical SQL signature.)*

### 6.7 API contract (`api/openapi.yaml` 0.7.0)

Additions to `api/openapi.yaml`:

```yaml
info:
  version: 0.7.0
paths:
  /holds:
    post:
      operationId: createHold
      summary: Hold one room of a room type for 10 minutes
      description: "Idempotent per authenticated user via Idempotency-Key. Returns 201 on creation and 200 on matching replay (spec 009 R3, R5)."
      security: [{ sessionCookie: [] }]
      parameters:
        - name: Idempotency-Key
          in: header
          required: true
          description: "Caller-generated key scoped to the signed-in user (case-sensitive)"
          schema:
            type: string
            minLength: 1
            maxLength: 128
            pattern: "^[A-Za-z0-9._:-]{1,128}$"
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/CreateHoldRequest" }
      responses:
        "200":
          description: Idempotent replay of an existing hold for this user and key
          content:
            application/json:
              schema: { $ref: "#/components/schemas/HoldResponse" }
        "201":
          description: Room hold created for 10 minutes
          content:
            application/json:
              schema: { $ref: "#/components/schemas/HoldResponse" }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "401": { $ref: "#/components/responses/Unauthorized" }
        "404": { $ref: "#/components/responses/NotFound" }
        "409": { $ref: "#/components/responses/HoldConflict" }
        "500": { $ref: "#/components/responses/InternalError" }
  /holds/{id}:
    get:
      operationId: getHold
      summary: Return one hold owned by the authenticated user
      security: [{ sessionCookie: [] }]
      parameters:
        - { name: id, in: path, required: true, schema: { type: integer, format: int64, minimum: 1, maximum: 9223372036854775807 } }
      responses:
        "200":
          description: The hold
          content:
            application/json:
              schema: { $ref: "#/components/schemas/HoldResponse" }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "401": { $ref: "#/components/responses/Unauthorized" }
        "404": { $ref: "#/components/responses/NotFound" }
        "500": { $ref: "#/components/responses/InternalError" }
components:
  schemas:
    CreateHoldRequest:
      type: object
      required: [roomTypeId, checkIn, checkOut, guests]
      additionalProperties: false
      properties:
        roomTypeId: { type: integer, format: int64, minimum: 1, maximum: 9223372036854775807 }
        checkIn:    { type: string, format: date }
        checkOut:   { type: string, format: date }
        guests:     { type: integer, minimum: 1, maximum: 10 }
    Hold:
      type: object
      required: [id, hotelId, roomTypeId, checkIn, checkOut, nights, guests, totalPrice, status, createdAt, expiresAt]
      properties:
        id:         { type: integer, format: int64 }
        hotelId:    { type: integer, format: int64 }
        roomTypeId: { type: integer, format: int64 }
        checkIn:    { type: string, format: date }
        checkOut:   { type: string, format: date }
        nights:     { type: integer, minimum: 1, maximum: 30 }
        guests:     { type: integer, minimum: 1, maximum: 10 }
        totalPrice: { type: string, pattern: "^[0-9]+\\.[0-9]{2}$", description: "Total for the stay snapshotted at hold creation, THB" }
        status:     { type: string, enum: [active, expired] }
        createdAt:  { type: string, format: date-time }
        expiresAt:  { type: string, format: date-time }
    HoldResponse:
      type: object
      required: [data]
      properties:
        data: { $ref: "#/components/schemas/Hold" }
    Error:
      type: object
      required: [error]
      properties:
        error:
          type: string
          enum: [invalid_request, unauthorized, invalid_credentials, forbidden, not_found, conflict, no_availability, idempotency_conflict, too_many_holds, internal_error]
        details:
          type: object
          properties:
            field:   { type: string }
            message: { type: string }
  responses:
    HoldConflict:
      description: No rooms available for the stay, user already has 5 active holds, or Idempotency-Key reused with different parameters
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
```

### 6.8 Rollout

- **PR 1** adds migration `000004_room_holds`, exports `hotel.ParseStay`, and adds `internal/hold` with full validator, repository, concurrency, deadlock, idempotency, active-hold-cap, expiry, hotel-repository consistency, and `seed -reset` tests (asserting repository-level equivalents per section 8) without modifying `api/openapi.yaml` or HTTP routes. Staging stays green and deployable.
- **PR 2** updates `api/openapi.yaml` to `0.7.0` and regenerates `web/src/lib/api/schema.ts` in the same PR (keeping `main`'s web schema-freshness check green), adds `contract_test.go` cases for every documented status including all three `409` error codes (updating `TestContract_R15_AuthAndAdminEndpoints`'s hardcoded `"0.6.0"` assertion and checking `"0.7.0"` in `TestContract_R13_HoldEndpoints`), wires `POST /holds`, `GET /holds/{id}`, and the `cmd/api` expiry goroutine, adds HTTP-level validation/concurrency/IDOR/active-hold-cap/consistency/no-secret tests, and records R14 latency measurements in the PR summary.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] P1: migration `000004`, hold creation + `GET /hotels/1` + `GET /hotels` cross-endpoint consistency, `ExpireHolds` `EXPLAIN (ANALYZE)` (confirming partial index scan and `LockRows` over `(room_type_id, night)` sort), `DELETE FROM users` `ON DELETE RESTRICT`, `TRUNCATE hotels CASCADE`, and the down migration were run against PostgreSQL 16.4 with the default seed and pasted in section 6.6.
- [x] Every column cast to text for output has a new name: `total_price::text AS total_price_text` and `price::text AS price_text`.
- [x] P3: the null-handling table in section 6.2 covers every `holds` column, joined `hotel_id`, `DATE`/`TIMESTAMPTZ` scans, optional request pointers, optional `Error.details`, `pgx.ErrNoRows` mapping, and `COUNT(*)` returns.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| `READ COMMITTED` + `SELECT ... FOR UPDATE` in `(room_type_id, night)` order (chosen) vs `SERIALIZABLE` (SSI) vs optimistic `UPDATE ... WHERE total - held - booked >= 1` | Pessimistic row locks serialize contended nights cleanly with zero `40001` retry storms and let us compute exact `SUM(price)` on locked nights; `CHECK (held + booked <= total)` remains the database backstop | Locks held for the duration of the short (~1 ms) DB transaction | `READ COMMITTED` + ordered `SELECT ... FOR UPDATE` |
| `idempotency_key` column on `holds` with `UNIQUE (user_id, idempotency_key)` + per-user `pg_advisory_xact_lock` (chosen) vs separate `idempotency_keys` table storing full serialized response bodies | Single-table atomicity with zero orphaned keys; per-user advisory lock closes both the concurrent last-room replay race and concurrent bypass of the 5-hold cap without blocking other users; zero extra cleanup table needed | Failed responses (`409 no_availability`, `409 too_many_holds`) are not cached for replay (desirable here, since retrying after inventory frees up should succeed) | Column on `holds` + per-user `pg_advisory_xact_lock` |
| `201 Created` on new hold and `200 OK` on idempotent replay (chosen) vs `201 Created` on both | Semantically accurate REST status (`200` on replay of an expired hold does not claim creation) and strengthens concurrency assertions (`1 × 201`, `49 × 200`) | Callers treat both `200` and `201` as success (standard for `fetch` `res.ok`) | `201` on create, `200` on replay |
| Background expiry sweeper every 15 s with `FOR UPDATE SKIP LOCKED` + immediate read-time `EffectiveStatus` (chosen) vs opportunistic expiry inside `POST /holds` | Keeps `POST /holds` free of `holds` row locks (only `ExpireHolds` locks `holds` → `inventory`, in the same sorted `inventory` order) so `POST /holds` and expiry can never deadlock; keeps `POST /holds` fast; `GET /holds/{id}` still reflects expiry immediately at `expires_at <= now` | Released inventory may take up to 15 s to reappear in `GET /hotels` and `POST /holds` | Background sweeper (15 s) + read-time effective status |
| Cap each user at 5 active, unexpired holds (`409 too_many_holds`, chosen) vs deferring any cap to spec 017 | One `COUNT(*)` on `holds_user_idempotency_key_uniq` inside the per-user advisory lock stops a single signed-in script from locking up all staging inventory | One attacker creating many fresh accounts still needs IP rate limiting / Turnstile in spec 017 | 5 active holds per user (`409 too_many_holds`) |
| `404 not_found` when another user requests `GET /holds/{id}` (chosen) vs `403 forbidden` | Prevents hold-ID enumeration (IDOR) across accounts | Does not distinguish "never existed" from "belongs to someone else" | `404 not_found` |
| `ON DELETE RESTRICT` on `holds.user_id` (chosen) vs `ON DELETE CASCADE` | Prevents deleting a user with active holds from leaking `inventory.held` forever | Deleting a user who has holds requires removing/archiving holds first | `ON DELETE RESTRICT` |

## 8. Test plan

**PR 1 vs PR 2 verification split.** PR 1 (`api/internal/hold`, `api/cmd/seed`) adds no HTTP routes; its tests (`TestHoldValidation_R2_Validators`, `TestRepo...`, `TestExpireHolds_R10_...`, `TestSeed_R11_...`) prove the repository-level equivalents (`CreateResult{Created: true/false}`, `ErrNotFound`, `ErrCapacityExceeded`, `ErrNoAvailability`, `ErrIdempotencyConflict`, `ErrTooManyHolds`, `EffectiveStatus`, and `hotel.Repository` search/detail availability). PR 2 (`api/internal/httpapi`) adds the HTTP-layer tests (`TestHTTP...`, `TestHoldLogs_R12_...`, `TestContract_R13_...`) proving HTTP status codes (`201`, `200`, `400`, `401`, `404`, `409`, `500`), `Cache-Control: no-store`, bad `{id}` skipping Postgres (`400`), HTTP-layer concurrency (`R6`–`R8`, `R15`), and `GET /hotels/{id}` / `GET /hotels` JSON responses (`R11`). Using distinct Go test names for PR 1 and PR 2 ensures `make check-specs` requires both layers before the spec can move to `Done`.

**Committed fixture isolation and cleanup rule.** Because CI runs `go test -race -count=1 ./...` across packages in parallel against one `TEST_DATABASE_URL`, and multi-connection concurrency tests (`R6`, `R7`, `R8`, `R10`, `R11`, `R15`) require committed rows (unlike rolled-back `testTx` helpers):
1. Each committed-fixture test creates its own hotel in a unique test-only city (for example `fmt.Sprintf("TestCity-%s-%d", t.Name(), time.Now().UnixNano())`), its own `room_types` and `inventory` rows, and users with a unique per-test email domain (matching `api/internal/httpapi/auth_helpers_test.go`).
2. Every committed-fixture test registers a `t.Cleanup` using `context.Background()` that deletes rows in foreign-key-safe order: **`DELETE FROM holds`** for the test's users/room types first, then **`DELETE FROM users`** (which cascades to `sessions` and would otherwise fail with SQLSTATE `23503` due to R1's `ON DELETE RESTRICT`), then **`DELETE FROM hotels`** (which cascades to `room_types`, `inventory`, and any remaining `holds`).
3. Every committed-fixture test holds a shared session-level advisory lock (key `20091`) for its whole run, and `cmd/seed`'s tests, which `TRUNCATE hotels ... CASCADE` inside a transaction, hold it exclusively. `TRUNCATE` takes its table locks in its own order, so without this a `CreateHold` (`holds` then `room_types`) or a hotel search (`inventory` then `hotels`) in another package can deadlock with it (SQLSTATE `40P01`); `internal/hotel`'s `testTx` takes the shared lock too.
4. Tests that call `ExpireHolds` (`R10`, `R11`) also hold a second advisory lock (key `20092`) exclusively, so two sweeping tests in different packages never expire each other's pinned-clock holds. Tests that call `ExpireHolds` use a pinned historical timestamp (for example `2020-01-01T00:00:00Z` for both their expired holds and `now`) so parallel packages' real-clock holds are never swept, while read-time expiry tests (`R5`, `R9`) use real/future `expires_at` values with an injected `now >= expires_at`.

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | CI step + integration | Migration `000004` up, down, up in CI; `TestMigration_R1_HoldsSchemaConstraints` (PR 1: verifies `CHECK` constraints on `guests`, `total_price`, `status`, `idempotency_key`, `check_out > check_in`, `<= 30` nights, `expires_at > created_at`, `UNIQUE (user_id, idempotency_key)`, `ON DELETE RESTRICT` on `users`, and `ON DELETE CASCADE` on `room_types`) |
| R2 | Unit | `TestHoldValidation_R2_Validators` (PR 1, `internal/hold`: `ValidateIdempotencyKey` and `ValidateCreateInput` check order & boundaries including `checkIn` before `checkOut` when `checkOut` is `nil`); `TestHTTPHoldValidation_R2_CheckOrderAndBoundaries` (PR 2, `internal/httpapi`: unauthenticated `401` before body validation, missing/repeated/empty/padded/invalid/129-byte `Idempotency-Key`, repeated/wrong `Content-Type`, >4 KiB body, raw invalid UTF-8, `null`/array/unknown field/wrong JSON types including float & int64 overflow/trailing token, missing/`null`/zero/negative `roomTypeId`, invalid/past/same-day/31-night dates in UTC, `guests` 0 & 11, exact priority order, `Cache-Control: no-store`) |
| R3 | Integration | `TestRepoCreateHold_R3_LocksInventoryAndSnapshotsPrice` (PR 1, `internal/hold`: returns `CreateResult{Created: true}`, increments `inventory.held` across all nights, computes exact Postgres `SUM(price)` across weekday/weekend rates, sets `expiresAt == createdAt + 10m` in UTC); `TestHTTPCreateHold_R3_Returns201AndNoStore` (PR 2, `internal/httpapi`: `POST /holds` returns `201 Created`, `Cache-Control: no-store`, RFC 3339 UTC `Z` timestamps, `YYYY-MM-DD` dates, exact JSON shape) |
| R4 | Integration + unit | `TestRepoCreateHold_R4_NotFoundCapacityAndAvailabilityErrors` (PR 1, `internal/hold`: unknown `roomTypeId` → `ErrNotFound`, `guests > capacity` → `ErrCapacityExceeded`, missing night row or 0 free on bottleneck night leaves all nights unchanged → `ErrNoAvailability`); `TestHTTPCreateHold_R4_MapsErrorsAndNoStore` (PR 2, `internal/httpapi`: maps them to `404 not_found`, `400 invalid_request` on `guests`, `409 no_availability`, and unexpected DB error → `500 internal_error`, all with `Cache-Control: no-store`) |
| R5 | Integration | `TestRepoCreateHold_R5_IdempotencyReplayConflictAndUserScoping` (PR 1, `internal/hold`: matching replay → `CreateResult{Created: false}` with effective status even when 0 rooms left, user at 5-hold cap, or hold expired; differing `roomTypeId`/`checkIn`/`checkOut`/`guests` → `ErrIdempotencyConflict`; failed calls do not record key; two users with identical `Idempotency-Key` both succeed independently; case sensitivity); `TestHTTPCreateHold_R5_IdempotencyHTTPStatusAndOrder` (PR 2, `internal/httpapi`: `200 OK` on replay, `409 idempotency_conflict` on mismatch, `400 invalid_request` on a replay whose `checkIn < today` UTC or R2-invalid payload confirming R2 runs before R5) |
| R6 | Integration (concurrency) | `TestRepoCreateHold_R6_NoOversellUnderConcurrency` (PR 1, `internal/hold`, `-race`: barrier-released 100 concurrent `CreateHold` calls from distinct users for 1 free room → `1 × Created`, `99 × ErrNoAvailability`, `0` unexpected/deadlocks, `held == 1`; and 3 free rooms → `3 × Created`, `97 × ErrNoAvailability`, `held == 3`); `TestHTTPCreateHold_R6_NoOversellOverHTTP` (PR 2, `internal/httpapi`, `-race`: barrier-released 100 concurrent authenticated `POST /holds` from distinct users for 1 free room → `1 × 201`, `99 × 409 no_availability`, `0 × 500`, `held == 1`; and 3 free rooms → `3 × 201`, `97 × 409`, `0 × 500`, `held == 3`) |
| R7 | Integration (concurrency) | `TestRepoCreateHold_R7_OverlappingStaysNoDeadlock` (PR 1, `internal/hold`, `-race`: 40 concurrent `CreateHold` calls from 40 distinct users across overlapping stays `[D,D+3)`, `[D+1,D+4)`, `[D+2,D+5)`, `[D,D+5)` → `40 × Created`, zero `40P01`, exact per-night `held`); `TestHTTPCreateHold_R7_OverlappingStaysOverHTTP` (PR 2, `internal/httpapi`, `-race`: 40 concurrent `POST /holds` from 40 distinct users across those overlapping stays → `40 × 201`, zero deadlocks/`500`s, exact per-night `held`) |
| R8 | Integration (concurrency) | `TestRepoCreateHold_R8_ConcurrentIdempotentReplayOnLastRoom` (PR 1, `internal/hold`, `-race`: 50 concurrent `CreateHold` calls with same user & same `Idempotency-Key` on 1 free room → `1 × Created: true`, `49 × Created: false`, `0 × ErrNoAvailability`, identical hold, `held == 1`); `TestHTTPCreateHold_R8_ConcurrentReplayOverHTTP` (PR 2, `internal/httpapi`, `-race`: 50 concurrent `POST /holds` with same user & same `Idempotency-Key` on 1 free room → `1 × 201`, `49 × 200`, `0 × 409`, `0 × 500`, identical hold, `held == 1`) |
| R9 | Unit + integration | `TestRepoGetHold_R9_OwnerOnlyAndEffectiveExpiry` (PR 1, `internal/hold`: owner gets hold, other user and unknown ID get `ErrNotFound`, `expires_at == now` reports `StatusExpired` without mutating DB); `TestHTTPGetHold_R9_ValidationAuthIDORAndNoStore` (PR 2, `internal/httpapi`: unauthenticated → `401`, bad `{id}` skips DB → `400`, owner → `200`, other guest and admin both → `404`, unknown ID → `404`, `expires_at == now` → `200` `status: "expired"`, DB error → `500`, all with `Cache-Control: no-store`) |
| R10 | Integration (concurrency) | `TestExpireHolds_R10_MultiWorkerAndConcurrentCreateHold` (PR 1, `internal/hold`, `-race`: expiry boundary `expires_at == now` expired while `expires_at > now` untouched; 5 concurrent workers × `batchSize = 10` on 25 expired holds → summed 25, `held == 0`; concurrent `ExpireHolds` + `CreateHold` from distinct users → zero deadlocks and exact `held` match; `RunExpiry` runs at start and stops cleanly on context cancel); `cmd/api` wiring verified in PR 2 |
| R11 | Integration | `TestRepoHolds_R11_HotelAvailabilityConsistency` (PR 1, `internal/hold` + `internal/hotel`: `CreateHold` decrements `hotel.Repository` detail `roomsLeft`, drops sold-out hotel from `hotel.Repository` search, `hold.TotalPrice == detail.TotalPrice`, `ExpireHolds` restores both), `TestSeed_R11_ResetClearsHoldsAndPreservesUsers` (PR 1, `cmd/seed`), and `TestHTTPHolds_R11_SearchAndDetailEndpointsReflectHolds` (PR 2, `internal/httpapi`: `POST /holds` updates `GET /hotels/{id}` and `GET /hotels`, `ExpireHolds` restores both and allows a fresh `POST /holds`) |
| R12 | Unit + integration | `TestHoldLogs_R12_NoSecretsLoggedOrReturned` (PR 2: captures `slog` JSON output and HTTP bodies across `POST /holds`, `GET /holds/{id}`, auth failures, DB errors, and expiry loop; asserts `Cookie`, `Set-Cookie`, `roomlock_session`, and raw DB errors never leak) |
| R13 | CI step + unit | Redocly lint (`make lint-api`); web `schema.ts` freshness check in CI; `TestContract_ResponsesMatchOpenAPI` extended with `TestContract_R13_HoldEndpoints` (PR 2: covering every documented status of `POST /holds` including all three `409` codes `no_availability`, `idempotency_conflict`, and `too_many_holds`, `GET /holds/{id}`, and asserting `info.version == "0.7.0"`, while relaxing `TestContract_R15_AuthAndAdminEndpoints`'s hardcoded `"0.6.0"` check) |
| R14 | Measured | Local API + Postgres with default seed (with `room_type_id = 1` for `[today+7, today+10)` set to `total = 100, held = 0, booked = 0`) + 1,000 users, 1,000 active sessions, 1,000 historical expired holds: `POST /holds` rotating across 55 distinct active user sessions (5 warm-up, 50 sequential, all `201`, target p95 < 25 ms) and `GET /holds/{id}` on the last created hold with its owning user's session (5 warm-up, 100 sequential, all `200`, target p95 < 15 ms); recorded in PR 2 summary and section 11 at Done |
| R15 | Integration (concurrency) | `TestRepoCreateHold_R15_ActiveHoldCapPerUser` (PR 1, `internal/hold`, `-race`: 5 active holds succeed, 6th fresh key returns `ErrTooManyHolds` without changing `inventory` or recording key; replay of existing key at cap still returns `Created: false`; hold with `expires_at <= now` does not count toward cap; 20 concurrent calls from 1 user with distinct keys → `5 × Created`, `15 × ErrTooManyHolds`, `0` unexpected); `TestHTTPCreateHold_R15_ActiveHoldCapOverHTTP` (PR 2, `internal/httpapi`, `-race`: 6th fresh hold returns `409 {"error": "too_many_holds"}` with `Cache-Control: no-store`, replay returns `200`, 20 concurrent `POST /holds` from 1 user → `5 × 201`, `15 × 409 too_many_holds`, `0 × 500`) |

## 9. Tasks

- [x] PR 1: Migration `000004_room_holds` (up/down), export `hotel.ParseStay`, `internal/hold` package (validators, transactional `CreateHold` with per-user advisory lock + idempotency + 5-active-hold cap + ordered `SELECT ... FOR UPDATE`, owner-scoped `GetHold`, multi-pod-safe `ExpireHolds`, `RunExpiry` loop), committed-fixture isolation helpers, repository/concurrency/expiry/hotel-consistency tests (`TestMigration_R1_*`, `TestHoldValidation_R2_Validators`, `TestRepo*`, `TestExpireHolds_R10_*`), and `TestSeed_R11_ResetClearsHoldsAndPreservesUsers` (R1, R2 validators, R3–R11 & R15 repository equivalents).
- [x] PR 2: OpenAPI `0.7.0` first + regenerated `web/src/lib/api/schema.ts`, `contract_test.go` hold cases covering all three `409` codes (and relaxing `TestContract_R15_AuthAndAdminEndpoints`'s hardcoded `"0.6.0"` check), `httpapi` handlers (`POST /holds`, `GET /holds/{id}` behind `noStore` + `RequireAuth`) reusing strict `decodeJSONObject`, `cmd/api` expiry loop wiring, HTTP validation/concurrency/IDOR/active-hold-cap/consistency/no-secret tests (`TestHTTP*`, `TestHoldLogs_R12_*`, `TestContract_R13_*`), and R14 latency measurements in the PR summary (R2–R15 HTTP layer & R14).

## 10. Risks and open questions

- **Accepted staging decision: open sign-up without IP rate limiting until spec 017.** R15 caps each account at 5 active, unexpired holds (`409 too_many_holds`), preventing one signed-in account from locking up staging inventory. Because spec 008 leaves sign-up open without CAPTCHA/rate limiting, a determined script could still create many accounts to multiply the 5-hold cap; we accept this residual risk on staging and defer IP rate limiting and Cloudflare Turnstile to spec 017 (`Production release`).
- **15-second expiry lag for search/detail availability.** Between `expires_at` and the next sweeper tick (at most 15 seconds), `GET /holds/{id}` already shows `status: "expired"` and R15's cap no longer counts the expired hold, while `inventory.held` still counts the room until the sweeper commits. Spec 010's payment confirmation must check `status == 'active' AND expires_at > now` inside its own transaction (never trusting an un-swept `'active'` row).
- **Schema evolution in spec 010.** Spec 010 will widen `holds.status` (e.g., adding `'confirmed'` and `'released'`) via an expand-only migration, add `bookings`/`payments` referencing `holds.id`, and add any `(user_id, created_at DESC, id DESC)` listing index needed for "My trips". Keeping `holds` immutable after expiry prepares directly for that step.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in two implementation PRs: [#83](https://github.com/artaro/roomlock/pull/83) (migration `000004_room_holds`, exported `hotel.ParseStay`, the `internal/hold` package with validators, `CreateHold`, `GetHold`, `ExpireHolds` and `RunExpiry`, and repository-level concurrency, expiry, consistency and `seed -reset` tests) and [#84](https://github.com/artaro/roomlock/pull/84) (OpenAPI `0.7.0` and regenerated `web/src/lib/api/schema.ts`, `POST /holds` and `GET /holds/{id}`, the strict JSON decoder shared with auth as `decodeJSONObject`, the expiry loop in `cmd/api`, contract tests for every documented status, HTTP concurrency, IDOR and no-secret-leak tests, and R14 measurements). All 15 requirements (R1–R15) have passing named tests or recorded measurements, verified by `make check-specs` (0 errors, 0 warnings).

**Measurements:**

- **R14 (hold latency):** Measured on 2026-12-12 against a local API binary built from PR #84, `COOKIE_SECURE=false`, PostgreSQL 16.15 in the dev container (the spec names Postgres 17; 16 is what the dev container provides), 4 CPUs. Dataset: the default seed (500 hotels, 135,810 `inventory` rows) plus 1,000 `users`, 1,000 active `sessions` and 1,000 historical `expired` holds, with room type 1 set to `total = 100, held = 0, booked = 0` for `[today+7, today+10)` and `ANALYZE` run. Sequential requests from a Go HTTP client on the same machine, nearest-rank percentiles:

| Request | Warm-up | Counted | p50 | p95 | max | Target |
| --- | --- | --- | --- | --- | --- | --- |
| `POST /holds` (3 nights, 2 guests, fresh key each, 55 rotating sessions) | 5 | 50, all `201` | 1.06 ms | 1.22 ms | 1.52 ms | p95 < 25 ms |
| `GET /holds/{id}` (last hold, owner's session) | 5 | 100, all `200` | 0.51 ms | 0.60 ms | 0.67 ms | p95 < 15 ms |

  Afterwards `inventory.held` was 55 on each of the 3 nights, matching the 55 active holds. Both targets met with a wide margin.
- **R6–R8, R15 (concurrency):** Over HTTP against real Postgres, 100 users racing for 1 free room gave exactly 1 × `201` and 99 × `409 no_availability` (3 free rooms: 3 and 97); 40 overlapping multi-night stays all returned `201` with no deadlock; 50 same-key retries on the last room gave 1 × `201` and 49 × `200` with the same hold; 20 parallel requests from one user gave 5 × `201` and 15 × `409 too_many_holds`. The same cases pass at the repository level, and 5 concurrent `ExpireHolds` workers expired 25 holds exactly once.

**What surprised us and lessons:**

- **The production code was not where the deadlocks were.** Running the suites 20 times in parallel (`go test -race -count=20 -p 8`) showed `cmd/seed`'s tests, which `TRUNCATE hotels ... CASCADE` inside a transaction, deadlocking (`40P01`) with committed hold fixtures in other packages, and occasionally with the existing `internal/hotel` search tests too. `TRUNCATE` takes its table locks in its own order, so no query ordering in our code could prevent it. Fixed in tests with a shared/exclusive advisory lock (key `20091`), and in PR 2 a second exclusive lock (key `20092`) for tests that sweep pinned-clock holds, recorded in section 8.
- **Writing session rows directly made HTTP concurrency tests cheap.** The HTTP integration tests insert sessions with known tokens instead of signing up through Argon2id, so 100 users take milliseconds and every injected clock (past `checkIn` after UTC midnight, read-time expiry, the pinned 2020 sweep clock) sees a valid session.
- **Tests can pass for the wrong reason.** The light review on #84 found that the no-secret-leak test cancelled the context before the expiry loop could log, so the log check it claimed to make never ran. The fix asserts that the expected log line is present before asserting what is absent.
- **The spec's split paid off.** PR 1 proved the locking and idempotency at the repository level with no routes, and both reviews of it had no findings; PR 2 then only had to map errors and prove the same cases over HTTP.

## 12. Interview notes

"Room holds are where concurrency bugs turn into double bookings. Instead of reading availability in Go and writing back—or pushing retry storms onto `SERIALIZABLE` transactions—I used PostgreSQL `READ COMMITTED` with `SELECT ... FOR UPDATE` on the per-night `inventory` rows in deterministic `(room_type_id, night)` order, backed by a table-level `CHECK (held + booked <= total)` constraint as a safety net. Every multi-night hold and every background expiry batch locks `inventory` in that exact ascending key order, and `CreateHold` never waits on an existing `holds` row lock while `ExpireHolds` goes `holds` → `inventory`, so overlapping stays and concurrent expiry workers cannot deadlock. For retries and abuse protection, `CreateHold` takes a per-user `pg_advisory_xact_lock` up front before checking `UNIQUE (user_id, idempotency_key)` and enforcing a 5-active-hold-per-user cap (`409 too_many_holds`), which closes both the concurrent last-room replay race and parallel cap-bypass attempts without blocking other users. Finally, a 15-second sweeper claims expired holds with `FOR UPDATE SKIP LOCKED` over a partial index (`WHERE status = 'active'`), so rolling deploys with two API pods never double-decrement inventory and historical holds never slow down expiry."

## 13. Further reading

- [PostgreSQL 17 Documentation: Explicit Locking](https://www.postgresql.org/docs/17/explicit-locking.html)
- [PostgreSQL 17 Documentation: Transaction Isolation](https://www.postgresql.org/docs/17/transaction-iso.html)
- [PostgreSQL 17 Documentation: Partial Indexes](https://www.postgresql.org/docs/17/indexes-partial.html)
- [PostgreSQL 17 Documentation: Advisory Locks](https://www.postgresql.org/docs/17/explicit-locking.html#ADVISORY-LOCKS)
- [Stripe Engineering: Designing robust and predictable APIs with idempotency](https://stripe.com/blog/idempotency)
- [Martin Kleppmann, *Designing Data-Intensive Applications*, Chapter 7 (Transactions)](https://dataintensive.net/)

## Changelog

- 2026-12-11: Draft created (`In review`). Prototyped migration `000004`, hold creation + `GET /hotels/1` + `GET /hotels` consistency, `ExpireHolds` `EXPLAIN (ANALYZE)` with partial index and ordered `LockRows`, `ON DELETE RESTRICT`, `TRUNCATE hotels CASCADE`, and the down migration against PostgreSQL 16.4 with the default seed before opening for review.
- 2026-12-11: Independent full review on PR #78 (0 blockers, 4 should-fix, 3 nits), all fixed. Switched R5/6.3 advisory lock SQL to `hashtextextended($1, 0)` with a single pre-formatted `"%d:%s"` string so `pgx/v5` encodes cleanly; clarified `ValidateCreateInput` maps `nil` date pointers to `""` before `hotel.ParseStay` to preserve R2 step (5) before (6); pinned R14's fixture adjustment (`room_type_id = 1` set to `total = 100, held = 0, booked = 0` for `[today+7, today+10)`) and target hold for part (b); normalized `batchSize <= 0` and `interval <= 0` in `ExpireHolds`/`RunExpiry` and suppressed shutdown error logs when `ctx.Err() != nil`; noted relaxing `TestContract_R15_AuthAndAdminEndpoints`'s hardcoded `"0.6.0"` assertion in PR 2; pasted verbatim post-hold `GET /hotels/1`, `GET /hotels`, and `CTE released` `EXPLAIN (ANALYZE)` outputs in section 6.6 and qualified R11 with "fitting `guests`"; fixed Mermaid `ROLLBACK` on `409 idempotency_conflict` and captured `now := d.Now().UTC()` once per `POST /holds` request.
- 2026-12-11: Cross-vendor review on PR #78 (0 blockers, 3 should-fix, 3 nits), all fixed. Split Section 8/9 into distinct PR 1 repository-equivalent tests (`TestRepo*`, `TestHoldValidation_R2_Validators`) and PR 2 HTTP tests (`TestHTTP*`) so `make check-specs` requires both layers; added Section 8's committed-fixture isolation and FK-safe cleanup rule (`holds` → `users` → `hotels`, plus historical timestamps for `ExpireHolds`); added R15 capping each user at 5 active, unexpired holds (`409 too_many_holds`) serialized under a per-user advisory lock (`"hold:user:<user_id>"`) and updated R6, R7, R10, R13, R14, OpenAPI, and Section 10 accordingly; clarified R2 validation runs before R5 so post-midnight past-`checkIn` replays return `400`; dropped unused `holds_user_id_idx` (deferring user-history indexing to spec 010); tightened Section 3 Concepts and Section 12 Interview notes on acyclic lock order and writer serialization.
- 2026-12-11: Approved: Art merged the spec PR (#78). All three should-fix items from the cross-vendor review (PR 1 vs HTTP-phrased requirements, committed-fixture cleanup order, per-user hold cap) were fixed in #78 before merge. Milestone `009 Room holds: no double booking` and issues #80 (PR 1) and #81 (PR 2) created.
- 2026-12-11: Implementing (PR 1). Section 8's fixture rule gains step 3, the catalog test lock: a 20x repeated run (`go test -race -count=20 -p 8`) showed `cmd/seed`'s `TRUNCATE ... CASCADE` deadlocking with committed `CreateHold` fixtures and with `internal/hotel` search tests.
- 2026-12-12: PR 2. Section 8's fixture rule gains the expiry test lock (key `20092`) in step 4, because `internal/httpapi`'s R11 test now sweeps pinned-clock holds too. HTTP integration tests write session rows directly (valid 2019 to 2040) instead of signing up with Argon2id, so 100 users cost milliseconds and every injected clock sees a valid session.
- 2026-12-12: Done. Implementation PRs #83 and #84 merged; Outcome recorded with R14 measurements.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
