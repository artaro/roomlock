# 010: Payment, confirmation and cancellation

| | |
| --- | --- |
| Status | Done |
| Depends on | 008, 009, 020 |
| Implementation PRs | [#90](https://github.com/artaro/roomlock/pull/90), [#91](https://github.com/artaro/roomlock/pull/91) |

## 1. Summary

A signed-in guest turns an active hold (spec 009) into a booking by paying with a fake payment provider (`POST /bookings`), sees their bookings ("My trips", `GET /bookings` and `GET /bookings/{id}`), cancels a booking (`POST /bookings/{id}/cancel`, refunded when the room type has free cancellation) and lets go of a hold they no longer want (`POST /holds/{id}/release`). The provider is called outside every database transaction, so the API writes its intent (a `pending` booking) first, then charges, then records the result, and a background reconciler finishes any payment or refund whose outcome was lost to a timeout or a crash. This is the API only; the checkout and account pages are spec 011.

**At a glance**

- **Key decision:** No database transaction stays open across the payment call. The API writes a pending booking, charges with an idempotency key, records the answer in a second transaction, and a background reconciler finishes any payment whose answer was lost.
- **Result:** 20 bookings of one hold made 1 booking and 1 charge, and 200 mixed operations from 20 goroutines, run 20 times, had zero deadlocks. `POST /bookings` p95 of 3.41 ms (target under 50 ms).
- **Read first:** 6.3 Locking and the request flows.

## 2. Why

After spec 009 a guest can hold a room for 10 minutes and nothing else: the hold expires and the room goes back on sale. Roomlock still can't take a booking, which is the point of a booking site.

Payment is the first time the API talks to a system it doesn't control, and that is where booking systems break in ways that cost real money:

- **The charge and the database can disagree.** If the API charges the card and then crashes before writing the booking, the guest paid for nothing. If it writes the booking first and the charge fails, the hotel gives away a room for free.
- **A timeout is not a "no".** When the provider doesn't answer within 5 seconds, the card may or may not have been charged. Treating it as a decline and releasing the room loses a paid booking; treating it as a success books a room nobody paid for.
- **Retries double-charge.** A guest who taps "Pay" twice, or a client that retries after a dropped response, must be charged once.
- **Undoing is a new action, not a rollback.** Once the provider has taken money, no database `ROLLBACK` can give it back. Cancelling a booking means doing new work (release the room, refund the money) that must happen even if the API restarts in the middle.

The spec also has to honour spec 020's promise: room types show a "Free cancellation" badge, and nothing enforces it yet (020, section 10).

## 3. Concepts

**State machines.** A booking moves through a small, fixed set of states, and only some moves are allowed: `pending → confirmed`, `pending → failed`, `confirmed → cancelled`. Writing them down as a diagram, and making every write a conditional update (`UPDATE bookings SET status = 'confirmed' WHERE id = $1 AND status = 'pending'`), means two actors racing to move the same booking can't both win: the second finds the row no longer `pending` and does nothing. The table's `CHECK` constraints add a second line of defence by refusing impossible rows, such as a `confirmed` booking with no charge reference. Read: [Brandur Leach, "Implementing Stripe-like Idempotency Keys in Postgres"](https://brandur.org/idempotency-keys) (its "atomic phases" are the same idea).

**Never hold a transaction open across a network call.** A transaction holding row locks while it waits 5 seconds for a payment provider blocks every other request for those rows (every guest looking at that room) for 5 seconds, and a crashed provider can hold them for as long as the timeout allows. So the work is split into short transactions around the call: transaction 1 records the intent (`pending` booking, hold marked `booked`) and commits; the provider is called with no transaction open; transaction 2 records the result. Each piece is atomic, and the `pending` row is the durable note that says "a charge may be in flight for this booking".

**Timeouts give three outcomes, not two.** A call to another system ends as "yes" (charged), "no" (declined), or "don't know" (timeout, connection reset, 5xx). Only "yes" and "no" are allowed to move the booking. "Don't know" leaves it `pending` and keeps the room held, because releasing a room that might be paid for is worse than holding it a few minutes longer. Every call gets a deadline (`context.WithTimeout`), so a slow provider costs at most 5 seconds of one request. Read: [AWS Builders' Library, "Timeouts, retries and backoff with jitter"](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/).

**Idempotency at the provider.** Retrying a "don't know" is only safe if the provider can tell a retry from a new payment. Every charge is sent with an idempotency key derived from the booking's own random payment key (`booking-6f1c…`), so the provider charges once per booking however many times it is asked and answers a retry with the original result. This is the same idea as spec 009's `Idempotency-Key` header, one level further out. Read: [Stripe, "Idempotent requests"](https://docs.stripe.com/api/idempotent_requests).

**Compensating actions instead of distributed transactions.** The database and the provider can't share one transaction (two-phase commit across a payment API doesn't exist). Instead, every step that can't be undone by `ROLLBACK` gets a compensating step that undoes its effect with new work: a declined charge puts the hold back to `active`; a cancellation gives the room back to inventory and issues a refund. This is the saga pattern in its smallest form. Read: [microservices.io, "Pattern: Saga"](https://microservices.io/patterns/data/saga.html).

**Reconciliation.** A request can die between "charged" and "recorded" (pod killed during a deploy, database blip). A background reconciler finds `pending` bookings and `pending` refunds that are older than the request path could take, retries the provider call with the same idempotency key, and records the answer. To work with two API pods during a rolling deploy, it claims rows with `FOR UPDATE SKIP LOCKED` and a short lease (`next_attempt_at`), commits, and only then calls the provider, so no lock is held during the call.

## 4. Scope

**In scope**

- Migration `000005_bookings`: widen `holds.status` with `booked` and `released`; add `bookings` with state `CHECK`s, idempotency and work-queue indexes; add the fake provider's ledger tables.
- `api/internal/payment`: the `Provider` interface (charge, refund) and `Fake`, a deterministic fake provider driven by test payment-method tokens and backed by its own ledger tables.
- `api/internal/booking`: start a booking, charge, confirm or fail it, cancel with refund, get and list, the per-user cap on upcoming bookings, and the reconciler (`Reconcile`, `RunReconciler`).
- `api/internal/hold`: `ReleaseHold`, and the two new hold statuses in `Status`.
- HTTP endpoints behind `noStore` + `RequireAuth`: `POST /bookings`, `GET /bookings`, `GET /bookings/{id}`, `POST /bookings/{id}/cancel`, `POST /holds/{id}/release`.
- Wiring the reconciler goroutine into `api/cmd/api/main.go` with the existing `cleanupCtx` and `wg`.
- OpenAPI `0.8.0`, contract tests for every documented status, regenerated `web/src/lib/api/schema.ts`.
- Concurrency, failure-path, reconciliation, consistency and no-secret-leak tests; latency measurements (R18).

**Out of scope** (and which spec covers it, if any)

- Checkout page, hold countdown, payment form, confirmation page and "My trips" UI: spec 011.
- A real payment provider (Stripe test mode or similar), card numbers, 3-D Secure, webhooks: not planned. A real provider needs an account, secrets and outbound network from staging and CI; the `Provider` interface is the seam where one would plug in.
- Booking and cancellation emails, and publishing `booking.confirmed` / `booking.cancelled` events: spec 012 (transactional outbox).
- Search cache invalidation on confirm and cancel: spec 013.
- Partial refunds, cancellation deadlines other than "before check-in day", cancellation fees, changing a booking's dates: not planned.
- Hotel-local time zones: every date rule here uses UTC, like specs 002 to 009.
- Pagination of "My trips" beyond the newest 50: not planned (section 7).
- Admin views of bookings and payments: spec 016 needs admin screens; bookings admin is not planned yet.
- Rate limiting and bot protection: spec 017.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE system SHALL add migration `000005_bookings` exactly as in section 6.1: it replaces `holds_status_check` with `CHECK (status IN ('active', 'expired', 'booked', 'released'))`; creates `bookings` with the column types, `CHECK`s (`bookings_pending_fields`, `bookings_charged_fields`, `bookings_failed_fields`, `bookings_cancelled_fields`, `bookings_refund_fields`), `bookings_user_idempotency_key_uniq UNIQUE (user_id, idempotency_key)`, a `payment_key UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE` column from which every provider idempotency key is built (never from `id`, which `seed -reset` restarts at 1 while the fake's ledger is kept), partial unique index `bookings_one_live_per_hold ON bookings (hold_id) WHERE status <> 'failed'`, index `bookings_user_created_idx ON bookings (user_id, created_at DESC, id DESC)`, and partial indexes `bookings_payment_due_idx ON bookings (next_attempt_at, id) WHERE status = 'pending'` and `bookings_refund_due_idx ON bookings (refund_next_attempt_at, id) WHERE refund_status = 'pending'`; and creates `fake_provider_charges` and `fake_provider_refunds`. `bookings.user_id` SHALL reference `users` `ON DELETE RESTRICT` and `bookings.hold_id` SHALL reference `holds` `ON DELETE CASCADE`, so `seed -reset` (`TRUNCATE hotels RESTART IDENTITY CASCADE`) clears `bookings` with `holds` while keeping `users`, `sessions` and both `fake_provider_*` tables. The down migration SHALL drop the three new tables and restore the 009 `CHECK (status IN ('active', 'expired'))`, failing (and so changing nothing) while any hold is `booked` or `released`. |
| R2 | `POST /bookings` SHALL sit behind `RequireAuth` (spec 009 R2's cookie rules, `401 {"error": "unauthorized"}`, `Cache-Control: no-store` on every response) and, once authenticated, validate in this order, returning `400 {"error": "invalid_request", "details": {"field": ..., "message": ...}}` on the first failure: (1) exactly one `Idempotency-Key` header passing spec 009's rule (`^[A-Za-z0-9._:-]{1,128}$`, not trimmed, `field: "Idempotency-Key"`); (2) exactly one `Content-Type` header whose media type is `application/json` (`field: "body"`); (3) a body of at most 4,096 bytes, valid UTF-8, decoding with the shared strict `decodeJSONObject` as one JSON object with no unknown fields, wrong JSON types or trailing tokens (`field: "body"`); (4) `holdId` present, non-`null`, an integer `>= 1` that fits `int64` (`field: "holdId"`); (5) `paymentMethod` present, non-`null`, a string matching `^pm_[a-z0-9_]{1,64}$` (`field: "paymentMethod"`). |
| R3 | WHEN a valid `POST /bookings` names a hold the caller owns whose `status = 'active'` and `expires_at > now`, with a fresh `(user_id, Idempotency-Key)`, and the provider answers the charge with "succeeded", THE API SHALL: (a) in transaction 1, under the per-user advisory lock `booking:user:<user_id>`, lock the hold row `FOR UPDATE`, insert a `bookings` row (`status = 'pending'`, `total_price` and `free_cancellation` copied from the hold and its room type, `payment_key` generated by Postgres, `payment_attempts = 1`, `next_attempt_at = now + 30 s`, `created_at = now` truncated to the second) and set the hold to `booked`, then commit; (b) with no transaction open, call `Provider.Charge` with idempotency key `booking-<payment_key>`, the booking's `total_price`, currency `THB` and the given `paymentMethod`, under a 5-second timeout on a context detached from the client's (`context.WithoutCancel`); (c) in transaction 2, lock the hold row, the booking row and the stay's `inventory` rows in `(room_type_id, night)` order, move one room per night from `held` to `booked` (`held - 1`, `booked + 1`), and set the booking to `confirmed` with `charge_ref`, `confirmed_at = now` and `next_attempt_at = NULL`, only if it is still `pending`; and return `201 Created` with `{"data": Booking}` (section 6.8). [Spec 015](015-experiment-service.md) R5 adds an optional `X-Visitor-Id` header, stored with the new booking; it never changes the response. |
| R4 | Inside transaction 1, after the R7 idempotency check and in this order, THE API SHALL roll back without charging, without recording the key and without changing `inventory`, and return: (a) `404 {"error": "not_found"}` WHEN the hold does not exist or belongs to another user (admins included); (b) `409 {"error": "hold_booked"}` WHEN the hold's status is `booked`; (c) `409 {"error": "hold_not_active"}` WHEN its status is `expired` or `released`, or it is `active` with `expires_at <= now`; (d) `409 {"error": "too_many_bookings"}` WHEN the caller already has `MaxUpcomingBookingsPerUser = 10` bookings in `pending` or `confirmed` whose hold's `check_out > today` (UTC). An unexpected Postgres error SHALL return `500 {"error": "internal_error"}`. |
| R5 | WHEN the provider answers the charge with "declined" (`decline_code` one of `card_declined`, `insufficient_funds`, `invalid_payment_method`), THE API SHALL, in transaction 2, lock the hold row then the booking row, set the booking (only if still `pending`) to `failed` with `failure_reason = decline_code` and `next_attempt_at = NULL`, set the hold back to `active` (its `expires_at` unchanged), leave `inventory` unchanged, and return `402 {"error": "payment_declined", "details": {"field": "paymentMethod", "message": <the message for that reason in section 6.8>}}`. The caller MAY then book the same hold again with a new `Idempotency-Key` while the hold is unexpired; once it is past `expires_at`, the 009 sweeper releases its room as for any expired hold. |
| R6 | WHEN the charge does not end with "succeeded" or "declined" within 5 seconds (timeout, provider error, or any other error), THE API SHALL leave the booking `pending`, the hold `booked` and `inventory` unchanged, and return `202 Accepted` with `{"data": Booking}` (`status: "pending"`). WHEN transaction 2 itself fails after a definitive answer, THE API SHALL return `500 {"error": "internal_error"}` and leave the booking `pending` for the reconciler (R8). |
| R7 | `POST /bookings` idempotency keys SHALL be case-sensitive and scoped per `(user_id, Idempotency-Key)`, checked in transaction 1 under the advisory lock before the hold is read. WHEN a booking exists for the key with the same `holdId` and `paymentMethod`, THE API SHALL not charge again and SHALL answer from the booking's current state: `200` with `{"data": Booking}` when `confirmed` or `cancelled`, `202` with `{"data": Booking}` when `pending`, and R5's `402` (with the message for its `failure_reason`) when `failed`. WHEN it exists with a different `holdId` or `paymentMethod`, THE API SHALL return `409 {"error": "idempotency_conflict", "details": {"field": "Idempotency-Key", "message": "this idempotency key was already used with different request parameters"}}`. Requests that fail R2 or R4, or with `500` before transaction 1 commits, SHALL NOT record the key; a request that reaches the provider SHALL record it, whatever the outcome. Two users sending the same key SHALL NOT collide. |
| R8 | `internal/booking` SHALL provide `Reconcile(ctx, now, batchSize)` (batch `<= 0` means `ReconcileBatchSize = 20`), and `cmd/api` SHALL run `RunReconciler` once at start and then every 15 seconds until `cleanupCtx` is cancelled. Each pass SHALL (a) claim up to `batchSize` bookings with `status = 'pending' AND next_attempt_at <= now` (`ORDER BY next_attempt_at, id`, `FOR UPDATE SKIP LOCKED`), set their `next_attempt_at = now + 60 s` and add 1 to `payment_attempts` in one committed statement, then for each call `Provider.Charge` with the same key and amount (5-second timeout, no transaction open): "succeeded" finalises as R3 (c), "declined" as R5, and any other outcome leaves it `pending` unless `payment_attempts >= MaxPaymentAttempts = 5`, in which case it becomes `failed` with `failure_reason = 'provider_unavailable'` and its hold goes back to `active`; and (b) claim refunds with `refund_status = 'pending' AND refund_next_attempt_at <= now` the same way (`refund_attempts + 1`, lease 60 s), call `Provider.Refund` with key `refund-<payment_key>`, and on success set `refund_status = 'succeeded'`, `refund_ref` and `refund_next_attempt_at = NULL`; a refund is never given up. Finalising SHALL be guarded by the current state (`WHERE status = 'pending'`, `WHERE refund_status = 'pending'`), so the request path and any number of reconcilers finish each booking and each refund exactly once. Under 3 concurrent `Reconcile` workers (`batchSize = 5`) over 15 due `pending` bookings whose charges already succeeded at the provider, all 15 SHALL end `confirmed` once, `inventory` SHALL move once per booking, `fake_provider_charges` SHALL still have 15 rows, and no worker SHALL return an error or deadlock. |
| R9 | `payment.Fake` SHALL implement `Provider` against `fake_provider_charges` and `fake_provider_refunds`, writing in its own transactions (never the caller's), with the behaviour by `paymentMethod` in section 6.4: `pm_card_ok` succeeds; `pm_card_declined` declines with `card_declined`; `pm_card_insufficient_funds` declines with `insufficient_funds`; `pm_card_timeout` records a successful charge and then blocks until the context is done and returns its error (a lost response); `pm_provider_down` returns `payment.ErrUnavailable` and records nothing; any other well-formed token declines with `invalid_payment_method`. A charge whose idempotency key already exists SHALL return the stored result at once without a new row (and `payment.ErrIdempotencyMismatch` if the amount, currency or method differ). A refund SHALL succeed only for a `succeeded` charge, for at most its amount, once per idempotency key. |
| R10 | (a) WHEN 20 concurrent `POST /bookings` from the hold's owner, with 20 distinct keys, `pm_card_ok` and one active hold, are released by a barrier, **exactly 1** SHALL return `201` and **exactly 19** SHALL return `409 hold_booked`, with zero `500`s, 1 `bookings` row and 1 `fake_provider_charges` row for that hold, and `held = 0`, `booked = 1` on every night of the fixture. (b) WHEN 20 concurrent `POST /bookings` with the **same** key and payload are released together, `bookings` and `fake_provider_charges` SHALL each have exactly 1 row for that hold, exactly 1 response SHALL be `201`, the other 19 SHALL each be `200` or `202` carrying the same booking `id`, zero SHALL be `409` or `500`, and `GET /bookings/{id}` SHALL then show `confirmed`. (c) WHEN 20 users each have one hold with `expires_at = T + 1 s`, and 20 concurrent `POST /bookings` (clock `T`, `pm_card_ok`) race 5 concurrent `ExpireHolds` workers (clock `T + 1 s`), every hold SHALL end in exactly one of two outcomes, `booked` with its booking `confirmed` and response `201`, or `expired` with response `409 hold_not_active`, with zero `500`s and zero deadlocks (`40P01`), and the inventory invariant (section 6.6) SHALL hold on every night. |
| R11 | `POST /holds/{id}/release` SHALL sit behind `RequireAuth` (`Cache-Control: no-store`), parse `{id}` with `hotel.ParseID` (`400` on `field: "id"` before Postgres), ignore any body and query, lock the hold row, and: return `404 not_found` when the hold does not exist or belongs to another user; return `200` with `{"data": Hold}` and change nothing when it is already `released`; return `409 hold_booked` when `booked`; return `409 hold_not_active` when `expired`, or `active` with `expires_at <= now`; otherwise set it to `released`, take one room per night off `inventory.held` (rows locked in `(room_type_id, night)` order), and return `200` with `{"data": Hold}` (`status: "released"`). A released hold SHALL no longer count toward 009 R15's 5-hold cap. |
| R12 | `POST /bookings/{id}/cancel` SHALL sit behind `RequireAuth` (`Cache-Control: no-store`), parse `{id}` with `hotel.ParseID`, ignore any body and query, and, in one transaction that locks the hold row, the booking row and then the stay's `inventory` rows in `(room_type_id, night)` order: return `404 not_found` when the booking does not exist or belongs to another user (admins included); return `200` with `{"data": Booking}` and change nothing when it is already `cancelled`; return `409 {"error": "booking_not_cancellable"}` when it is `pending` or `failed`; return `409 {"error": "cancellation_closed"}` when it is `confirmed` and `today >= check_in` (UTC); otherwise set it to `cancelled` with `cancelled_at = now`, give one room per night back (`booked - 1`), and, only when `free_cancellation` is true and `total_price > 0`, set `refund_amount = total_price`, `refund_status = 'pending'`, `refund_next_attempt_at = now + 30 s`. After that transaction commits, it SHALL call `Provider.Refund` (key `refund-<payment_key>`, 5-second timeout, detached context); on success record `succeeded` as R8 (b), on any other outcome leave the refund `pending` for the reconciler. It SHALL return `200` with `{"data": Booking}` either way. WHEN 20 concurrent cancels of the same confirmed, free-cancellation booking by its owner are released together, all 20 SHALL return `200` with the same `cancelledAt` and `refund.amount`, `booked` SHALL drop by exactly 1 per night, and `fake_provider_refunds` SHALL have exactly 1 row for it. |
| R13 | `GET /bookings/{id}` SHALL sit behind `RequireAuth` (`Cache-Control: no-store`), parse `{id}` with `hotel.ParseID`, and return `200` with `{"data": Booking}` for the caller's own booking in any status (including `failed`), else `404 not_found` (other users and admins included). `GET /bookings` SHALL sit behind `RequireAuth` (`Cache-Control: no-store`), ignore query parameters, and return `200` with `{"data": [Booking, ...]}` holding the caller's newest `MyTripsLimit = 50` bookings whose status is `pending`, `confirmed` or `cancelled`, ordered `created_at DESC, id DESC`, and `{"data": []}` when there are none. Unexpected Postgres errors SHALL return `500 internal_error` on both. |
| R14 | Bookings SHALL keep search and hotel detail consistent: confirming a booking SHALL leave `roomsLeft` on `GET /hotels/{id}` unchanged (the room moves from held to booked); cancelling a confirmed booking, releasing a hold, and a declined payment followed by the hold's expiry SHALL each give one room back on every night of the stay; and `booking.totalPrice` SHALL equal its hold's `totalPrice`, which equals the room type's `totalPrice` on `GET /hotels/{id}` before the hold (009 R11). After a mixed concurrent workload of 200 operations by 20 goroutines over two room types with overlapping stays (create hold, release, book with `pm_card_ok`, `pm_card_declined`, `pm_card_timeout` and `pm_provider_down`, cancel, `ExpireHolds`, `Reconcile`), there SHALL be zero `500`s and zero deadlocks (`40P01`), and the inventory invariant (section 6.6) SHALL hold on every night. |
| R15 | Every transaction that writes bookings, holds or inventory SHALL take its locks in the order: per-user advisory lock, then `holds` rows, then `bookings` rows, then `inventory` rows in `(room_type_id, night)` order, taking any subset of these but never one level after a lower one, and no transaction SHALL be open while `Provider.Charge` or `Provider.Refund` runs. |
| R16 | Neither `Cookie`, `Set-Cookie`, `roomlock_session`, raw database errors nor raw provider errors SHALL appear in HTTP response bodies, and neither `Cookie`, `Set-Cookie` nor `roomlock_session` SHALL appear in `slog` output, across all five new endpoints and the reconciler. Provider references (`charge_ref`, `refund_ref`) SHALL NOT appear in response bodies. |
| R17 | `api/openapi.yaml` SHALL bump `info.version` to `0.8.0` and document the five endpoints with exactly the statuses in section 6.8 (`POST /bookings`: `200`, `201`, `202`, `400`, `401`, `402`, `404`, `409`, `500`; `GET /bookings`: `200`, `401`, `500`; `GET /bookings/{id}`: `200`, `400`, `401`, `404`, `500`; `POST /bookings/{id}/cancel`: `200`, `400`, `401`, `404`, `409`, `500`; `POST /holds/{id}/release`: `200`, `400`, `401`, `404`, `409`, `500`), the `Booking` schema, `Hold.status` widened to `[active, expired, booked, released]`, and `Error.error` extended with `payment_declined`, `hold_booked`, `hold_not_active`, `too_many_bookings`, `booking_not_cancellable` and `cancellation_closed`. `make lint-api` SHALL pass with zero errors, `contract_test.go` SHALL cover every documented status of the five endpoints (every `409` code included) and assert `info.version == "0.8.0"` only in the new 010 contract test, and `web/src/lib/api/schema.ts` SHALL be regenerated in the same PR. |
| R18 | Against a local API and Postgres holding the default seed, plus 1,000 users with 1,000 active sessions and 5,000 historical bookings (5 per user: 4 `confirmed`, 1 `cancelled`, as built in section 6.7), with room type 1's `inventory` for `[today+7, today+10)` set to `total = 100, held = 0, booked = 0`, and `ANALYZE` run: (a) `POST /bookings` (`pm_card_ok`, a fresh key each time) on 55 holds created beforehand on that stay by 55 distinct seeded users (uncounted), 5 warm-up then 50 sequential requests, all `201`, SHALL have **p95 < 50 ms**; (b) `GET /bookings` with the session of one of those 55 users, who then has 6 bookings, 5 warm-up then 100 sequential requests, all `200`, SHALL have **p95 < 20 ms**; (c) `POST /bookings/{id}/cancel` on the 50 bookings counted in (a), each by its owner (free cancellation, refund through the fake provider), 5 warm-up on the warm-up bookings of (a) then 50 sequential requests, all `200`, SHALL have **p95 < 50 ms**. |

### Edge cases and failure modes

- **Unauthenticated requests** on any of the five endpoints fail at `RequireAuth` with `401 unauthorized` before any header, path or body check (R2, R11, R12, R13).
- **`Idempotency-Key` on `POST /bookings`**: missing, repeated, empty, padded (`" k"`), with a space or non-ASCII byte, or 129 bytes long fails R2 step (1); 1 and 128 bytes of `[A-Za-z0-9._:-]` pass; keys are case-sensitive. The same rules and messages as 009 (R2, R7).
- **Content type and body**: two `Content-Type` headers or a non-JSON media type fail step (2); empty body, `null`, `[]`, a primitive, more than 4,096 bytes, invalid UTF-8, unknown fields (`status`, `userId`, `totalPrice`), trailing tokens, or wrong types (`{"holdId": "7"}`, `7.5`, `1e2`, `9223372036854775808`, `{"paymentMethod": 5}`) fail step (3). Duplicate JSON keys follow Go's last-key-wins, as in 008 and 009 (R2).
- **`holdId`**: missing, `null`, `0` or negative fails step (4). An unknown or someone else's `holdId` passes R2 and returns `404 not_found` from R4, so a guest can't tell another guest's hold from a missing one (R4).
- **`paymentMethod`**: missing, `null`, `""`, `"PM_CARD_OK"`, `"card"`, `"pm_"`, `"pm_card-ok"` or a 68-byte token (`pm_` plus 65 characters) fails step (5); `"pm_a"` and `pm_` plus 64 characters pass. A well-formed token the fake doesn't know (`pm_card_unknown`) is not a validation error: the provider declines it with `invalid_payment_method` and the API returns `402` (R2, R5, R9).
- **Several failures at once** report the first in R2's order: a request with no `Idempotency-Key` and a bad body reports `Idempotency-Key`; a bad `holdId` and a bad `paymentMethod` report `holdId` (R2).
- **The hold is someone else's, booked, expired, released, or expires at exactly `now`**: `404`, `409 hold_booked`, or `409 hold_not_active`, checked in R4's order. `expires_at == now` counts as expired, as in 009 R5 (R4).
- **The hold expires while its payment is in flight**: it is `booked` from transaction 1 on, so the 009 sweeper (which only touches `active` holds) can't release a room that is being paid for. If the payment is then declined, the hold goes back to `active` with its old `expires_at`, and the next sweep releases it (R5, section 6.7 (i) to (l)).
- **Declined card, then a retry**: the first request records the key with a `failed` booking; repeating that key returns the same `402`. A new key on the same unexpired hold starts a new booking, because `bookings_one_live_per_hold` ignores `failed` rows (R5, R7).
- **Same key, different body**: `409 idempotency_conflict` whatever the first booking's state, even if it was declined (R7).
- **Same key while the first request is still paying**: the second waits for the advisory lock only during transaction 1, then finds the `pending` booking and returns `202` at once; it never calls the provider (R7, R10 (b)).
- **The client disconnects during payment**: the charge and transaction 2 run on a detached context, so the booking is still finished and a retry with the same key returns it (R3, R7).
- **The pod is killed between charge and transaction 2**, or transaction 2 fails: the booking stays `pending`; 30 seconds after it was created the reconciler retries the charge with the same key, the provider returns the stored result, and the booking is finished. A rolling deploy gives a pod 10 seconds to drain (spec 001), more than the 5-second payment timeout, so this is rare (R6, R8).
- **The provider is down**: the booking stays `pending` and the room stays held while the reconciler retries every 60 seconds; after the 5th attempt (about 4.5 minutes) it is `failed` with `provider_unavailable` and the hold goes back to `active`, to be swept if it has expired (R8). This is only safe because the fake records nothing when it is down; section 10 records what a real provider would need.
- **Too many upcoming bookings**: an 11th `pending` or `confirmed` booking with `check_out > today` returns `409 too_many_bookings`. Past stays, `cancelled` and `failed` bookings don't count. A replay of an existing key still answers from R7 even at the cap (R4, R7).
- **Cancel on or after check-in day**: `409 cancellation_closed`; the day before check-in is the last day to cancel (R12).
- **Cancel a non-refundable booking**: allowed before check-in day; the room goes back on sale and `refund` is `null` (R12).
- **Cancel a free-cancellation booking whose total is `0.00`**: cancelled with no refund, since the table refuses a refund of `0` (R1, R12).
- **Cancel twice, or 20 times at once**: the first cancels; the rest get `200` with the same booking and never refund again (R12).
- **The refund call fails**: the booking is already `cancelled` and the room is back on sale; the response shows `refund.status: "pending"` and the reconciler retries until it succeeds (R8, R12).
- **Release a hold twice**: the second returns `200` with the `released` hold and changes nothing. Release after booking: `409 hold_booked`; after expiry: `409 hold_not_active` (R11).
- **Malformed `{id}`** on `GET /bookings/{id}`, cancel or release (`0`, `-1`, `01`, `+1`, `abc`, `9223372036854775808`): `400` on `field: "id"` before Postgres, as 004 and 009 (R11, R12, R13).
- **Stray query parameters** on any of the five endpoints are ignored, as on 008's and 009's endpoints.
- **A user with no bookings** gets `{"data": []}`, never `null`; a user with more than 50 sees the newest 50 (R13).
- **`seed -reset`** truncates `bookings` with `holds` and restarts `bookings.id` at 1; users, sessions and the fake provider's ledger are kept. New bookings get new random `payment_key`s, so their provider keys never meet the old ledger rows (R1).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: for every input, the spec says what happens when it is repeated, empty (`x=`), malformed, too long, or at each boundary, and in what order the checks run when several fail at once.
- [x] P4: every performance requirement names the exact request (all parameters), the data it runs on, the number of requests and warm-up, so anyone can re-measure it.

### Assumptions

- A booking is for the hold it was made from: one room of one room type for the hold's stay and guests. Multi-room bookings are not planned (009).
- Prices are in THB, as everywhere else in the API.
- The fake provider is the only provider. Its ledger tables live in Roomlock's database only so that it survives restarts and is shared by both pods in a rolling deploy; no other package reads them.
- A 5-second payment timeout is acceptable to a guest at checkout, and is shorter than spec 001's 10-second shutdown drain.
- The reconciler's 30-second grace before it first looks at a `pending` booking is longer than the request path can take (5 seconds of payment plus a few milliseconds of SQL).
- Local dev runs Postgres 16 and Docker Compose and staging run 17; nothing here differs between them.

## 6. Design

### 6.1 Migration (`api/migrations/000005_bookings.{up,down}.sql`)

`000005_bookings.up.sql`:

```sql
-- Spec 010 R1: bookings, the hold states they need, and the fake provider's ledger.

-- A hold is 'booked' once a booking takes it, 'released' when its owner lets it go.
ALTER TABLE holds DROP CONSTRAINT holds_status_check;
ALTER TABLE holds ADD CONSTRAINT holds_status_check
    CHECK (status IN ('active', 'expired', 'booked', 'released'));

CREATE TABLE bookings (
    id                     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id                BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    hold_id                BIGINT NOT NULL REFERENCES holds (id) ON DELETE CASCADE,
    status                 TEXT NOT NULL CHECK (status IN ('pending', 'confirmed', 'failed', 'cancelled')),
    payment_method         TEXT NOT NULL CHECK (payment_method ~ '^pm_[a-z0-9_]{1,64}$'),
    total_price            NUMERIC(12, 2) NOT NULL CHECK (total_price >= 0),
    free_cancellation      BOOLEAN NOT NULL,
    idempotency_key        TEXT NOT NULL CHECK (octet_length(idempotency_key) BETWEEN 1 AND 128),
    -- Provider idempotency keys are built from this, never from id: seed -reset restarts id.
    payment_key            UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    payment_attempts       INTEGER  NOT NULL DEFAULT 1 CHECK (payment_attempts >= 1),
    next_attempt_at        TIMESTAMPTZ,
    charge_ref             TEXT,
    failure_reason         TEXT CHECK (failure_reason IN ('card_declined', 'insufficient_funds', 'invalid_payment_method', 'provider_unavailable')),
    refund_amount          NUMERIC(12, 2) CHECK (refund_amount > 0),
    refund_status          TEXT CHECK (refund_status IN ('pending', 'succeeded')),
    refund_attempts        INTEGER  NOT NULL DEFAULT 0 CHECK (refund_attempts >= 0),
    refund_next_attempt_at TIMESTAMPTZ,
    refund_ref             TEXT,
    created_at             TIMESTAMPTZ NOT NULL,
    confirmed_at           TIMESTAMPTZ,
    cancelled_at           TIMESTAMPTZ,
    CONSTRAINT bookings_user_idempotency_key_uniq UNIQUE (user_id, idempotency_key),
    -- Each column is set in exactly the states that own it (section 6.2).
    CONSTRAINT bookings_pending_fields   CHECK ((status = 'pending') = (next_attempt_at IS NOT NULL)),
    CONSTRAINT bookings_charged_fields   CHECK ((status IN ('confirmed', 'cancelled')) = (charge_ref IS NOT NULL)
                                             AND (status IN ('confirmed', 'cancelled')) = (confirmed_at IS NOT NULL)),
    CONSTRAINT bookings_failed_fields    CHECK ((status = 'failed') = (failure_reason IS NOT NULL)),
    CONSTRAINT bookings_cancelled_fields CHECK ((status = 'cancelled') = (cancelled_at IS NOT NULL)),
    CONSTRAINT bookings_refund_fields    CHECK (
        (refund_amount IS NULL) = (refund_status IS NULL)
        AND (refund_amount IS NULL OR (status = 'cancelled' AND refund_amount <= total_price))
        AND (refund_status IS NOT DISTINCT FROM 'pending') = (refund_next_attempt_at IS NOT NULL)
        AND (refund_status IS NOT DISTINCT FROM 'succeeded') = (refund_ref IS NOT NULL))
);

-- At most one booking that is not 'failed' per hold: a declined card frees the hold for another try.
CREATE UNIQUE INDEX bookings_one_live_per_hold ON bookings (hold_id) WHERE status <> 'failed';
-- My trips: newest first, per user.
CREATE INDEX bookings_user_created_idx ON bookings (user_id, created_at DESC, id DESC);
-- The reconciler's two work queues stay tiny: rows leave them when resolved.
CREATE INDEX bookings_payment_due_idx ON bookings (next_attempt_at, id) WHERE status = 'pending';
CREATE INDEX bookings_refund_due_idx  ON bookings (refund_next_attempt_at, id) WHERE refund_status = 'pending';

-- The fake payment provider's own ledger. With a real provider this data lives at the
-- provider; only internal/payment's Fake reads or writes these tables.
CREATE TABLE fake_provider_charges (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    idempotency_key TEXT NOT NULL UNIQUE,
    payment_method  TEXT NOT NULL,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount >= 0),
    currency        TEXT NOT NULL CHECK (currency = 'THB'),
    status          TEXT NOT NULL CHECK (status IN ('succeeded', 'declined')),
    decline_code    TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((status = 'declined') = (decline_code IS NOT NULL))
);

CREATE TABLE fake_provider_refunds (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    charge_id       BIGINT NOT NULL REFERENCES fake_provider_charges (id),
    idempotency_key TEXT NOT NULL UNIQUE,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

`000005_bookings.down.sql`:

```sql
DROP TABLE IF EXISTS fake_provider_refunds;
DROP TABLE IF EXISTS fake_provider_charges;
DROP TABLE IF EXISTS bookings;
-- Fails, and so stops the down migration, while any hold is 'booked' or 'released':
-- rewriting them would make inventory.held and inventory.booked lie.
ALTER TABLE holds DROP CONSTRAINT holds_status_check;
ALTER TABLE holds ADD CONSTRAINT holds_status_check CHECK (status IN ('active', 'expired'));
```

Notes:

- **`holds_status_check` is the name Postgres gave 009's inline `CHECK`** (checked with `\d holds`, section 6.7). Replacing it rescans `holds` under an `ACCESS EXCLUSIVE` lock; with at most a few thousand holds on staging this takes milliseconds, so `NOT VALID` plus `VALIDATE CONSTRAINT` isn't worth the extra step.
- **Foreign keys.** `user_id ... ON DELETE RESTRICT` matches 009: a user with bookings can't be deleted by accident. `hold_id ... ON DELETE CASCADE` keeps `seed -reset` and test cleanup working (`DELETE FROM hotels` cascades to `room_types`, `holds` and now `bookings`). `bookings.user_id` always equals the hold's `user_id`; the code sets it from the locked hold and R4 (a) refuses anyone else's hold, so the duplicate column only serves the per-user indexes.
- **`bookings_user_created_idx`** serves both "My trips" (R13) and R4 (d)'s upcoming-bookings count. `bookings_user_idempotency_key_uniq` serves R7's replay lookup.
- **The fake's ledger has no foreign key to `bookings`.** It stands in for another company's database, so `seed -reset` leaves it alone, like a real provider's records.
- **Provider keys come from `payment_key`, not `id`.** `seed -reset` runs `TRUNCATE hotels RESTART IDENTITY CASCADE`, which empties `bookings` and restarts `bookings.id` at 1 while the fake's ledger keeps its rows. A key built from `id` would make the first booking after a reset collide with the old `booking-1` charge: the fake would return the stale charge, or `ErrIdempotencyMismatch` if the amount differed. A random UUID per booking (`gen_random_uuid()`, built into PostgreSQL 13 and later) never repeats, and a real provider would need the same property, since its records outlive ours.

### 6.2 States and null handling (P3)

```mermaid
stateDiagram-v2
    direction LR
    state "Hold" as H {
        [*] --> active: POST /holds (009)
        active --> expired: sweeper, expires_at <= now (009)
        active --> released: POST /holds/{id}/release (R11)
        active --> booked: POST /bookings, transaction 1 (R3)
        booked --> active: payment declined or given up (R5, R8)
    }
    state "Booking" as B {
        [*] --> pending: transaction 1 (R3)
        pending --> confirmed: charge succeeded (R3, R8)
        pending --> failed: declined, or 5 unknown attempts (R5, R8)
        confirmed --> cancelled: POST /bookings/{id}/cancel (R12)
    }
```

A `booked` hold stays `booked` after its booking is confirmed or cancelled; it is history from then on, and only the booking moves. Its room is counted by the booking: in `held` while the booking is `pending`, in `booked` while it is `confirmed`, and in neither once it is `cancelled`.

Which columns are set in which state (enforced by the `CHECK`s in 6.1):

| Booking state | `next_attempt_at` | `charge_ref`, `confirmed_at` | `failure_reason` | `cancelled_at` | `refund_*` |
| --- | --- | --- | --- | --- | --- |
| `pending` | set | NULL | NULL | NULL | NULL |
| `confirmed` | NULL | set | NULL | NULL | NULL |
| `failed` | NULL | NULL | set | NULL | NULL |
| `cancelled` | NULL | set | NULL | set | all NULL (no refund) or `amount` + `status` set; `next_attempt_at` set while `pending`, `ref` set once `succeeded` |

Null handling:

| Value | Can be NULL or missing? | Go type | JSON |
| --- | --- | --- | --- |
| `bookings.id`, `user_id`, `hold_id`, `status`, `payment_method`, `total_price`, `free_cancellation`, `created_at` | No | `int64`, `int64`, `int64`, `Status`, `string`, `string` (`total_price::text AS total_price_text`), `bool`, `time.Time` | `id`, `holdId`, `status`, `totalPrice`, `freeCancellation`, `createdAt` always present; `user_id` and `payment_method` never serialised |
| Stay fields from `JOIN holds`, `room_types`, `hotels` (`hotel_id`, `hotels.name`, `room_type_id`, `room_types.name`, `check_in`, `check_out`, `guests`) | No (`NOT NULL` columns, inner joins on `NOT NULL` foreign keys) | `int64`, `string`, `int64`, `string`, `time.Time`, `time.Time`, `int` | `hotelId`, `hotelName`, `roomTypeId`, `roomTypeName`, `checkIn`, `checkOut` (`YYYY-MM-DD`), `nights`, `guests` always present |
| `confirmed_at`, `cancelled_at` | Yes (by state) | `*time.Time` | `confirmedAt`, `cancelledAt`: RFC 3339 UTC string, or `null` (always present) |
| `failure_reason` | Yes (set only when `failed`) | `*string` | `failureReason`: one of four codes, or `null` (always present) |
| `refund_amount`, `refund_status` | Yes (both NULL when no refund is owed) | `*string` (`refund_amount::text AS refund_amount_text`), `*string` | `refund`: `{"amount": "6732.00", "status": "pending"}`, or `null` when both are NULL (always present) |
| `next_attempt_at`, `refund_next_attempt_at`, `payment_attempts`, `refund_attempts`, `charge_ref`, `refund_ref`, `idempotency_key`, `payment_key` | Some yes (`payment_key` no) | `*time.Time`, `*time.Time`, `int`, `int`, `*string`, `*string`, `string`, `string` (`payment_key::text AS payment_key_text`) (internal only) | Never serialised (R16) |
| `POST /bookings` body fields (`holdId`, `paymentMethod`) | Missing or `null` in input | `*int64`, `*string` in the decode struct | Nil fails R2 steps (4), (5) |
| `GET /bookings` with no rows | Empty result | `[]Booking{}` (made non-nil before encoding) | `{"data": []}` |
| Missing hold or booking, or another user's (`pgx.ErrNoRows`) | Missing at runtime | `hold.ErrNotFound`, `booking.ErrNotFound` | `404 {"error": "not_found"}` |
| R4 (d) upcoming count | No (`COUNT(*)`) | `int` | Internal |
| Fake ledger `decline_code` | Yes (NULL unless declined) | `string` (`""` when NULL, via `COALESCE(decline_code, '')`) | Internal; mapped to `failure_reason` |
| `Error.details` | Optional | `*FieldError`, `omitempty` | Present on `400`, `402` and `409 idempotency_conflict`; absent on every other error |

### 6.3 Locking and the request flows

**Lock order (R15).** Every transaction takes locks top-down through this list, skipping levels it doesn't need:

1. the per-user advisory lock (`hold:user:<id>` in 009's `CreateHold`, `booking:user:<id>` in transaction 1 of `Book`);
2. `holds` rows;
3. `bookings` rows;
4. `inventory` rows, `ORDER BY room_type_id, night`.

| Transaction | 1 | 2 | 3 | 4 |
| --- | --- | --- | --- | --- |
| 009 `CreateHold` | hold:user | (insert only) | | yes |
| 009 `ExpireHolds` | | `active` holds, `SKIP LOCKED` | | yes |
| `ReleaseHold` (R11) | | the hold | | yes |
| `Book` transaction 1 (R3) | booking:user | the hold | (insert) | |
| `Book` transaction 2, succeeded (R3) | | the hold | the booking | yes |
| `Book` transaction 2, declined (R5) | | the hold | the booking | |
| Reconciler claim (R8) | | | due bookings, `SKIP LOCKED` | |
| Reconciler finalise (R8) | | the hold | the booking | yes (when succeeded) |
| `Cancel` (R12) | | the hold | the booking | yes |
| Refund finalise (R8, R12) | | | the booking | |

Because every transaction walks the list in the same direction, no two can wait on each other in a cycle, so none can deadlock (R10 (c), R14). Two details keep this true: transaction 1 inserts the booking only after it has locked the hold row, so the `bookings_one_live_per_hold` uniqueness check can never wait on another hold-holder; and the reconciler's claim commits before any finalise starts. No transaction is open while the provider runs.

**`POST /bookings`.**

```mermaid
sequenceDiagram
    participant C as Client
    participant A as API
    participant D as Postgres
    participant P as Provider (fake)
    C->>A: POST /bookings {holdId, paymentMethod}, Idempotency-Key
    A->>A: R2 validation
    A->>D: Tx 1: advisory lock, key lookup (R7), lock hold (R4), cap (R4 d)
    alt replay or R4 error
        D-->>A: rollback
        A-->>C: 200 / 202 / 402 / 404 / 409
    else fresh
        A->>D: insert booking 'pending', hold 'booked', COMMIT
        A->>P: Charge(booking-<payment_key>, 6732.00 THB, pm_...) [5 s, detached ctx]
        alt succeeded
            A->>D: Tx 2: lock hold, booking, nights; held-1 booked+1; 'confirmed'
            A-->>C: 201 Booking
        else declined
            A->>D: Tx 2: lock hold, booking; 'failed'; hold 'active'
            A-->>C: 402 payment_declined
        else timeout or error
            A-->>C: 202 Booking (pending)
            Note over A,D: reconciler retries Charge(booking-<payment_key>) after 30 s
        end
    end
```

Transaction 1 SQL (the parts that differ from 009):

```sql
SELECT pg_advisory_xact_lock(hashtextextended($1, 0));          -- 'booking:user:<id>'

-- R7: replay or conflict.
SELECT id, hold_id, payment_method, status FROM bookings WHERE user_id = $1 AND idempotency_key = $2;

-- R4 (a) to (c): the hold, locked; NULL row means 404.
SELECT h.status, h.expires_at, rt.free_cancellation, h.total_price::text AS total_price_text
FROM holds h JOIN room_types rt ON rt.id = h.room_type_id
WHERE h.id = $1 AND h.user_id = $2
FOR UPDATE OF h;

-- R4 (d): upcoming bookings.
SELECT COUNT(*)::int
FROM bookings b JOIN holds h ON h.id = b.hold_id
WHERE b.user_id = $1 AND b.status IN ('pending', 'confirmed') AND h.check_out > $2;   -- $2 = today (UTC)

INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
                      idempotency_key, next_attempt_at, created_at)
VALUES ($1, $2, 'pending', $3, $4, $5, $6, $7 + INTERVAL '30 seconds', $7)
RETURNING id, payment_key::text AS payment_key_text;
UPDATE holds SET status = 'booked' WHERE id = $2 AND status = 'active';
```

Transaction 2 on success (also used by the reconciler):

```sql
SELECT 1 FROM holds WHERE id = $hold FOR UPDATE;
SELECT status FROM bookings WHERE id = $booking FOR UPDATE;      -- not 'pending': no-op, return it
SELECT 1 FROM inventory
WHERE room_type_id = $rt AND night >= $in AND night < $out
ORDER BY room_type_id, night FOR UPDATE;
UPDATE inventory SET held = held - 1, booked = booked + 1
WHERE room_type_id = $rt AND night >= $in AND night < $out;       -- must touch exactly `nights` rows
UPDATE bookings SET status = 'confirmed', charge_ref = $ref, confirmed_at = $now, next_attempt_at = NULL
WHERE id = $booking AND status = 'pending';
```

Transaction 2 on decline: lock the hold, lock the booking, then `UPDATE bookings SET status = 'failed', failure_reason = $code, next_attempt_at = NULL WHERE id = $booking AND status = 'pending'` and, only if that updated a row, `UPDATE holds SET status = 'active' WHERE id = $hold AND status = 'booked'`.

**Cancel (R12).** One transaction: lock the hold, lock the booking, check state and date, lock the nights in order, `booked - 1`, set `cancelled` and the refund columns (the `CASE` in section 6.7 (f)), commit. Then the refund call and its own short transaction: `UPDATE bookings SET refund_status = 'succeeded', refund_ref = $ref, refund_next_attempt_at = NULL WHERE id = $1 AND refund_status = 'pending'`. The room is given back first because a cancelled guest won't use it and the hotel can sell it again at once; the refund is an obligation the reconciler keeps retrying until it is met.

**Release (R11).** One transaction: lock the hold, check state, lock the nights in order, `held - 1`, set `released`.

**Reconciler claim (R8).**

```sql
UPDATE bookings b
SET next_attempt_at = $1 + INTERVAL '60 seconds',
    payment_attempts = b.payment_attempts + 1
FROM (SELECT id FROM bookings
      WHERE status = 'pending' AND next_attempt_at <= $1
      ORDER BY next_attempt_at, id
      LIMIT $2
      FOR UPDATE SKIP LOCKED) due
WHERE b.id = due.id
RETURNING b.id, b.hold_id, b.payment_key::text AS payment_key_text, b.total_price::text AS total_price_text, b.payment_method, b.payment_attempts;
```

The refund claim is the same over `refund_status = 'pending' AND refund_next_attempt_at <= $1`, adding 1 to `refund_attempts`. The lease means a booking claimed by a pod that then dies is picked up again 60 seconds later. Attempts are counted at claim time, so a crash can't make a booking retry forever: the request path is attempt 1 and claims are attempts 2 to 5, so after the fifth unknown answer the booking fails.

### 6.4 Packages

**`api/internal/payment`** (new):

```go
// Provider is a payment provider. A nil error means the answer is definitive;
// any error means the outcome is unknown and the caller must not assume either way.
type Provider interface {
    Charge(ctx context.Context, req ChargeRequest) (Charge, error)
    Refund(ctx context.Context, req RefundRequest) (Refund, error)
}

type ChargeRequest struct {
    IdempotencyKey string // "booking-" + bookings.payment_key
    PaymentMethod  string // "pm_card_ok"
    Amount         string // decimal text, "6732.00"; never a float
    Currency       string // "THB"
}
type ChargeStatus string // "succeeded" | "declined"
type Charge struct {
    Ref         string // "ch_fake_17"
    Status      ChargeStatus
    DeclineCode string // set only when declined
}
type RefundRequest struct{ IdempotencyKey, ChargeRef, Amount string }
type Refund struct{ Ref string } // "re_fake_3"

var (
    ErrUnavailable         = errors.New("payment provider unavailable")
    ErrIdempotencyMismatch = errors.New("idempotency key reused with a different request")
)

func NewFake(db DB) *Fake
```

`Fake` behaviour by `paymentMethod` (R9):

| Token | First call with a new key | Later calls with the same key |
| --- | --- | --- |
| `pm_card_ok` | records `succeeded`, returns it | returns the stored charge |
| `pm_card_declined` | records `declined`, `card_declined` | stored result |
| `pm_card_insufficient_funds` | records `declined`, `insufficient_funds` | stored result |
| `pm_card_timeout` | records `succeeded`, commits, then waits for `ctx.Done()` and returns `ctx.Err()` | returns the stored `succeeded` charge at once |
| `pm_provider_down` | records nothing, returns `ErrUnavailable` | same, every time |
| any other `pm_...` | records `declined`, `invalid_payment_method` | stored result |

The fake inserts with `INSERT ... ON CONFLICT (idempotency_key) DO NOTHING RETURNING ...`; when no row comes back it reads the stored row and compares amount, currency and method. Refunds look up the charge by `ref`, refuse a non-`succeeded` charge or an amount above it (`ErrIdempotencyMismatch` style error, unknown outcome to the caller), and insert once per key the same way.

**`api/internal/booking`** (new):

```go
const (
    PaymentTimeout             = 5 * time.Second
    PaymentGrace               = 30 * time.Second // before the reconciler first looks
    AttemptLease               = 60 * time.Second
    MaxPaymentAttempts         = 5
    ReconcileInterval          = 15 * time.Second
    ReconcileBatchSize         = 20
    MaxUpcomingBookingsPerUser = 10
    MyTripsLimit               = 50
    Currency                   = "THB"
)

type Status string // pending, confirmed, failed, cancelled

type Booking struct {
    ID, HoldID, HotelID, RoomTypeID int64
    HotelName, RoomTypeName        string
    CheckIn, CheckOut              time.Time // UTC midnight
    Nights, Guests                 int
    TotalPrice                     string
    Status                         Status
    FreeCancellation               bool
    FailureReason                  *string
    CreatedAt                      time.Time
    ConfirmedAt, CancelledAt       *time.Time
    Refund                         *Refund // nil when no refund is owed
}
type Refund struct{ Amount, Status string }

type BookInput struct {
    UserID, HoldID                int64
    PaymentMethod, IdempotencyKey string
}
type Outcome int // Confirmed (new), Replayed, Pending, Declined
type BookResult struct {
    Booking Booking
    Outcome Outcome
}

var (
    ErrNotFound            = errors.New("not found")
    ErrHoldBooked          = errors.New("hold already booked")
    ErrHoldNotActive       = errors.New("hold expired or released")
    ErrTooManyBookings     = errors.New("too many upcoming bookings")
    ErrIdempotencyConflict = errors.New("idempotency key reused with different parameters")
    ErrNotCancellable      = errors.New("booking is pending or failed")
    ErrCancellationClosed  = errors.New("check-in day has started")
)

func NewService(db DB, provider payment.Provider, paymentTimeout time.Duration) *Service
func (s *Service) Book(ctx context.Context, in BookInput, now time.Time) (BookResult, error)
func (s *Service) Cancel(ctx context.Context, id, userID int64, now time.Time) (Booking, error)
func (s *Service) Get(ctx context.Context, id, userID int64) (Booking, error)
func (s *Service) List(ctx context.Context, userID int64) ([]Booking, error)
func (s *Service) Reconcile(ctx context.Context, now time.Time, batchSize int) (int, error)
func RunReconciler(ctx context.Context, r Reconciler, interval time.Duration, batchSize int,
    now func() time.Time, logger *slog.Logger)
```

`Book` returns `Declined` as an outcome, not an error, because a declined card is a normal answer that still recorded a booking (R7 replays it). `Replayed` covers `confirmed` and `cancelled`; `Pending` covers both a fresh unknown outcome and a replay of a `pending` booking; a replay of a `failed` booking returns `Declined`. `paymentTimeout <= 0` means `PaymentTimeout`, so tests can pass a few milliseconds and `pm_card_timeout` doesn't slow the suite. `RunReconciler` follows 009's `RunExpiry`: `interval <= 0` means `ReconcileInterval`, `batchSize <= 0` means `ReconcileBatchSize`, it drains while a pass returns a full batch, and it doesn't log errors after `ctx` is cancelled.

**`api/internal/hold`**: `StatusBooked = "booked"`, `StatusReleased = "released"`, `ErrBooked`, `ErrNotActive`, and `func (r *Repository) ReleaseHold(ctx, id, userID int64, now time.Time) (Hold, error)`. `EffectiveStatus` is unchanged: only an `active` hold can read as `expired`.

### 6.5 HTTP layer and wiring

- `Deps` gains `Bookings BookingService` (an interface over `Book`, `Cancel`, `Get`, `List`) and `HoldService` gains `ReleaseHold`.
- Routes: `/bookings` group with `noStore` and `requireAuth`: `POST /`, `GET /`, `GET /{id}`, `POST /{id}/cancel`; and `POST /holds/{id}/release` inside the existing `/holds` group.
- `createBooking` reuses `hold.ValidateIdempotencyKey` and `decodeJSONObject`, then validates `holdId` and `paymentMethod` with a new `booking.ValidateBookInput` (R2), takes `now := Deps.Now().UTC()` once, and maps outcomes and errors: `Confirmed → 201`, `Replayed → 200`, `Pending → 202`, `Declined → 402`, `ErrNotFound → 404`, `ErrHoldBooked`, `ErrHoldNotActive`, `ErrTooManyBookings`, `ErrIdempotencyConflict → 409` with their codes, anything else `500` (logged without the request's headers).
- `cmd/api/main.go` builds `payment.NewFake(pool)` and `booking.NewService(pool, fake, booking.PaymentTimeout)` and starts `booking.RunReconciler` on `cleanupCtx` with `wg`, next to the session cleanup and hold expiry loops.

### 6.6 The inventory invariant

For fixtures whose nights start at `held = 0` and `booked = 0` (the seed's `booked` values are other guests' bookings, so the seed can't be checked this way), after any sequence of operations, for every `(room_type_id, night)`:

- `held` = holds covering the night with `status = 'active'` (swept or not) + holds with `status = 'booked'` whose booking is `pending`;
- `booked` = bookings with `status = 'confirmed'` whose hold covers the night.

```sql
SELECT i.room_type_id, i.night, i.held, i.booked,
       (SELECT COUNT(*) FROM holds h
        WHERE h.room_type_id = i.room_type_id AND i.night >= h.check_in AND i.night < h.check_out
          AND (h.status = 'active'
               OR (h.status = 'booked' AND EXISTS (
                     SELECT 1 FROM bookings b WHERE b.hold_id = h.id AND b.status = 'pending')))) AS want_held,
       (SELECT COUNT(*) FROM bookings b JOIN holds h ON h.id = b.hold_id
        WHERE h.room_type_id = i.room_type_id AND i.night >= h.check_in AND i.night < h.check_out
          AND b.status = 'confirmed') AS want_booked
FROM inventory i
WHERE i.room_type_id = ANY($1);   -- the test's room types; every row must have held = want_held, booked = want_booked
```

R10 (c) and R14 run this after their workloads. 009's tests keep passing unchanged, because a world with no bookings is the same invariant with the second term zero.

### 6.7 Prototype against PostgreSQL and the seed (P1)

Run on 2026-12-17 with PostgreSQL 16 (the dev container's), the default seed (500 hotels, 1,509 room types, 135,810 inventory rows), migrations `000001` to `000004`, then the R1 migration above. The SQL is what section 6.3 describes, with literal values for the parameters.

**Migration.** `up`, `down`, `up` all succeeded. After review round 1 the changed migration (with `payment_key` and the split `bookings_charged_fields`) was run again on a fresh database: `up`, `down`, `up` succeeded, an insert returned a generated `payment_key`, and a `pending` row with only `charge_ref` set, or only `confirmed_at` set, was each refused by `bookings_charged_fields`. `\d holds` before the change showed the constraint name the migration drops: `"holds_status_check" CHECK (status = ANY (ARRAY['active'::text, 'expired'::text]))`.

**The flow on room type 1** (hotel 1 "Harbour Bangkok Residence", "Standard Double", capacity 2, `free_cancellation` true), stay 2026-12-24 to 2026-12-27 (today + 7, 3 nights). Its nights started at `total` 3, 3, 3 and `booked` 0, 2, 0, so 12-25 is the bottleneck with 1 free room. One guest, one hold (009's SQL), then the booking steps. Detail is 004's room query restricted to room type 1.

```text
--- (a) hotel 1 detail for room type 1 after the hold (004 room query)
 id | available | rooms_left | total_price_text
----+-----------+------------+------------------
  1 | f         |          0 |

--- (b) start booking: Tx 1 (advisory lock, hold row, insert pending booking)
 status | unexpired | free_cancellation
--------+-----------+-------------------
 active | t         | t
INSERT 0 1
UPDATE 1
COMMIT

--- (c) charge succeeded: Tx 2 (hold row, booking row, inventory nights in order)
   night    | held | booked
------------+------+--------
 2026-12-24 |    1 |      0
 2026-12-25 |    1 |      2
 2026-12-26 |    1 |      0
UPDATE 3
  status   | total_price_text
-----------+------------------
 confirmed | 6732.00

--- (d) detail after confirm: rooms_left unchanged
 id | available | rooms_left | total_price_text
----+-----------+------------+------------------
  1 | f         |          0 |
   night    | total | held | booked
------------+-------+------+--------
 2026-12-24 |     3 |    0 |      1
 2026-12-25 |     3 |    0 |      3
 2026-12-26 |     3 |    0 |      1

--- (e) the illegal combination is refused by the table: confirmed without charge_ref
ERROR:  new row for relation "bookings" violates check constraint "bookings_charged_fields"

--- (f) cancel (free cancellation, today 2026-12-17 < check-in): hold, booking, nights
UPDATE 3
  status   | refund_amount_text | refund_status
-----------+--------------------+---------------
 cancelled | 6732.00            | pending

--- (g) detail after cancel: the room is back
 id | available | rooms_left | total_price_text
----+-----------+------------+------------------
  1 | t         |          1 | 6732.00

--- (h) inventory invariant for room type 1 (fixture nights started with held = 0)
   night    | held | expected_held | seed_booked
------------+------+---------------+-------------
 2026-12-24 |    0 |             0 |           0
 2026-12-25 |    0 |             0 |           2
 2026-12-26 |    0 |             0 |           0
```

The cancel in (f) set the refund columns with:

```sql
UPDATE bookings SET status = 'cancelled', cancelled_at = $now,
       refund_amount = CASE WHEN free_cancellation AND total_price > 0 THEN total_price END,
       refund_status = CASE WHEN free_cancellation AND total_price > 0 THEN 'pending' END,
       refund_next_attempt_at = CASE WHEN free_cancellation AND total_price > 0 THEN $now + INTERVAL '30 seconds' END
WHERE id = $booking AND status = 'confirmed';
```

What this shows for R14: the hold took the last room on 12-25 (a); confirming moved it from `held` to `booked` and `rooms_left` stayed 0 (d); cancelling gave it back, and the detail price after cancel (6732.00) is the booking's total, which was the hold's total, which was summed from the same nights (g). In (h), `booked` minus confirmed bookings equals the seed's own `booked` values (0, 2, 0), so the books balance.

**The failure path** (a second hold on the same nights, booked with `pm_card_declined`; the sweeper is 009's `expireSQL` run with `now = 2026-12-17 15:00Z`, after the hold's `expires_at` of 14:40):

```text
--- (i) the 009 sweeper at 15:00 (past expires_at) leaves a booked hold alone
 expired_holds | updated_nights
---------------+----------------
             0 |              0
 status
--------
 booked

--- (j) a second live booking for the same hold is refused by bookings_one_live_per_hold
ERROR:  duplicate key value violates unique constraint "bookings_one_live_per_hold"

--- (k) declined: booking failed, hold back to active (compensating step); inventory untouched
 status | failure_reason
--------+----------------
 failed | card_declined
 status
--------
 active

--- (l) the hold expired during the payment, so the next sweep releases its room
 expired_holds | updated_nights
---------------+----------------
             1 |              3
 status  |   night    | held
---------+------------+------
 expired | 2026-12-24 |    0
 expired | 2026-12-25 |    0
 expired | 2026-12-26 |    0
```

**Plans.** For these, 1,000 users with 5 bookings each were added (4 `confirmed`, 1 `cancelled`, each on its own `booked` hold, no inventory change), 20 of them then set to `pending`, and `ANALYZE` run. This is also the dataset R18 adds to the seed.

```text
 status    | count
-----------+-------
 cancelled |  1001
 confirmed |  3980
 pending   |    20

--- My trips for one user
 Limit (actual rows=5 loops=1)
   ->  Sort (actual rows=5 loops=1)
         Sort Key: b.created_at DESC, b.id DESC
         ->  Nested Loop (actual rows=5 loops=1)
               ->  Nested Loop (actual rows=5 loops=1)
                     ->  Nested Loop (actual rows=5 loops=1)
                           ->  Bitmap Heap Scan on bookings b (actual rows=5 loops=1)
                                 Recheck Cond: (user_id = 502)
                                 Filter: (status <> 'failed'::text)
                                 ->  Bitmap Index Scan on bookings_user_created_idx (actual rows=5 loops=1)
                                       Index Cond: (user_id = 502)
                           ->  Index Scan using holds_pkey on holds h (actual rows=1 loops=5)
                     ->  Index Scan using room_types_pkey on room_types rt (actual rows=1 loops=5)
               ->  Index Scan using hotels_pkey on hotels ho (actual rows=1 loops=5)

--- Reconciler claim of due payments
 Update on bookings b (actual rows=10 loops=1)
   ->  Nested Loop (actual rows=10 loops=1)
         ->  Subquery Scan on due (actual rows=10 loops=1)
               ->  Limit (actual rows=10 loops=1)
                     ->  LockRows (actual rows=10 loops=1)
                           ->  Index Scan using bookings_payment_due_idx on bookings (actual rows=10 loops=1)
                                 Index Cond: (next_attempt_at <= '2026-12-17 14:05:00+00'::timestamp with time zone)
         ->  Index Scan using bookings_pkey on bookings b (actual rows=1 loops=10)
```

Both use the new indexes: "My trips" reads only the user's rows, and the claim reads only the partial index of `pending` bookings, so neither grows with the number of finished bookings. ("1001 cancelled" is the 1,000 synthetic ones plus the one from (f).)

The list query, which `Get` shares with a `WHERE b.id = $1 AND b.user_id = $2` instead of the `LIMIT`:

```sql
SELECT b.id, b.hold_id, rt.hotel_id, ho.name AS hotel_name, h.room_type_id, rt.name AS room_type_name,
       h.check_in, h.check_out, (h.check_out - h.check_in)::int AS nights, h.guests,
       b.total_price::text AS total_price_text, b.status, b.free_cancellation, b.failure_reason,
       b.created_at, b.confirmed_at, b.cancelled_at,
       b.refund_amount::text AS refund_amount_text, b.refund_status
FROM bookings b
JOIN holds h       ON h.id = b.hold_id
JOIN room_types rt ON rt.id = h.room_type_id
JOIN hotels ho     ON ho.id = rt.hotel_id
WHERE b.user_id = $1 AND b.status <> 'failed'
ORDER BY b.created_at DESC, b.id DESC
LIMIT 50;
```

### 6.8 API contract (`api/openapi.yaml` 0.8.0)

New paths (abridged to what differs from 009's style; every operation has `security: [{ sessionCookie: [] }]`):

```yaml
  /bookings:
    post:
      operationId: createBooking
      summary: Pay for an active hold and book it
      description: "Idempotent per user via Idempotency-Key (spec 010 R3 to R7). 201 confirmed now; 200 replay of a confirmed or cancelled booking; 202 payment outcome not known yet (poll GET /bookings/{id}); 402 declined."
      parameters:
        - { name: Idempotency-Key, in: header, required: true, schema: { type: string, minLength: 1, maxLength: 128, pattern: "^[A-Za-z0-9._:-]{1,128}$" } }
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/CreateBookingRequest" }
      responses:
        "200": { description: Replay of a confirmed or cancelled booking, content: { application/json: { schema: { $ref: "#/components/schemas/BookingResponse" } } } }
        "201": { description: Paid and confirmed, content: { application/json: { schema: { $ref: "#/components/schemas/BookingResponse" } } } }
        "202": { description: Payment outcome not known yet; the booking is pending, content: { application/json: { schema: { $ref: "#/components/schemas/BookingResponse" } } } }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "401": { $ref: "#/components/responses/Unauthorized" }
        "402": { $ref: "#/components/responses/PaymentDeclined" }
        "404": { $ref: "#/components/responses/NotFound" }
        "409": { $ref: "#/components/responses/BookingConflict" }   # hold_booked, hold_not_active, too_many_bookings, idempotency_conflict
        "500": { $ref: "#/components/responses/InternalError" }
    get:
      operationId: listBookings
      summary: The caller's newest 50 bookings that are pending, confirmed or cancelled ("My trips")
      responses:
        "200": { description: Newest first, content: { application/json: { schema: { $ref: "#/components/schemas/BookingListResponse" } } } }
        "401": { $ref: "#/components/responses/Unauthorized" }
        "500": { $ref: "#/components/responses/InternalError" }
  /bookings/{id}:
    get:
      operationId: getBooking
      parameters: [ { name: id, in: path, required: true, schema: { type: integer, format: int64, minimum: 1, maximum: 9223372036854775807 } } ]
      responses: { "200": BookingResponse, "400": InvalidRequest, "401": Unauthorized, "404": NotFound, "500": InternalError }
  /bookings/{id}/cancel:
    post:
      operationId: cancelBooking
      summary: Cancel a confirmed booking before check-in day; refunds it when the room type has free cancellation
      responses: { "200": BookingResponse, "400": InvalidRequest, "401": Unauthorized, "404": NotFound, "409": CancelConflict, "500": InternalError }   # booking_not_cancellable, cancellation_closed
  /holds/{id}/release:
    post:
      operationId: releaseHold
      summary: Give up an active hold so its room goes back on sale
      responses: { "200": HoldResponse, "400": InvalidRequest, "401": Unauthorized, "404": NotFound, "409": ReleaseConflict, "500": InternalError }   # hold_booked, hold_not_active
```

Schemas:

```yaml
    CreateBookingRequest:
      type: object
      required: [holdId, paymentMethod]
      additionalProperties: false
      properties:
        holdId:        { type: integer, format: int64, minimum: 1, maximum: 9223372036854775807 }
        paymentMethod: { type: string, pattern: "^pm_[a-z0-9_]{1,64}$", description: "Fake provider token, e.g. pm_card_ok (spec 010 section 6.4)" }
    Booking:
      type: object
      required: [id, holdId, hotelId, hotelName, roomTypeId, roomTypeName, checkIn, checkOut, nights, guests,
                 totalPrice, status, freeCancellation, failureReason, createdAt, confirmedAt, cancelledAt, refund]
      additionalProperties: false
      properties:
        id:               { type: integer, format: int64 }
        holdId:           { type: integer, format: int64 }
        hotelId:          { type: integer, format: int64 }
        hotelName:        { type: string }
        roomTypeId:       { type: integer, format: int64 }
        roomTypeName:     { type: string }
        checkIn:          { type: string, format: date }
        checkOut:         { type: string, format: date }
        nights:           { type: integer, minimum: 1, maximum: 30 }
        guests:           { type: integer, minimum: 1, maximum: 10 }
        totalPrice:       { type: string, pattern: "^[0-9]+\\.[0-9]{2}$", description: "Charged amount, THB" }
        status:           { type: string, enum: [pending, confirmed, failed, cancelled] }
        freeCancellation: { type: boolean, description: "The room type's perk when booked; decides the refund" }
        failureReason:    { type: [string, "null"], enum: [card_declined, insufficient_funds, invalid_payment_method, provider_unavailable, null] }
        createdAt:        { type: string, format: date-time }
        confirmedAt:      { type: [string, "null"], format: date-time }
        cancelledAt:      { type: [string, "null"], format: date-time }
        refund:
          oneOf:
            - type: "null"
            - type: object
              required: [amount, status]
              additionalProperties: false
              properties:
                amount: { type: string, pattern: "^[0-9]+\\.[0-9]{2}$" }
                status: { type: string, enum: [pending, succeeded] }
    BookingResponse:     { type: object, required: [data], properties: { data: { $ref: "#/components/schemas/Booking" } } }
    BookingListResponse: { type: object, required: [data], properties: { data: { type: array, maxItems: 50, items: { $ref: "#/components/schemas/Booking" } } } }
```

Changed: `Hold.status` enum becomes `[active, expired, booked, released]`; `Error.error` gains `payment_declined`, `hold_booked`, `hold_not_active`, `too_many_bookings`, `booking_not_cancellable`, `cancellation_closed`; `info.version` becomes `0.8.0`. The abridged `responses:` maps above are written out in full in the file, like 009's.

`402` messages (`details.field` is always `paymentMethod`):

| `failureReason` | `details.message` |
| --- | --- |
| `card_declined` | `The card was declined.` |
| `insufficient_funds` | `The card has insufficient funds.` |
| `invalid_payment_method` | `This payment method is not accepted.` |
| `provider_unavailable` | `The payment could not be completed. No money was taken.` |

Example `201`:

```json
{"data": {"id": 42, "holdId": 7, "hotelId": 1, "hotelName": "Harbour Bangkok Residence",
  "roomTypeId": 1, "roomTypeName": "Standard Double", "checkIn": "2026-12-24", "checkOut": "2026-12-27",
  "nights": 3, "guests": 2, "totalPrice": "6732.00", "status": "confirmed", "freeCancellation": true,
  "failureReason": null, "createdAt": "2026-12-17T14:05:00Z", "confirmedAt": "2026-12-17T14:05:00Z",
  "cancelledAt": null, "refund": null}}
```

### 6.9 Rollout

- **PR 1** adds migration `000005`, `internal/payment` (interface and `Fake`), `internal/booking` (`Book`, `Cancel`, `Get`, `List`, `Reconcile`, `RunReconciler`, validators) and `hold.ReleaseHold`, with repository and service tests, but no routes and no OpenAPI change. Staging stays deployable: the API doesn't use the new tables yet, and 009's code reads `holds.status` values it already knows.
- **PR 2** changes `api/openapi.yaml` first (P6), regenerates `schema.ts`, adds the five handlers, wires the reconciler in `cmd/api`, adds HTTP, contract and no-secret tests, and records R18 in its summary.
- Deploy order needs nothing special: the migration only widens a `CHECK` and adds tables, so the old pod keeps working while the new one starts.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] Every requirement about ordering, equality, or consistency between two endpoints was run against seed data, and the query and its result are pasted here (section 6.7: booking total vs hold vs detail, `rooms_left` through hold, confirm, cancel; the failure path with the 009 sweeper; the invariant; the list order and both plans).
- [x] Every column cast to text for output has a new name: `total_price_text`, `refund_amount_text`, `payment_key_text`.
- [x] P3: section 6.2 covers every nullable column, the joins, optional request fields, the empty list, `ErrNoRows`, counts and `Error.details`.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Write a `pending` booking, charge with no transaction open, then record the result (chosen) vs charge inside one transaction holding the hold and inventory locks | No lock held for up to 5 seconds of network; a crash leaves a durable `pending` row the reconciler can finish | Two transactions and a third state to handle | Intent first, then charge, then record |
| Synchronous charge with a 5-second timeout and `202` fallback (chosen) vs always `202` and let the client poll | The common case (fake answers in milliseconds) is one round trip with a final answer; only "don't know" needs polling | The request can take up to 5 seconds | Synchronous with `202` fallback |
| Declined card puts the hold back to `active` (chosen) vs the hold is lost and the guest starts again | A guest can try another card while the 10 minutes last, as on real booking sites; one partial unique index allows it | `failed` bookings accumulate (one row per declined attempt) | Hold back to `active` |
| One row per payment attempt in `bookings`, `failed` kept (chosen) vs a separate `payments` table | One table, one state machine; the attempt is the booking's own record; idempotent replay of a decline is a lookup | "My trips" must filter out `failed` | One table, filtered |
| Fake provider with its own ledger in Postgres (chosen) vs in-memory fake vs Stripe test mode | Survives restarts and is shared by two pods, so `pm_card_timeout`'s "charged, answer lost" can be recovered by another pod; tests can count charges | The fake's tables sit in our database | Postgres-backed fake. In-memory loses the charge on restart; Stripe needs an account, secrets and egress from CI and staging |
| Only "succeeded" and "declined" move a booking; everything else is unknown (chosen) vs treat provider errors as declines | Never releases a room that may be paid for | A provider outage holds rooms for up to about 4.5 minutes | Unknown stays pending |
| Give up after 5 unknown attempts (chosen) vs retry forever | Rooms are never held forever by a dead provider | With a real provider, giving up needs a lookup first (section 10) | 5 attempts |
| Release the room first, refund afterwards (chosen) vs refund first, then cancel | The guest's cancellation always succeeds and the room is back on sale at once; a refund outage doesn't block either | The guest may see `refund.status: "pending"` for a while | Room first; refund retried until done |
| Field rules as `CHECK` constraints (chosen) vs a trigger that validates transitions vs code only | The table refuses impossible rows whatever code writes them; cheap | Transitions themselves (which state may follow which) live in the code's conditional updates | `CHECK`s for fields, guarded `UPDATE`s for transitions |
| `402 payment_declined` (chosen) vs `409` or `422` | `402 Payment Required` names exactly this case and is what Stripe returns for card errors | Rarely used status | `402` |
| Cap of 10 upcoming bookings per user (chosen) vs no cap | Confirmed bookings never expire, so without a cap one script with fake cards could book all of staging for good | One more `409` code | Cap 10; multi-account abuse waits for 017, as in 009 |
| Newest 50 for "My trips" (chosen) vs cursor pagination | A guest with more than 50 trips is not a demo case; no cursor to validate | Older trips are not reachable from the list (still by `GET /bookings/{id}`) | Newest 50 |
| Snapshot `free_cancellation` on the booking (chosen) vs read the room type when cancelling | The guest gets the terms they booked under, even if the perk changes later | One more column | Snapshot |

## 8. Test plan

**PR 1 vs PR 2.** As in 009, PR 1's tests (`TestMigration_*`, `TestFakeProvider_*`, `TestBook_*`, `TestCancel_*`, `TestRelease_*`, `TestBookingList_*`, `TestReconcile_*`, `TestBookingValidation_*`) prove the behaviour at the service level against real Postgres, and PR 2's (`TestHTTP*`, `TestBookingLogs_*`, `TestContract_*`) prove the HTTP statuses, headers and JSON. Distinct names make `make check-specs` require both layers before the spec can be Done.

**Fixtures.** All tests that need committed rows follow 009's section 8 rules: their own hotel in a unique test city and their own users; the shared advisory lock `20091`; tests that call `ExpireHolds` or `Reconcile` with a pinned clock also take `20092` exclusively; a test that runs the down migration takes `20091` exclusively instead, as `cmd/seed`'s tests do, because `DROP TABLE` deadlocks with other packages' fixtures; `t.Cleanup` deletes in foreign-key order: `bookings`, then `holds`, then `users`, then `hotels`, then the test's `fake_provider_refunds` and `fake_provider_charges` rows (matched by idempotency key `booking-<payment_key>` / `refund-<payment_key>` of the test's bookings). Fixture nights start at `held = 0, booked = 0` so the section 6.6 invariant applies. Timeout tests pass `paymentTimeout` of about 50 ms.

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | CI step + integration | Migration up, down, up in CI; `TestMigration_R1_BookingsSchemaAndConstraints` (PR 1: every state `CHECK` refuses its illegal row; `bookings_one_live_per_hold` refuses a second live booking and allows one after `failed`; `holds_status_check` accepts `booked` and `released`; `ON DELETE RESTRICT` on users; `DELETE FROM hotels` cascades to bookings; down migration fails while a hold is `booked`); `TestSeed_R1_ResetClearsBookingsKeepsUsersAndLedger` (PR 1, `cmd/seed`: after a reset the next booking gets `id = 1` and is charged fresh, not handed the charge of the pre-reset booking that had the same `id`) |
| R2 | Unit | `TestBookingValidation_R2_Validators` (PR 1: `holdId` and `paymentMethod` boundaries and order); `TestHTTPBooking_R2_CheckOrderAndBoundaries` (PR 2: `401` first, every case in the edge-case list, priority order, `no-store`) |
| R3 | Integration | `TestBook_R3_ConfirmsMovesInventoryAndCharges` (PR 1: one charge with key `booking-<payment_key>`, amount = hold total, `THB`; `held - 1`, `booked + 1` per night; `confirmed_at`, `charge_ref` set; the charge runs after transaction 1 commits, proven by a provider stub that reads the booking as `pending` from another connection); `TestHTTPBooking_R3_Returns201` (PR 2: `201`, `no-store`, exact JSON shape, nullable fields `null`) |
| R4 | Integration | `TestBook_R4_HoldAndCapErrorsInOrder` (PR 1: other user's and unknown hold → `ErrNotFound`; `booked` → `ErrHoldBooked`; `expired`, `released`, `expires_at == now` → `ErrHoldNotActive`; 11th upcoming → `ErrTooManyBookings`, past stays and `cancelled` not counted; no charge, no key, no inventory change in each case); `TestHTTPBooking_R4_MapsErrors` (PR 2: `404`, the three `409` codes, `500` on a DB error) |
| R5 | Integration | `TestBook_R5_DeclineFailsBookingAndReactivatesHold` (PR 1: both decline codes and an unknown token; booking `failed` with the code; hold `active` with the same `expires_at`; inventory unchanged; a new key then books the same hold); `TestHTTPBooking_R5_Returns402WithMessage` (PR 2: `402`, each message from section 6.8) |
| R6 | Integration | `TestBook_R6_UnknownOutcomeStaysPending` (PR 1: `pm_card_timeout` with a 50 ms timeout and `pm_provider_down` → `Pending`, hold `booked`, inventory unchanged; a provider stub returning "succeeded" with a failing transaction 2 leaves it `pending`); `TestHTTPBooking_R6_Returns202Pending` (PR 2: `202` with `status: "pending"`; `500` when transaction 2 fails) |
| R7 | Integration | `TestBook_R7_IdempotentReplayConflictAndScope` (PR 1: replays of `confirmed`, `cancelled`, `pending`, `failed`; conflict on a different `holdId` or `paymentMethod`; R2/R4 failures record no key; two users, same key; case-sensitive); `TestHTTPBooking_R7_ReplayStatuses` (PR 2: `200`, `202`, `402`, `409 idempotency_conflict`) |
| R8 | Integration (concurrency) | `TestReconcile_R8_FinishesPaymentsAndRefunds` (PR 1, pinned clock: `pm_card_timeout` booking confirmed by the reconciler with no new charge row; `pm_provider_down` fails after attempt 5 with `provider_unavailable` and its hold `active`; a booking younger than 30 s is not claimed; a claimed booking is not claimed again within 60 s; a pending refund is retried until `succeeded`; `RunReconciler` runs at start and stops on cancel); `TestReconcile_R8_ConcurrentWorkersFinishEachOnce` (PR 1, `-race`: 3 workers, batch 5, 15 bookings → 15 confirmed once, 15 charge rows, invariant holds) |
| R9 | Integration | `TestFakeProvider_R9_TokensAndIdempotency` (PR 1: each token's first and repeated call; `pm_card_timeout` blocks until the deadline and records one charge; mismatch on same key; refund once per key, only for a succeeded charge, at most its amount) |
| R10 | Integration (concurrency) | `TestBook_R10_ConcurrentBookingOfOneHold` (PR 1, `-race`: (a), (b) and (c) at service level); `TestHTTPBooking_R10_ConcurrencyOverHTTP` (PR 2, `-race`: (a), (b) and (c) over HTTP with the exact status counts) |
| R11 | Integration | `TestRelease_R11_ReleasesAndIsIdempotent` (PR 1: release returns rooms, second release changes nothing, `booked` → `ErrBooked`, expired → `ErrNotActive`, other user → `ErrNotFound`, released hold no longer counts toward 009 R15); `TestHTTPRelease_R11_StatusesAndNoStore` (PR 2: `200`, `400` before DB, `401`, `404`, both `409` codes, `500`) |
| R12 | Integration (concurrency) | `TestCancel_R12_RulesRefundsAndInventory` (PR 1: free cancellation refunds the total; non-refundable gets `refund` nil; `0.00` total gets no refund; day before check-in allowed, check-in day closed; `pending` and `failed` not cancellable; already `cancelled` returns it unchanged; refund failure leaves `pending`); `TestCancel_R12_ConcurrentCancelsRefundOnce` (PR 1, `-race`: 20 cancels → 1 refund row, `booked - 1` once); `TestHTTPCancel_R12_StatusesAndConcurrency` (PR 2: every status, 20 concurrent → 20 × `200` with the same `cancelledAt`) |
| R13 | Integration | `TestBookingList_R13_OwnerOnlyOrderAndLimit` (PR 1: `Get` returns `failed`; other user and admin → `ErrNotFound`; `List` excludes `failed`, orders `created_at DESC, id DESC`, caps at 50, returns non-nil empty slice); `TestHTTPBookings_R13_GetAndList` (PR 2: `{"data": []}`, `400` on bad id before DB, `404` for another user, `500`, `no-store`) |
| R14 | Integration (concurrency) | `TestBooking_R14_HotelAvailabilityConsistency` (PR 1, `internal/booking` + `internal/hotel`: detail `roomsLeft` through hold, confirm, cancel, release, decline then expiry; booking total = hold total = detail total); `TestBooking_R14_MixedWorkloadKeepsInvariant` (PR 1, `-race`: 200 operations, 20 goroutines → zero `40P01`, zero unexpected errors, invariant holds); `TestHTTPBookings_R14_SearchAndDetailReflectBookings` (PR 2: the same sequence through `GET /hotels/{id}` and `GET /hotels`) |
| R15 | Integration (concurrency) | Covered by the deadlock-free runs above; `TestBook_R15_NoTransactionOpenDuringProviderCall` (PR 1: a provider stub, while called, locks the hold, booking and inventory rows from another connection with `NOWAIT` and must succeed, for `Book`, `Cancel` and `Reconcile`) |
| R16 | Unit + integration | `TestBookingLogs_R16_NoSecretsLoggedOrReturned` (PR 2: captures `slog` and bodies across the five endpoints, a DB error, a provider error and a reconciler pass; asserts the expected log lines are present, then that `Cookie`, `Set-Cookie` and `roomlock_session` are absent from both `slog` output and response bodies, and raw database and provider errors, `ch_fake_` and `re_fake_` are absent from response bodies; `slog` may log the error of a `500`) |
| R17 | CI step + unit | `make lint-api`; `schema.ts` freshness check in CI; `TestContract_R17_BookingEndpoints` (PR 2: every documented status of the five endpoints, every `409` code, `info.version == "0.8.0"`; `TestContract_R13_HoldEndpoints`'s hardcoded `"0.7.0"` check relaxed like 009 did for 008's) |
| R18 | Measured | Section 5 R18 setup: (a) `POST /bookings` p95 < 50 ms, (b) `GET /bookings` p95 < 20 ms, (c) cancel p95 < 50 ms; recorded in PR 2's summary and section 11 |

## 9. Tasks

- [x] PR 1: Migration `000005_bookings`; `internal/payment` (`Provider`, `Fake`); `internal/booking` (`Book`, `Cancel`, `Get`, `List`, `Reconcile`, `RunReconciler`, `ValidateBookInput`); `hold.ReleaseHold` and the new statuses; `cmd/seed` reset test; service-level tests named in section 8 (R1, R2 validators, R3 to R15 at service level).
- [x] PR 2: OpenAPI `0.8.0` first and regenerated `schema.ts`; contract tests for the five endpoints; handlers for `POST /bookings`, `GET /bookings`, `GET /bookings/{id}`, `POST /bookings/{id}/cancel`, `POST /holds/{id}/release`; reconciler wiring in `cmd/api`; HTTP, concurrency and no-secret tests; R18 measurements in the summary (R2 to R14 and R16 to R18 over HTTP).

## 10. Risks and open questions

- **Giving up on a real provider would need a lookup first.** R8 fails a booking after 5 unknown answers. That is safe with the fake, which never charges when it reports `ErrUnavailable` and returns the stored answer for any charge it did make. A real provider can charge and then fail to answer five times; before giving up, the reconciler would have to ask the provider "did charge `booking-<payment_key>` happen?" and refund it if so. Recorded so whoever plugs in a real provider adds that step.
- **Anyone can book on staging with fake cards.** That is the point of a demo. The 10-upcoming-bookings cap stops one account from booking all of staging; many accounts still can, the same accepted risk as 009's hold cap, until spec 017 adds rate limiting and bot protection. `seed -reset` puts inventory back if it happens.
- **The "don't know" window holds a room.** A guest whose payment timed out sees a pending booking; the room stays held for up to 30 seconds before the reconciler's first look (normally it then confirms at once). Spec 011 must show "We're confirming your payment" and poll `GET /bookings/{id}`, not offer a retry that would need a new key.
- **Cancellation uses UTC dates.** A guest in Bangkok (UTC+7) can cancel until 07:00 local time on check-in day. Acceptable for a demo; hotel-local time is out of scope, as in all earlier specs.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in two implementation PRs: [#90](https://github.com/artaro/roomlock/pull/90) (migration `000005_bookings`, `internal/payment` with the `Provider` interface and the Postgres-backed `Fake`, `internal/booking` with `Book`, `Cancel`, `Get`, `List`, `Reconcile`, `RunReconciler` and the validators, `hold.ReleaseHold` and the `booked` and `released` statuses, and service-level tests including a mixed concurrent workload) and [#91](https://github.com/artaro/roomlock/pull/91) (OpenAPI `0.8.0` and regenerated `web/src/lib/api/schema.ts`, the five handlers, the reconciler in `cmd/api`, contract tests for every documented status, HTTP concurrency, consistency and no-secret tests, and the R18 measurements). All 18 requirements (R1–R18) have passing named tests or recorded measurements, verified by `make check-specs` (0 errors, 0 warnings). Both PRs had a light review and a security review by Antigravity with no findings.

**Measurements:**

- **R18 (booking latency):** Measured on 2026-12-17 against a local API binary built from PR #91, PostgreSQL 16.15 in the dev container (the spec names Postgres 17; 16 is what the dev container provides). Dataset as R18 says: the default seed plus 1,000 users with 1,000 active sessions and 5,000 historical bookings (4 `confirmed`, 1 `cancelled` each, each on its own `booked` hold), room type 1 (free cancellation) set to `total = 100, held = 0, booked = 0` for `[today+7, today+10)`, and `ANALYZE` run. Sequential requests over one keep-alive connection from a client on the same machine, nearest-rank percentiles:

| Request | Warm-up | Counted | p50 | p95 | max | Target |
| --- | --- | --- | --- | --- | --- | --- |
| (a) `POST /bookings` (`pm_card_ok`, fresh key, 55 holds by 55 users) | 5 | 50, all `201` | 2.44 ms | 3.41 ms | 4.73 ms | p95 < 50 ms |
| (b) `GET /bookings` (a user with 6 bookings) | 5 | 100, all `200` | 0.47 ms | 0.82 ms | 1.12 ms | p95 < 20 ms |
| (c) `POST /bookings/{id}/cancel` (refunded through the fake) | 5 | 50, all `200` | 2.09 ms | 3.16 ms | 4.12 ms | p95 < 50 ms |

  All three targets met with a wide margin. A booking costs two short transactions and one provider write, about twice a 009 hold.
- **R10, R12, R14 (concurrency):** Over HTTP against real Postgres, 20 bookings of one hold with distinct keys gave exactly 1 × `201` and 19 × `409 hold_booked`, with 1 booking and 1 charge; 20 with the same key gave 1 × `201` and 19 × `200`/`202` carrying the same booking, with 1 charge; 20 bookings racing 5 sweepers each ended either `booked`/`201` or `expired`/`409 hold_not_active`, with the invariant intact; 20 concurrent cancels all returned `200` with the same `cancelledAt` and made 1 refund. At the service level, 3 reconciler workers finished 15 lost answers exactly once, and a mixed workload of 200 operations on 20 goroutines over two room types had zero deadlocks, zero unexpected errors and an intact invariant, over 20 repeated runs.

**What surprised us and lessons:**

- **A timeout meant for the provider was guarding the database.** In the first stress run of PR 1, transaction 2 (recording the provider's answer) ran under the 5-second payment timeout (50 ms in tests). Under load, waiting for row locks used it up and turned a known answer into an error, leaving the booking for the reconciler. The timeout now covers only the provider call; recording the answer still runs on a context detached from the client's. Lesson: give each timeout one job, and name what it bounds.
- **Background workers in tests need the same isolation as sweepers.** A reconciler pass claims every due booking in the database, not just the test's own. The first version of PR 2's no-secret test ran one at the real clock and took `internal/booking`'s pinned-clock bookings from under its tests. Section 8 already said so (pinned clock, expiry test lock `20092`); the test now follows it. The down-migration check takes the catalog test lock (`20091`) exclusively, because `DROP TABLE` deadlocked with other packages' fixtures.
- **Global counters are not evidence in parallel tests.** A test that compared the fake ledger's total row count before and after a refused booking failed when another package's test charged in between. Counting the provider calls made through a stub is exact.
- **A CHECK constraint ran before `ON CONFLICT`.** A repeated key with another currency hit the ledger's `currency = 'THB'` check instead of reaching the idempotency-mismatch path, because Postgres checks the proposed row before looking for a conflict. The fake now looks the key up first.
- **The payment_key blocker from the spec review was worth it.** The seed reset test shows the first booking after `seed -reset` gets `id = 1` again and is still charged fresh, which would not have been true with keys built from `id`.

## 12. Interview notes

"Spec 009 made sure two guests can't hold the same room. Spec 010 is where money enters, and the hard part isn't the happy path, it's that a payment call can end in 'yes', 'no' or 'I don't know'. I never keep a database transaction open across the call: the API first writes a pending booking and marks the hold as booked, so the expiry job can't give the room away mid-payment, then calls the provider with an idempotency key made from the booking's random payment key, then records the answer in a second short transaction. A decline is a compensating step: the booking fails and the hold goes back to active so the guest can try another card. A timeout changes nothing, because the card might have been charged; a background reconciler retries with the same key, the provider answers with the original result, and the booking finishes, even if the pod that started it was killed. Cancelling gives the room back first and then refunds, retrying the refund until it succeeds. Every transaction takes its locks in one order, user lock, hold, booking, inventory, which is why a test with 200 mixed operations from 20 goroutines finds no deadlock, and a ledger invariant checks that every held and booked room is explained by exactly one hold or booking."

## 13. Further reading

- Brandur Leach, [Implementing Stripe-like Idempotency Keys in Postgres](https://brandur.org/idempotency-keys): atomic phases and recovery points, the model for transactions 1 and 2.
- Stripe, [Idempotent requests](https://docs.stripe.com/api/idempotent_requests) and [Designing robust and predictable APIs with idempotency](https://stripe.com/blog/idempotency).
- AWS Builders' Library, [Timeouts, retries and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/).
- Chris Richardson, [Pattern: Saga](https://microservices.io/patterns/data/saga.html): compensating actions instead of distributed transactions.
- PostgreSQL 17 docs, [Explicit Locking](https://www.postgresql.org/docs/17/explicit-locking.html) (`SKIP LOCKED`, deadlocks) and [Partial Indexes](https://www.postgresql.org/docs/17/indexes-partial.html).

## Changelog

- 2026-12-17: Draft created and opened for review.
- 2026-12-17: Review round 1 (#86): provider keys built from a random `payment_key` instead of `bookings.id` (blocker: `seed -reset` restarts `id`); `bookings_charged_fields` checks `charge_ref` and `confirmed_at` separately; transaction 1 reads `total_price::text AS total_price_text`; attempt counters are `INTEGER`; R16's test wording separates logs from bodies.
- 2026-12-17: Approved (#86 merged). Review round 2 nits fixed: `payment_key` read as `payment_key_text` everywhere, and the last booking-ID wording about provider keys removed.
- 2026-12-17: Implementing (PR 1, #90). No requirement changed. Section 8's fixture rules gain one: a test that runs the down migration holds the catalog test lock `20091` exclusively.
- 2026-12-17: PR 2 (#91). No requirement changed. The no-secret test's reconciler pass follows section 8's rule for `Reconcile` (pinned clock, lock `20092`) after a stress run showed it taking other tests' bookings.
- 2026-12-17: Done. Implementation PRs #90 and #91 merged; Outcome recorded with R18 measurements.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
- 2026-12-30: R3 points to spec 015 R5, which stores the visitor with a new booking. No requirement or response changed.
