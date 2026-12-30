# 012: Events with a transactional outbox

| | |
| --- | --- |
| Status | Done |
| Depends on | 007, 010 |
| Implementation PRs | [#108](https://github.com/artaro/roomlock/pull/108), [#110](https://github.com/artaro/roomlock/pull/110), [#111](https://github.com/artaro/roomlock/pull/111), [#129](https://github.com/artaro/roomlock/pull/129) |

## 1. Summary

When a booking is confirmed or cancelled, the API writes a `booking.confirmed` or `booking.cancelled` event into an `outbox_events` table in the same transaction as the change. A relay inside the API publishes those rows to a `booking-events` topic on Redpanda (a Kafka-compatible broker), and a new `worker` process runs two consumers from that topic: an email consumer that "sends" a confirmation or cancellation email into a fake mailbox table, and an analytics consumer that keeps per-hotel daily booking counts. Delivery is at least once and both consumers are idempotent, so a booking is never lost or counted twice, even when Redpanda is down or a process dies halfway. This spec adds Redpanda and the worker to the local stack and to staging; it adds no HTTP endpoint.

**At a glance**

- **Key decision:** A transactional outbox: the event is written in the same transaction as the booking and published by a polling relay, instead of publishing after commit (which can lose an event) or inside the transaction (which can publish one for a booking that rolls back). Consumers get at-least-once delivery and deduplicate, instead of using Kafka's exactly-once, which can't cover their Postgres writes.
- **Result:** Booking and cancellation events reach Redpanda through the outbox and become fake emails and daily stats within p95 494 ms in CI (target 2 s); the booking path costs no more than before (p95 3.27 ms and 2.25 ms); on staging, bookings kept working with the broker off and both emails arrived 11 s after it came back. Details in section 11.
- **Read first:** 6.4 The relay (`internal/outbox`).

## 2. Why

After spec 010 a booking changes the database and nothing else. Other parts of the system need to react to it, and more will come:

- **Guests get no email.** Specs 008 and 010 both left booking and cancellation emails to this spec. Spec 008 even returns `409` on a duplicate sign-up partly because Roomlock cannot send email yet.
- **Later specs need a stream of facts.** Spec 013 (search caching) needs to learn when availability changes, and specs 015 and 016 (experiments) need booking conversions to measure a variant. Having each of them poll the `bookings` table, or call them from inside the booking code, ties every new feature into the most sensitive code path in the API.

The obvious fix, "publish a message after the booking commits", is the **dual-write problem**: the database and the broker are two systems, and no single transaction covers both.

- Commit, then publish: if the pod dies (or the broker is down) between the two, the booking exists and the event is lost for good. The guest never gets an email; analytics undercount.
- Publish, then commit: if the commit fails, consumers act on a booking that never happened, such as emailing a confirmation for a rolled-back booking.
- Publish inside the transaction: a slow or down broker now holds row locks (spec 010 R15 forbids exactly this for the payment provider), and a rollback after a successful publish still leaves a ghost event.

The transactional outbox removes the second system from the transaction: the event is just another row, so it commits or rolls back with the booking. Publishing becomes a separate, retryable step that can lag but can't lose anything.

## 3. Concepts

**The dual-write problem.** Any time one action must change two systems that don't share a transaction (a database and a broker, a database and an email provider), some crash point leaves them disagreeing. Spec 010 met this with the payment provider and solved it with a durable `pending` row and a reconciler. The outbox is the same idea applied to messages: write your intent durably in the one system you can make atomic, and let a background process make the other system catch up. Read: [Chris Richardson, "Pattern: Transactional outbox"](https://microservices.io/patterns/data/transactional-outbox.html).

**Kafka and Redpanda in five sentences.** A broker stores messages in **topics**; a topic is split into **partitions**, and each partition is an append-only log where every message has an **offset** (its position). Producers choose the partition by hashing the message **key**, so all messages with the same key (here, the booking ID) land in the same partition and keep their order. Consumers in a **consumer group** split the partitions among themselves, read in order, and **commit** the offset they have finished, so a restarted consumer continues where it left off. Messages are kept for a **retention** period (7 days here) whether or not anyone has read them, so a new consumer can replay history. Redpanda is a single-binary, Kafka-API-compatible broker written in C++ with no JVM and no ZooKeeper, which is why it fits on the staging VM next to everything else. Read: [Kafka documentation, "Introduction"](https://kafka.apache.org/documentation/#introduction).

**At-least-once delivery.** The relay publishes a row and then marks it published. If it dies between the two, the row is published again after a restart: a duplicate. The consumer processes a message and then commits its offset. If it dies between the two, the message is delivered again: another duplicate. Every link either loses messages (at most once) or repeats them (at least once); we choose repeats, because a duplicate can be detected and a loss can't. "Exactly once" end to end is then built by the consumer, not the broker. Read: [Confluent, "Message Delivery Guarantees"](https://docs.confluent.io/kafka/design/delivery-semantics.html).

**Idempotent consumers.** A consumer is idempotent when processing the same message twice has the same effect as once. Some effects are naturally idempotent ("set status to cancelled"). Counting is not ("add 1 to today's cancellations"). The general fix: every event carries a unique `eventId`, and the consumer records "I processed this event" in the same database transaction as its effect. A duplicate finds the record and does nothing; a crash before the commit rolls both back, and the redelivered message is processed normally. Read: [Chris Richardson, "Pattern: Idempotent consumer"](https://microservices.io/patterns/communication-style/idempotent-consumer.html).

**Commit order is not ID order.** Two transactions can take outbox IDs 10 and 11 and commit as 11 then 10. A relay that remembers "I've published up to 11" skips 10 forever. So the relay never keeps a high-water mark: it always asks for "every row not yet published, in ID order", and 10 is found on the next pass. Read: [Brandur Leach, "Transactionally staged job drains in Postgres"](https://brandur.org/job-drain).

**Leader election with an advisory lock.** During a rolling deploy two API pods run at once, and each runs a relay. Two relays publishing the same rows would only create duplicates (which consumers handle), but a single publisher keeps events in order and halves the work. Each relay asks Postgres for a session-level advisory lock with `pg_try_advisory_lock`; exactly one gets it and becomes the leader. The lock belongs to one database connection, so if the leader's process or connection dies, Postgres releases it and another relay takes over on its next try. Read: [PostgreSQL docs, "Advisory Locks"](https://www.postgresql.org/docs/17/explicit-locking.html#ADVISORY-LOCKS).

## 4. Scope

**In scope**

- Migration `000006_events`: `outbox_events`, `processed_events`, `sent_emails` (the fake mailbox) and `booking_daily_stats`.
- `internal/booking`: write a `booking.confirmed` event in the transaction that confirms a booking (request path and reconciler) and a `booking.cancelled` event in the transaction that cancels one.
- `api/events/booking-event.v1.schema.json`: the event's JSON Schema, which producer and consumer tests validate against.
- `internal/outbox`: the relay (leader election, publish, mark, back-off, cleanup of published rows) and its Kafka publisher, run by `cmd/api` when `KAFKA_BROKERS` is set.
- `cmd/worker` and `internal/consumer`: the email consumer (with a `Mailer` interface and the Postgres-backed fake mailbox) and the analytics consumer, offset handling, poison-message handling, and cleanup of old `processed_events`.
- `internal/config`: parsing `KAFKA_BROKERS`.
- Redpanda and the worker in `docker-compose.yml` and in the staging manifests, a new staging memory budget (superseding 007 R21's numbers), `verify-staging.sh` checks, a runbook section and a "broker down" drill.
- Go client: [franz-go](https://github.com/twmb/franz-go) `v1.21.7` with `pkg/kadm` `v1.18.0`, and `pkg/kfake` (an in-process Kafka cluster) at the `v1.21.7` commit for tests. These are the newest versions whose `go.mod` accepts Go 1.25, which the API's Dockerfile uses (`v1.22.x` requires Go 1.26).

**Out of scope** (and which spec covers it, if any)

- Real email delivery (SMTP or a provider such as Resend), templates in HTML, unsubscribe links: not planned. Art chose the fake mailbox on 2026-12-18, the same approach as spec 010's fake payment provider; the `Mailer` interface is where a real one would plug in.
- A page that shows a guest their emails: not planned. The mailbox is read with `psql` (runbook).
- Welcome, verification and password-reset emails (spec 008's list): not planned. They would be new event types on the same outbox.
- `hold.*` events, `booking.failed` events, and events for refunds succeeding: not planned here. Spec 009 pointed `hold.created` / `hold.expired` at this spec, but no consumer here needs them; spec 013 decides whether cache invalidation needs events or a short TTL, and adds event types through this outbox if so (section 10).
- Search cache invalidation: spec 013.
- Experiment exposure and conversion events: spec 015.
- Metrics for outbox lag and consumer lag, dashboards and alerts: spec 014. This spec logs them.
- A dead-letter topic for messages a consumer can't parse: not planned (section 7). They are logged and skipped.
- A schema registry, Avro or Protobuf: not planned (section 7).
- Change data capture (Debezium, logical replication): not planned (section 7).
- Kafka transactions or exactly-once semantics in the broker: not used (section 7).
- More than one Redpanda broker, replication, TLS or SASL on the broker: not planned for staging. Production (017) decides.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE system SHALL add migration `000006_events` exactly as in section 6.1: `outbox_events` (with `event_id UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE`, `event_type` limited to `booking.confirmed` and `booking.cancelled`, `booking_id` referencing `bookings ON DELETE CASCADE`, `payload JSONB` that must be an object, `created_at DEFAULT clock_timestamp()`, nullable `published_at`, `publish_attempts`, the constraint `outbox_events_one_per_transition UNIQUE (booking_id, event_type)`, and partial indexes `outbox_events_unpublished_idx ON (id) WHERE published_at IS NULL` and `outbox_events_published_at_idx ON (published_at) WHERE published_at IS NOT NULL`); `processed_events` (`PRIMARY KEY (consumer, event_id)`, `consumer` limited to `email` and `analytics`, index on `processed_at`); `sent_emails` (`event_id UNIQUE`, `booking_id` referencing `bookings ON DELETE CASCADE`, `user_id` referencing `users ON DELETE RESTRICT`, `kind` limited to `booking_confirmed` and `booking_cancelled`); and `booking_daily_stats` (`PRIMARY KEY (day, hotel_id)`, `hotel_id` referencing `hotels ON DELETE CASCADE`, non-negative counters). After `seed -reset` (`TRUNCATE hotels RESTART IDENTITY CASCADE`), `outbox_events`, `sent_emails` and `booking_daily_stats` SHALL be empty, and `processed_events` and `users` SHALL be unchanged. The down migration SHALL drop the four tables. [Spec 015](015-experiment-service.md) R6 adds a third consumer, `experiments`, to `processed_events`. |
| R2 | WHEN a booking moves from `pending` to `confirmed` (spec 010 R3 (c) in the request path, or R8 in the reconciler), THE API SHALL insert exactly one `outbox_events` row with `event_type = 'booking.confirmed'`, and WHEN a booking moves from `confirmed` to `cancelled` (010 R12), exactly one row with `event_type = 'booking.cancelled'`, each with the INSERT of section 6.3 inside the same transaction as the status change, after the booking row is updated. No other path SHALL write an event: not a replay (010 R7), not an already-cancelled cancel, not a decline or a given-up payment (010 R5, R8), and not a booking that another actor finished first. |
| R3 | Each event's `payload`, combined by the relay with `eventId`, `type` and `version` into the message value (section 6.3), SHALL validate against `api/events/booking-event.v1.schema.json` (`additionalProperties: false`, every one of its 18 properties required). Its `hotelName`, `roomTypeName`, `checkIn`, `checkOut`, `nights`, `guests`, `totalPrice` and `freeCancellation` SHALL equal the same fields of `GET /bookings/{id}` for that booking; `occurredAt` SHALL equal the booking's `confirmedAt` (for `booking.confirmed`) or `cancelledAt` (for `booking.cancelled`); `refundAmount` SHALL be `null` on `booking.confirmed`, and on `booking.cancelled` equal the booking's `refund.amount`, or `null` when no refund is owed. |
| R4 | THE event and the change it describes SHALL commit or roll back together: WHEN the confirming or cancelling transaction fails after the outbox INSERT, neither the booking change nor the event SHALL persist, and WHEN the outbox INSERT fails, the booking change SHALL roll back and the call SHALL return the error, as for any other failure of that transaction in spec 010 (the request path answers as 010 R6 and R12 say; the reconciler retries after its lease). |
| R5 | WHILE spec 010's concurrency tests run, events SHALL match transitions one to one: (a) 20 concurrent `POST /bookings` with the same key (010 R10 (b)) SHALL produce exactly 1 `booking.confirmed` row; (b) 20 concurrent cancels of one booking (010 R12) SHALL produce exactly 1 `booking.cancelled` row; (c) 3 concurrent reconcilers finishing 15 bookings (010 R8) SHALL produce exactly 15 `booking.confirmed` rows; and (d) after 010 R14's mixed workload of 200 operations, the number of `booking.confirmed` rows SHALL equal the number of bookings with `confirmed_at` set and the number of `booking.cancelled` rows the number with `cancelled_at` set, with zero `500`s and zero deadlocks (`40P01`). |
| R6 | WHILE `KAFKA_BROKERS` is set, THE API SHALL run one relay goroutine (started with the existing `cleanupCtx` and `wg`) that: (a) becomes leader only while holding `pg_try_advisory_lock(hashtextextended('outbox:relay', 0))` on one connection it keeps for that purpose, and, when not leader, tries again every 5 seconds; (b) as leader, first ensures the topic exists (R14), then repeatedly reads up to `RelayBatchSize = 100` rows `WHERE published_at IS NULL ORDER BY id` on that connection, publishes them in that order to topic `booking-events` with the decimal `booking_id` as the key and the section 6.3 message as the value, waits for the broker to acknowledge all of them (acks from all in-sync replicas, idempotent producer, a 5-second timeout for the batch), and only then sets `published_at = clock_timestamp()` on those rows; (c) polls again at once when the batch was full, and after `RelayPollInterval = 500 ms` otherwise; (d) WHEN any record of a batch is not acknowledged, marks none of them published, adds 1 to their `publish_attempts`, and retries the same rows after a back-off of 1 s, doubling to at most 30 s and reset by the next success, never giving up; (e) WHEN its leader connection fails, gives up leadership and returns to (a). No database transaction SHALL be open while the relay waits for the broker. |
| R7 | WHILE three relays run against the same database, at most one SHALL publish at any moment, and WHEN the leader's context is cancelled or its leader connection is closed, another relay SHALL publish a newly inserted event within 10 seconds. Two events of one booking SHALL reach its partition with the first `booking.confirmed` delivery before the first `booking.cancelled` delivery. |
| R8 | WHILE the broker is unreachable, `POST /bookings`, `POST /bookings/{id}/cancel` and the reconciler SHALL behave exactly as in spec 010 (same statuses and bodies), `GET /readyz` SHALL keep answering `200`, and events SHALL stay in `outbox_events` with `published_at IS NULL`. WHEN the broker becomes reachable again, every pending event SHALL be published (none lost) within 35 seconds, the longest back-off plus one batch. |
| R9 | WHEN the relay publishes a batch and then fails to mark it (for example the process dies, or the `UPDATE` fails), THE same events SHALL be published again on a later pass with the same `eventId`s, and the consumers' results (R11, R12) SHALL be the same as if each had been published once. |
| R10 | `cmd/worker` SHALL run two consumers on topic `booking-events`, in consumer groups `roomlock-email` and `roomlock-analytics`, starting at the earliest retained offset when the group has no committed offset, with automatic offset commits disabled. For each message, a consumer SHALL, in one database transaction, insert `(consumer, eventId)` into `processed_events` with `ON CONFLICT DO NOTHING`, and only when that inserted a row, apply its effect (R11 or R12); and SHALL commit a message's offset to the broker only after that transaction has committed (or after R13 decided to skip the message), committing only the records it has handled, never the rest of a fetched batch. WHEN the transaction fails with any error other than R13's two skip cases, the consumer SHALL not commit the offset and SHALL retry the same message after a back-off of 1 s, doubling to at most 30 s, until it succeeds or the worker is stopped. Delivering every event of a test run twice, and in reverse order the second time, SHALL leave `sent_emails` and `booking_daily_stats` identical to delivering each once in order. [Spec 015](015-experiment-service.md) R6 adds a third consumer, `experiments`, in group `roomlock-experiments`, under the same rules. |
| R11 | THE email consumer SHALL, for each new event, read the recipient from `users.email` for the event's `userId` at processing time and insert one `sent_emails` row through the `Mailer` interface's Postgres fake, in the consumer's transaction: `kind = 'booking_confirmed'` or `'booking_cancelled'`, and `subject` and `body` exactly as the templates in section 6.5, with any CR or LF in the subject replaced by a space. A cancellation email SHALL include the refund line when `refundAmount` is not `null` and the no-refund line when it is `null`. |
| R12 | THE analytics consumer SHALL, for each new event, upsert `booking_daily_stats` for `(day = occurredAt's UTC date, hotel_id = hotelId)` as in section 6.6: `booking.confirmed` adds 1 to `confirmed` and `totalPrice` to `confirmed_revenue`; `booking.cancelled` adds 1 to `cancelled` and `refundAmount` (0 when `null`) to `refunds_owed`. WHEN every event has been consumed, `booking_daily_stats` SHALL equal the section 6.7 (c) query over `bookings`, both ways (`EXCEPT` empty in each direction). |
| R13 | WHEN a message's value is not valid JSON, is not an object, or fails `Decode` (section 6.5: the R3 schema with format assertion on, so an unknown or missing property, a wrong type, `version` other than `1`, an unknown `type`, an `eventId` that is not a UUID, an impossible date such as `2026-02-30`, a year `0000` or a NUL character in a name (both valid in the schema, both refused by Postgres), a non-null `refundAmount` on `booking.confirmed`, an ID outside `1..2^63-1`, or an amount that doesn't fit `NUMERIC(14, 2)`), THE consumer SHALL log one `error` line with the topic, partition, offset and reason (never the value itself), change nothing in the database, commit the offset and continue. WHEN the transaction fails with a foreign-key violation (SQLSTATE `23503`, the booking or hotel no longer exists after a `seed -reset`), or the email consumer finds no `users` row for `userId`, THE consumer SHALL roll back, log one `warn` line with the `eventId` and the reason (constraint name, or `user not found`), commit the offset and continue. |
| R14 | THE relay SHALL ensure topic `booking-events` exists when it becomes leader, creating it with 3 partitions, replication factor 1, `retention.ms = 604800000` (7 days) and `cleanup.policy = delete` when missing. WHEN it already exists, the relay SHALL use it as it is and log one `warn` line if its partition count is not 3. WHEN the topic can't be checked or created, the relay SHALL treat it as a failed batch (R6 (d)) and publish nothing. Redpanda SHALL run with `auto_create_topics_enabled=false` locally and on staging, so a misspelt topic fails loudly instead of being created. |
| R15 | THE relay leader SHALL, once at leadership and then every hour, delete `outbox_events` rows with `published_at < now() - 7 days`, in batches of at most 1,000 rows per statement until none are left; rows with `published_at IS NULL` SHALL never be deleted. THE worker SHALL, once at start and then every hour, delete `processed_events` rows with `processed_at < now() - 14 days` in the same way (twice the topic's retention, so a message still in the topic can never be applied twice). |
| R16 | `KAFKA_BROKERS` SHALL be parsed once at startup by `internal/config`, after `DATABASE_URL` (so a process missing both reports `DATABASE_URL`), with checks in this order: (1) unset or empty (`""`): in `cmd/api`, start no relay and log one `warn` line `outbox relay disabled`; in `cmd/worker`, exit with status 1 and an error naming `KAFKA_BROKERS`; (2) any ASCII whitespace anywhere (space, tab, CR, LF; so a whitespace-only value is malformed, not empty): error naming `KAFKA_BROKERS`; (3) more than 10 comma-separated entries: error naming `KAFKA_BROKERS` and the limit of 10; (4) each entry left to right: not empty, accepted by `net.SplitHostPort`, a non-empty host, and a port of plain decimal digits with no sign and no leading zero, from 1 to 65535; the first failure is an error naming `KAFKA_BROKERS` and that entry. A repeated entry (`redpanda:9092,redpanda:9092`) is accepted and passed on as it is (franz-go ignores the duplicate seed). Any error stops the process at startup with status 1. `cmd/worker` reads no other variable (`COOKIE_SECURE` and `PORT` are the API's); since spec 014, it also reads that spec's [R14](014-observability.md#5-requirements) variables. |
| R17 | Lock order (extending 010 R15): a transaction that writes an event SHALL insert its `outbox_events` row after every `holds`, `bookings` and `inventory` row it locks; the relay SHALL hold no row lock and no open transaction while waiting for the broker; and a consumer SHALL hold no open transaction while fetching from the broker. |
| R18 | THE booking path SHALL stay within spec 010 R18's targets with the outbox: on 010 R18's exact data and request sequence, with migration `000006` applied and `KAFKA_BROKERS` unset (the outbox INSERT is the only new cost in the request), (a) `POST /bookings` p95 SHALL be under 50 ms and (c) `POST /bookings/{id}/cancel` p95 under 50 ms. |
| R19 | End to end, against a real Redpanda `v26.3.2` broker (one container, `--smp 1 --memory 1G`, healthy before the test starts) and Postgres, with the test holding the catalog test lock `20091` exclusively (so no other package's outbox rows reach its relay), one test hotel whose room type has `total = 100` on every night of a 2-night stay starting today + 20, six users, and the relay and both consumers running in the test process with their production settings on the test's own topic and group names: the test makes 5 uncounted warm-up bookings and waits until all 5 have a `sent_emails` row and are counted in `booking_daily_stats`; then it makes 50 bookings one after another, each by creating a hold (1 guest, users in turn, so no user passes 009 R15's 5 active holds or 010 R4's 10 upcoming bookings) and calling `booking.Service.Book` with `pm_card_ok` right after, the next starting when the previous `Book` returned. Every booking SHALL get exactly one `sent_emails` row and one `booking_daily_stats` increment, and the delay `sent_emails.created_at - outbox_events.created_at` per measured event SHALL have **p95 < 2 s**. |
| R20 | Neither event payloads, Kafka message values nor log lines from the relay and the worker SHALL contain a session token, `Cookie`, a password hash, an email address, `payment_method`, `payment_key`, `charge_ref`, `refund_ref` or an idempotency key. The payload SHALL hold exactly the section 6.3 properties (the R3 schema's `additionalProperties: false`). |
| R21 | (Budget numbers superseded by [spec 014 R20](014-observability.md): 3,584 MiB of limits, 5,632 MiB in use.) Staging SHALL run Redpanda as a one-replica StatefulSet (`redpanda`, image `docker.redpanda.com/redpandadata/redpanda:v26.3.2`, 5 GiB `local-path` volume, memory limit 1,280 MiB) and the worker as a one-replica Deployment (`worker`, the API image with command `/worker`, memory limit 64 MiB), both passing the namespace's Pod Security level (007 R17), with the API's `KAFKA_BROKERS` and the worker's set to `redpanda:9092`. WHEN staging is idle (as 007 R21 defines it), the memory limits of all Roomlock pods SHALL add up to at most 2,560 MiB (replacing 007 R21's 1,536 MiB), and the node's memory in use SHALL be at most 4,608 MiB of 12 GiB (replacing 3,072 MiB). `verify-staging.sh admin` SHALL check both numbers and that `booking-events` exists with 3 partitions. |
| R22 | ON staging, WHEN Redpanda is scaled to 0 replicas, a booking made and cancelled through the site SHALL succeed, and WHEN Redpanda is scaled back to 1, both emails SHALL appear in `sent_emails` within 2 minutes of the broker pod becoming ready, once each. |

### Edge cases and failure modes

- **A booking confirmed by the reconciler** writes its event in the same `confirm` transaction as the request path, so it gets exactly one event whichever finishes it (R2, R5 (c)).
- **A booking cancelled before its confirmation event is published**: both rows are in the outbox; the confirmation has the lower ID because the cancel can only lock the booking after the confirming transaction committed, so the relay publishes them in order (R7). The consumers don't rely on that order anyway (R10).
- **A replayed request** (`POST /bookings` with a used key, a second cancel) changes no state and writes no event (R2).
- **A declined or given-up payment** writes no event: nothing a consumer needs happened (R2, scope).
- **The outbox INSERT fails** (for example the payload is not an object, or a duplicate `(booking_id, event_type)` that the state guard should have made impossible): the whole transaction rolls back; the request returns `500` and the booking stays `pending` for the reconciler, or the cancel can be retried (R4).
- **Two events for one booking and type** are refused by `outbox_events_one_per_transition`, a second line of defence behind the guarded `UPDATE`s (R1, R2).
- **The broker is down or slow**: bookings and cancels don't notice; the relay backs off to 30 s and catches up when the broker returns (R8). The readiness probe never checks the broker, so Kubernetes doesn't take the API out of service for it.
- **The relay publishes, then dies before marking**: the next leader publishes the same rows again with the same `eventId`s; consumers skip them (R9, R10).
- **Part of a batch is acknowledged**: nothing is marked and the whole batch is retried, so some events are delivered twice (R6 (d), R10).
- **Two API pods during a rolling deploy**: one relay holds the leader lock; the other waits. When the old pod stops, its connection closes, the lock is released, and the new pod's relay becomes leader within 5 seconds (R7).
- **`KAFKA_BROKERS` unset** on the API (local `go run`, CI's stack job): events pile up unpublished, which is harmless and visible, and nothing is ever deleted unpublished (R15, R16).
- **`KAFKA_BROKERS` malformed**: `"redpanda"` (no port), `"redpanda:0"`, `"redpanda:65536"`, `"redpanda:x"`, `"redpanda:+9092"`, `"redpanda:09092"`, `":9092"`, `"a:1,,b:2"`, `"a:1, b:2"`, `"a:1\tb:2"`, `"   "`, a trailing comma, or 11 entries stop the process at startup; `"redpanda:9092"`, `"localhost:19092"`, `"[::1]:9092"`, `"redpanda:65535"`, `"redpanda:1"`, a repeated entry and 10 entries are accepted (R16). The error names the first bad entry, or the limit of 10 for too many entries.
- **A message the consumer can't read** (invalid JSON, schema mismatch, `version: 2`, an impossible date, an amount too big for the column): logged and skipped, so one bad message can't block a partition forever. `Decode` checks everything Postgres would otherwise reject, so the only database errors left are the retryable kind (R10) and the two skip cases (R13).
- **The user is missing** (no `users` row for `userId`): the email consumer logs and skips the event rather than retrying forever (R13). Users are never deleted today; this keeps a bad event from blocking a partition.
- **The database is down while consuming**: the consumer retries the same message with back-off and doesn't commit, so nothing is skipped (R10).
- **A consumer applies an event, then dies before committing the offset**: the message is redelivered; `processed_events` already has it, so nothing changes (R10).
- **Two worker pods during a rolling deploy** share each consumer group; the broker gives each partition to one of them. A rebalance mid-message can deliver it to both, and `processed_events`' primary key lets only one apply it (R10).
- **`seed -reset` on staging** truncates bookings, the outbox, the mailbox and the stats. An event still in the topic for a deleted booking fails its foreign key and is skipped (R13). An event consumed after the reset for a booking ID that was reused by a new booking is section 10's accepted risk.
- **The user's email changed** between booking and consumption: the email goes to the address at consumption time, the same as a real system that looks up the recipient when it sends (R11). Roomlock has no way to change an email yet.
- **The worker is stopped mid-batch**: it finishes the message in hand within 5 seconds, commits only the records it handled, and leaves the rest for the next owner of the partition (R10, section 6.5).
- **Old rows**: published outbox rows are deleted after 7 days and `processed_events` after 14; the mailbox and the stats are kept (R15).
- **First worker start on a topic that already has events** (for example the first staging deploy of PR 4, if the relay already ran): both groups start at the earliest retained offset and process everything still in the topic, once (R10).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the inputs are `KAFKA_BROKERS` (R16: empty, malformed, too many, boundaries, check order), the messages a consumer reads (R13: malformed, wrong schema, repeated per R10, reordered per R10), and the outbox rows the relay reads (repeated publish R9, partial batch R6 (d)). No HTTP input changes.
- [x] P4: R18 reuses 010 R18's exact data, requests, counts and warm-up, with the broker setting named; R19 names the broker version and flags, data, request count, warm-up and the two timestamps measured; R8, R7 and R22 name what is measured from where.

### Assumptions

- One Redpanda broker is enough for staging and the demo: replication factor 1, so a lost disk loses unconsumed messages; the outbox can't help there because its rows are already marked published. Acceptable for a demo; production (017) decides.
- A booking's events are small (under 1 KB of JSON), and staging sees at most a few hundred bookings a day, so 3 partitions and 7 days of retention cost almost nothing.
- Both consumers write to Roomlock's own Postgres. They are separate consumer groups in a separate process, but not a separate service with its own database; section 7 explains why.
- The worker and API share one image and one Go module, as `seed` and `promote` already do.
- franz-go's default partitioner for keyed records hashes the key (murmur2, as the Java client does), so one booking's events go to one partition.

## 6. Design

### 6.1 Migration (`api/migrations/000006_events.{up,down}.sql`)

```sql
-- Spec 012 R1: the transactional outbox and the two consumers' tables.

-- Written in the same transaction as the booking change it describes (R2).
CREATE TABLE outbox_events (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id         UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    event_type       TEXT NOT NULL CHECK (event_type IN ('booking.confirmed', 'booking.cancelled')),
    -- The Kafka message key. CASCADE: seed -reset clears events with their bookings.
    booking_id       BIGINT NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    payload          JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    published_at     TIMESTAMPTZ,
    publish_attempts INTEGER NOT NULL DEFAULT 0 CHECK (publish_attempts >= 0),
    -- A booking is confirmed once and cancelled once, so each transition has one event.
    CONSTRAINT outbox_events_one_per_transition UNIQUE (booking_id, event_type)
);
-- The relay's queue: only unpublished rows, in id order.
CREATE INDEX outbox_events_unpublished_idx ON outbox_events (id) WHERE published_at IS NULL;
-- The cleanup's queue: published rows by age.
CREATE INDEX outbox_events_published_at_idx ON outbox_events (published_at) WHERE published_at IS NOT NULL;

-- One row per event a consumer has applied, written in the same transaction as its effect (R10).
CREATE TABLE processed_events (
    consumer     TEXT NOT NULL CHECK (consumer IN ('email', 'analytics')),
    event_id     UUID NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (consumer, event_id)
);
CREATE INDEX processed_events_processed_at_idx ON processed_events (processed_at);

-- The fake mailbox (R11): what a real email provider would have been asked to send.
CREATE TABLE sent_emails (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id   UUID NOT NULL UNIQUE,
    booking_id BIGINT NOT NULL REFERENCES bookings (id) ON DELETE CASCADE,
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    to_address TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('booking_confirmed', 'booking_cancelled')),
    subject    TEXT NOT NULL,
    body       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX sent_emails_user_created_idx ON sent_emails (user_id, created_at DESC, id DESC);

-- The analytics consumer's read model (R12). CASCADE: seed -reset clears it with the hotels.
CREATE TABLE booking_daily_stats (
    day               DATE NOT NULL,
    hotel_id          BIGINT NOT NULL REFERENCES hotels (id) ON DELETE CASCADE,
    confirmed         INTEGER NOT NULL DEFAULT 0 CHECK (confirmed >= 0),
    confirmed_revenue NUMERIC(14, 2) NOT NULL DEFAULT 0 CHECK (confirmed_revenue >= 0),
    cancelled         INTEGER NOT NULL DEFAULT 0 CHECK (cancelled >= 0),
    refunds_owed      NUMERIC(14, 2) NOT NULL DEFAULT 0 CHECK (refunds_owed >= 0),
    PRIMARY KEY (day, hotel_id)
);
```

Down:

```sql
DROP TABLE booking_daily_stats;
DROP TABLE sent_emails;
DROP TABLE processed_events;
DROP TABLE outbox_events;
```

`created_at` uses `clock_timestamp()`, not `now()`: `now()` is the start of the transaction, and R19 measures from the moment the event row is written. `processed_events` has no foreign key: it is a list of message IDs, kept across `seed -reset` so a message still in the topic is never applied twice.

### 6.2 Flow

```mermaid
sequenceDiagram
    participant API as API (Book / Cancel / Reconcile)
    participant PG as Postgres
    participant R as Relay (leader, in API pod)
    participant RP as Redpanda (booking-events)
    participant E as worker: email
    participant A as worker: analytics
    API->>PG: BEGIN; lock hold, booking, inventory; UPDATE bookings; INSERT outbox_events; COMMIT
    loop every 500 ms, or at once after a full batch
        R->>PG: SELECT ... WHERE published_at IS NULL ORDER BY id LIMIT 100
        R->>RP: produce (key = booking id), wait for acks
        R->>PG: UPDATE outbox_events SET published_at = clock_timestamp() WHERE id = ANY(...)
    end
    RP-->>E: fetch
    E->>PG: BEGIN; INSERT processed_events ON CONFLICT DO NOTHING; INSERT sent_emails; COMMIT
    E->>RP: commit offset
    RP-->>A: fetch
    A->>PG: BEGIN; INSERT processed_events ON CONFLICT DO NOTHING; upsert booking_daily_stats; COMMIT
    A->>RP: commit offset
```

Every arrow that crosses a process can fail. The table in section 5's edge cases says what each failure costs: never a lost event, at worst a duplicate delivery that `processed_events` absorbs.

### 6.3 Writing the event (`internal/booking`) and the message

`confirm` (010's transaction 2, shared by `Book` and `Reconcile`) and `Cancel` gain one statement after their guarded `UPDATE bookings`, run only when that `UPDATE` changed a row (`RowsAffected() == 1`; `confirm` already returns early when the booking is no longer `pending`). It is a single `INSERT ... SELECT` that builds the payload from the same joins as `GET /bookings/{id}`:

```sql
INSERT INTO outbox_events (event_type, booking_id, payload)
SELECT $2, b.id, jsonb_build_object(
    'bookingId', b.id, 'userId', b.user_id,
    'hotelId', ho.id, 'hotelName', ho.name, 'roomTypeId', rt.id, 'roomTypeName', rt.name,
    'checkIn', to_char(h.check_in, 'YYYY-MM-DD'), 'checkOut', to_char(h.check_out, 'YYYY-MM-DD'),
    'nights', h.check_out - h.check_in, 'guests', h.guests,
    'totalPrice', b.total_price::text, 'currency', 'THB', 'freeCancellation', b.free_cancellation,
    'occurredAt', to_char(
        (CASE WHEN $2 = 'booking.confirmed' THEN b.confirmed_at ELSE b.cancelled_at END) AT TIME ZONE 'UTC',
        'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
    'refundAmount', CASE WHEN $2 = 'booking.cancelled' THEN b.refund_amount::text END)
FROM bookings b
JOIN holds h       ON h.id = b.hold_id
JOIN room_types rt ON rt.id = h.room_type_id
JOIN hotels ho     ON ho.id = rt.hotel_id
WHERE b.id = $1
```

The statement must insert exactly one row; zero rows is an error that rolls the transaction back (R4). It reads `holds`, `room_types` and `hotels` without locking them (the hold is already locked by this transaction; the catalog rows never change outside `seed`), and takes only the new row's lock, so R17's order holds.

**The message.** The relay reads `payload || jsonb_build_object('eventId', event_id, 'type', event_type, 'version', 1) AS message_json` and sends those bytes as the value. Booking 3 from the prototype (section 6.7) as a message; its `eventId` is an example, since the prototype only wrote the payload column:

```json
{
  "eventId": "8f0d6c5e-2a7b-4c1e-9d43-0b6f5a1c2e77",
  "type": "booking.cancelled",
  "version": 1,
  "occurredAt": "2026-12-18T10:48:21Z",
  "bookingId": 3,
  "userId": 2,
  "hotelId": 17,
  "hotelName": "Skyline Bangkok Boutique Hotel",
  "roomTypeId": 49,
  "roomTypeName": "Deluxe King",
  "checkIn": "2026-12-28",
  "checkOut": "2026-12-30",
  "nights": 2,
  "guests": 1,
  "totalPrice": "4284.00",
  "currency": "THB",
  "freeCancellation": true,
  "refundAmount": "4284.00"
}
```

That is the whole message: 18 properties, 15 from the payload column plus `eventId`, `type` and `version`.

**Properties (all required, `additionalProperties: false`, P3 for each):**

| Property | JSON type | Source | Can it be null? |
| --- | --- | --- | --- |
| `eventId` | string, UUID | `outbox_events.event_id` | No |
| `type` | string, `booking.confirmed` or `booking.cancelled` | `event_type` | No |
| `version` | integer, `1` | constant | No |
| `occurredAt` | string, `YYYY-MM-DDTHH:MM:SSZ` | `confirmed_at` or `cancelled_at`, already truncated to the second by 010 | No: the transaction just set it |
| `bookingId`, `userId`, `hotelId`, `roomTypeId` | integer, 1 to 9223372036854775807 | IDs | No |
| `hotelName`, `roomTypeName` | string, 1+ characters | catalog | No (`NOT NULL` columns) |
| `checkIn`, `checkOut` | string, `YYYY-MM-DD` | hold | No |
| `nights` | integer 1 to 30 | `check_out - check_in` | No |
| `guests` | integer 1 to 10 | hold | No |
| `totalPrice` | string, `^\d{1,12}\.\d{2}$` | `bookings.total_price::text` | No |
| `currency` | string, `THB` | constant | No |
| `freeCancellation` | boolean | booking snapshot | No |
| `refundAmount` | string `^\d{1,12}\.\d{2}$`, or `null` | `bookings.refund_amount::text` on `booking.cancelled`, else SQL `NULL` | Yes: always on `booking.confirmed`; on `booking.cancelled` when no refund is owed. `jsonb_build_object` writes SQL `NULL` as JSON `null`, so the key is never absent. Consumers decode it into a `*string` (`nil` for `null`) |

Money stays a decimal string, as in the HTTP API, so no consumer ever sees a float. The email address is deliberately not in the event (R20): events stay in the topic for 7 days and are read by every consumer, and only the email consumer needs the address, which it looks up.

**Schema file.** `api/events/booking-event.v1.schema.json` (JSON Schema 2020-12) states the table above, with a `pattern` on every string that has a format (UUID, `YYYY-MM-DD`, `YYYY-MM-DDTHH:MM:SSZ`, and `^\d{1,12}\.\d{2}$` for amounts, which fits `NUMERIC(14, 2)`), `minimum`/`maximum` on every integer (IDs `1` to `9223372036854775807`), and an `if`/`then` that requires `refundAmount: null` when `type` is `booking.confirmed`. `api/events` is a small Go package (`events.go`) that embeds the file with `//go:embed booking-event.v1.schema.json` and exports the compiled schema, because `go:embed` can't reach a parent directory and the distroless image holds only binaries. The compiler is created with `AssertFormat()`, since `santhosh-tekuri/jsonschema/v6` (already a dependency for the OpenAPI contract test) treats `format` as an annotation under 2020-12 unless told otherwise. Producer tests validate every outbox row they create against it; the consumers' `Decode` validates every message against it and then parses it into a typed struct, checking that `occurredAt` parses with `time.RFC3339` and the dates with `2006-01-02` (which refuses `2026-02-30`), so nothing that reaches the database can fail on a value (R13). Both sides decode JSON for validation with `jsonschema.UnmarshalJSON` (which uses `json.Decoder.UseNumber()`), not `json.Unmarshal` into `any`: a `float64` rounds `9223372036854775807` up to `9223372036854775808`, which would fail the `maximum`. A breaking change means `version: 2` and a new file; adding an optional property is not allowed under `additionalProperties: false` without bumping, which keeps old consumers honest.

### 6.4 The relay (`internal/outbox`)

```go
// Publisher sends a batch and returns nil only when the broker acknowledged every record.
type Publisher interface {
    EnsureTopic(ctx context.Context) error
    Publish(ctx context.Context, msgs []Message) error
}

type Message struct {
    Key   string // decimal booking ID
    Value []byte // message_json
}

type Relay struct {
    Pool          *pgxpool.Pool
    Publisher     Publisher
    LockKey       string        // "outbox:relay"; tests pass their own
    BatchSize     int           // RelayBatchSize = 100
    PollInterval  time.Duration // RelayPollInterval = 500 ms
    LeaderRetry   time.Duration // 5 s
    PublishTimeout time.Duration // 5 s
    Logger        *slog.Logger
}

func (r *Relay) Run(ctx context.Context) // returns when ctx is done
```

A zero or negative `BatchSize`, `PollInterval`, `LeaderRetry` or `PublishTimeout` means its documented default, as for 009's `RunExpiry` and 010's `RunReconciler`. `EnsureTopic` runs under `PublishTimeout`, like a batch.

`KafkaPublisher` wraps one `kgo.Client` (`kgo.SeedBrokers(...)`, `kgo.DefaultProduceTopic("booking-events")`, required acks all in-sync replicas and idempotent writes, which are franz-go's defaults and are set explicitly so a reader sees them, and `kgo.AllowIdempotentProduceCancellation()`, without which a record already sent ignores R6 (b)'s timeout and a shutdown; a retry may then store a record twice, which R9 already allows) and a `kadm.Client` for `EnsureTopic`. `Publish` calls `ProduceSync` with all records of the batch and returns `FirstErr()`.

The loop, as leader, on the leader connection `c` (a `*pgxpool.Conn` acquired once and released when leadership ends):

```sql
-- batch
SELECT id, booking_id, payload || jsonb_build_object('eventId', event_id, 'type', event_type, 'version', 1) AS message_json
FROM outbox_events
WHERE published_at IS NULL
ORDER BY id
LIMIT $1;

-- after every record is acknowledged
UPDATE outbox_events SET published_at = clock_timestamp() WHERE id = ANY($1);

-- after a failed batch
UPDATE outbox_events SET publish_attempts = publish_attempts + 1 WHERE id = ANY($1);

-- cleanup (R15), repeated while it deletes 1,000 rows
DELETE FROM outbox_events
WHERE id IN (SELECT id FROM outbox_events
             WHERE published_at IS NOT NULL AND published_at < now() - interval '7 days'
             ORDER BY published_at LIMIT 1000);
```

Each statement is its own implicit transaction, so nothing is open while `Publish` waits. The `published_at IS NULL` filter (not "`id` greater than the last one") is what makes a late-committing lower ID safe (section 3). The batch query uses `outbox_events_unpublished_idx` (plan in section 6.7 (d)); the index only holds unpublished rows, so it stays tiny however big the table gets.

**Leadership.** The relay acquires `c` from the pool and runs `SELECT pg_try_advisory_lock(hashtextextended($1, 0))` on it. `true` makes it leader; `false` releases `c` (it holds no lock, so it is safe to return to the pool) and sleeps `LeaderRetry`. A failed `Acquire` or lock query also sleeps `LeaderRetry`, so a Postgres outage can't spin the loop. Leadership ends in two ways, and neither may return a connection that might still hold the lock to the pool:

- **An error on `c`** (any statement fails): the relay closes the underlying connection with `c.Conn().Close(closeCtx)`, then calls `c.Release()` so the pool drops it and frees the slot. Postgres releases a session lock when its connection ends.
- **`ctx` is cancelled** (shutdown): the relay runs `SELECT pg_advisory_unlock(hashtextextended($1, 0))` on `c` under a fresh context, `context.WithTimeout(context.Background(), 2*time.Second)`, because the cancelled `ctx` would fail the call before it reached Postgres. If the unlock returns `true`, it releases `c` to the pool; if it fails or returns `false`, it closes `c.Conn()` before `c.Release()`, as above.

So a rolling deploy hands over within one `LeaderRetry` (5 s), and a test with three relays on one pool sees a standby take over. The pool's default size (`max(4, CPUs)`) loses one connection to the leader; the relay is the only long holder.

**Why per-booking order holds (R7).** A booking's `booking.cancelled` row is inserted by a transaction that first locked the booking row and found it `confirmed`, so the confirming transaction, which inserted `booking.confirmed`, had already committed. Identity values are handed out at insert time, so the cancelled row's `id` is larger and the confirmed row is visible to every snapshot that sees the cancelled one. The single leader reads both in `id` order and produces them in one call (or the confirmed one in an earlier call), both to the partition chosen by the same key; franz-go's idempotent producer keeps records of one partition in order across its own retries. A failed batch is retried whole, so a duplicate can follow (`confirmed, cancelled, confirmed, cancelled`), but the first delivery of each is in order.

### 6.5 The worker and the email consumer (`cmd/worker`, `internal/consumer`)

`cmd/worker` loads `DATABASE_URL` and `KAFKA_BROKERS` (R16), opens a pool, and runs, until `SIGTERM` or `SIGINT`, three goroutines: the email consumer, the analytics consumer, and the hourly `processed_events` cleanup, repeated while it deletes 1,000 rows:

```sql
DELETE FROM processed_events
WHERE (consumer, event_id) IN (
    SELECT consumer, event_id FROM processed_events
    WHERE processed_at < now() - interval '14 days'
    ORDER BY processed_at, consumer, event_id LIMIT 1000);
```

Shutdown finishes the message in hand (at most one more `handle` attempt), commits the offsets of the records it handled, leaves the group and closes the pool, within the pod's 20-second grace period. It serves no HTTP and has no probes; spec 014 adds metrics and a liveness signal.

Each consumer is one `kgo.Client` with `kgo.ConsumerGroup(group)`, `kgo.ConsumeTopics("booking-events")`, `kgo.DisableAutoCommit()`, `kgo.ConsumeResetOffset(kgo.NewOffset().AtStart())` and `kgo.BlockRebalanceOnPoll()`, so a rebalance waits until the fetched records are handled and committed. With auto-commit off, franz-go still counts every polled record as "uncommitted", so `CommitUncommittedOffsets` would also commit records that were fetched but never handled; the loop therefore commits exactly the records it handled, with `CommitRecords`:

```go
for ctx.Err() == nil {
    pollOnce(ctx, cl) // one poll, below
}

func pollOnce(ctx context.Context, cl *kgo.Client) {
    fetches := cl.PollFetches(ctx)
    defer cl.AllowRebalance() // on every path, so a fetch error can't stall the group
    // log fetch errors (not ctx's); records from healthy partitions are still handled
    var done []*kgo.Record
    for _, rec := range fetches.Records() {
        if ctx.Err() != nil {
            break // records after this one stay uncommitted and are redelivered
        }
        ev, err := Decode(rec.Value) // JSON, schema with AssertFormat, typed parse
        if err == nil {
            // Retries with back-off (R10) until success, a skip (R13 returns nil) or ctx is done.
            // Each attempt runs under a context that survives ctx's cancellation for up to
            // 5 s (context.WithoutCancel plus a timeout), so the attempt in hand can finish.
            err = retryWithBackoff(ctx, func(actx context.Context) error { return handle(actx, ev) })
        } else {
            logPoison(rec, err) // R13
            err = nil
        }
        if err != nil {
            break // shut down before this record was applied: don't commit it
        }
        done = append(done, rec)
    }
    commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
    defer cancel()
    cl.CommitRecords(commitCtx, done...) // only handled or skipped records (R10)
}
```

Records are handled one at a time, in partition order, so `done` is a prefix of each partition's records and committing them never skips one.

`handle` for both consumers:

```sql
BEGIN;
INSERT INTO processed_events (consumer, event_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;
-- RowsAffected() == 0: a duplicate; COMMIT and stop.
-- otherwise the consumer's effect (below), then
COMMIT;
```

**Email effect.** `SELECT email FROM users WHERE id = $userId`; zero rows rolls back and is skipped with a `warn` line (R13), since retrying could never succeed and would block the partition. Then `Mailer.Send(ctx, tx, Email{...})`. The fake mailer inserts into `sent_emails` with `event_id`, `booking_id`, `user_id`, `to_address`, `kind`, `subject` and `body`. A real mailer would not take `tx`; section 10 says what it would need instead.

**Templates.** Plain text, values inserted as they are in the event (no number formatting, so tests compare exact strings). `{nights}` is followed by `night` when it is 1 and `nights` otherwise. The `Subject:` line below is not part of the body: `subject` stores only the text after `Subject: `, with each CR and each LF replaced by one space (so CRLF becomes two spaces). `body` is everything after the blank line that follows it, with `\n` line ends, ending with `Roomlock\n` (one trailing newline).

`booking_confirmed`:

```text
Subject: Your booking at {hotelName} is confirmed

Hi,

Your booking #{bookingId} is confirmed.

Hotel: {hotelName}
Room: {roomTypeName}
Check-in: {checkIn}
Check-out: {checkOut} ({nights} nights)
Guests: {guests}
Total paid: {currency} {totalPrice}
Free cancellation: {"Yes, until the day before check-in" | "No"}

Roomlock
```

`booking_cancelled`:

```text
Subject: Your booking at {hotelName} is cancelled

Hi,

Your booking #{bookingId} at {hotelName}, {checkIn} to {checkOut}, is cancelled.

{refundAmount != null: "We are refunding {currency} {refundAmount} to your card." | "This booking was not refundable, so no refund is due."}

Roomlock
```

### 6.6 The analytics consumer

Its effect is one upsert, run only for a new event:

```sql
INSERT INTO booking_daily_stats AS s (day, hotel_id, confirmed, confirmed_revenue, cancelled, refunds_owed)
VALUES (($1::timestamptz AT TIME ZONE 'UTC')::date, $2, $3, $4::numeric, $5, $6::numeric)
ON CONFLICT (day, hotel_id) DO UPDATE SET
    confirmed         = s.confirmed + EXCLUDED.confirmed,
    confirmed_revenue = s.confirmed_revenue + EXCLUDED.confirmed_revenue,
    cancelled         = s.cancelled + EXCLUDED.cancelled,
    refunds_owed      = s.refunds_owed + EXCLUDED.refunds_owed;
```

with `($3, $4, $5, $6) = (1, totalPrice, 0, 0)` for `booking.confirmed` and `(0, 0, 1, coalesce(refundAmount, 0))` for `booking.cancelled`. Addition commutes, so the order events arrive in doesn't matter; `processed_events` makes each count once. `confirmed_revenue` is gross: a booking confirmed today and cancelled tomorrow adds to today's revenue and tomorrow's `refunds_owed`. Spec 016's dashboard can subtract. Days are UTC dates, as every date rule since 002.

### 6.7 Prototype against PostgreSQL and the seed (P1)

Run on 2026-12-18 with PostgreSQL 16 (the dev container's), migrations `000001` to `000005`, the default seed (`seed -reset`: 500 hotels, 1,509 room types, 135,810 inventory rows), and a local API built from `main` at `dbe02e3`. The scripts are in the project files under `roomlock/spec-012-p1/`: `make_bookings.sh` (10 users book 30 stays through the real API with `pm_card_ok`, stay today + 10 to today + 12; 3 holds found no room, 27 bookings were made; every third was cancelled), `queries.sql`, `compare_payload.sh` and `prototype.sql`.

Resulting bookings:

```text
  status   | free_cancellation | refund_status | count
-----------+-------------------+---------------+-------
 cancelled | f                 |               |     2
 cancelled | t                 | succeeded     |     8
 confirmed | f                 |               |     7
 confirmed | t                 |               |    10
```

**Migration.** Section 6.1's `up`, `down`, `up` all succeeded on that database. In a transaction that was rolled back, `TRUNCATE hotels RESTART IDENTITY CASCADE` cascaded to `booking_daily_stats`, `outbox_events` and `sent_emails` and left `processed_events` (37 rows) and `users` (10 rows) as they were (R1).

**(a) Events per transition (R2, R5 (d)).** `queries.sql` Q1 counts the transitions; `prototype.sql` (a) then backfilled the outbox with section 6.3's payload for each, and the counts agree:

```text
    event_type     | count          (Q1, from bookings)
-------------------+-------
 booking.confirmed |    27
 booking.cancelled |    10

INSERT 0 37                         (prototype (a), one row per transition)
```

**(b) Payload vs `GET /bookings/{id}` (R3).** `compare_payload.sh` logs in as each user and, for every booking, compares `hotelName`, `roomTypeName`, `checkIn`, `checkOut`, `nights`, `guests`, `totalPrice` and `freeCancellation` from `GET /bookings/{id}` with the same fields built by section 6.3's joins (as `json_build_object`, both sides sorted with `jq -cS`):

```text
identical: 27, different: 0
```

The cancelled, refunded booking 3's payload is the example in section 6.3 (minus `eventId`, `type`, `version`, which the relay adds); its `refundAmount` `"4284.00"` equals its `totalPrice`, as 010 R12 says for free cancellation.

**(c) Stats vs bookings, with duplicates and reversed order (R10, R12).** `prototype.sql` (b) ran section 6.6's `processed_events` insert and upsert for all 37 events, then again for all 37 in reverse `id` order. Then it compared the table with this query over `bookings`, both ways:

```sql
WITH s AS (
    SELECT b.*, rt.hotel_id FROM bookings b
    JOIN holds h ON h.id = b.hold_id JOIN room_types rt ON rt.id = h.room_type_id),
c AS (SELECT (confirmed_at AT TIME ZONE 'UTC')::date AS day, hotel_id,
             count(*) AS confirmed, sum(total_price) AS confirmed_revenue
      FROM s WHERE confirmed_at IS NOT NULL GROUP BY 1, 2),
x AS (SELECT (cancelled_at AT TIME ZONE 'UTC')::date AS day, hotel_id,
             count(*) AS cancelled, coalesce(sum(refund_amount), 0) AS refunds_owed
      FROM s WHERE cancelled_at IS NOT NULL GROUP BY 1, 2),
expected AS (
    SELECT coalesce(c.day, x.day) AS day, coalesce(c.hotel_id, x.hotel_id) AS hotel_id,
           coalesce(c.confirmed, 0)::int AS confirmed, coalesce(c.confirmed_revenue, 0) AS confirmed_revenue,
           coalesce(x.cancelled, 0)::int AS cancelled, coalesce(x.refunds_owed, 0) AS refunds_owed
    FROM c FULL JOIN x ON x.day = c.day AND x.hotel_id = c.hotel_id),
actual AS (SELECT day, hotel_id, confirmed, confirmed_revenue, cancelled, refunds_owed FROM booking_daily_stats)
SELECT (SELECT count(*) FROM expected) AS expected_rows, (SELECT count(*) FROM actual) AS actual_rows,
       (SELECT count(*) FROM (SELECT * FROM expected EXCEPT SELECT * FROM actual) d) AS missing,
       (SELECT count(*) FROM (SELECT * FROM actual EXCEPT SELECT * FROM expected) d) AS extra,
       (SELECT count(*) FROM processed_events WHERE consumer = 'analytics') AS processed;
```

```text
 expected_rows | actual_rows | missing | extra | processed
---------------+-------------+---------+-------+-----------
            27 |          27 |       0 |     0 |        37
```

74 deliveries, 37 applied, and the read model equals the source. (Totals for reference, from `queries.sql` Q2: 27 confirmed for THB 103,962.00 of revenue, 10 cancelled with THB 23,004.00 of refunds owed.) This query is R12's test oracle.

**(d) The relay's batch query plan.**

```text
 Limit
   ->  Sort
         Sort Key: id
         ->  Bitmap Heap Scan on outbox_events
               Recheck Cond: (published_at IS NULL)
               ->  Bitmap Index Scan on outbox_events_unpublished_idx
```

It reads only the partial index of unpublished rows.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] Every requirement about equality or consistency was run against seed data with its query and result above: events per transition (R2, R5), payload vs `GET /bookings/{id}` (R3), stats vs bookings with duplicate and reordered delivery (R10, R12), the `seed -reset` cascade (R1).
- [x] Every column cast to text for output has a new name in Go-facing SQL (`message_json`; the payload's `::text` casts are inside `jsonb_build_object` and never sorted).
- [x] P3: the property table in section 6.3 covers every value and its `null`; `published_at` (nullable, scanned only in tests as `*time.Time`), `processed_events` lookups (`RowsAffected`, no scan), the user lookup (zero rows rolls back and skips the event with a `warn` line, R13), and the stats upsert (no nullable inputs: `coalesce(refundAmount, 0)`).

### 6.8 Local stack, CI and staging

**Docker Compose.** A `redpanda` service (`docker.redpanda.com/redpandadata/redpanda:v26.3.2`, command `redpanda start --mode dev-container --smp 1 --memory 1G --kafka-addr internal://0.0.0.0:9092,external://0.0.0.0:19092 --advertise-kafka-addr internal://redpanda:9092,external://localhost:19092 --set redpanda.auto_create_topics_enabled=false`, a health check with `rpk cluster health`), `KAFKA_BROKERS: redpanda:9092` on `api`, and a `worker` service built from `./api` with `entrypoint: ["/worker"]`. A developer running `go run ./cmd/api` on the host uses `KAFKA_BROKERS=localhost:19092`.

**CI.** Go tests use `kfake` (an in-process Kafka cluster) for everything except R19, so `go test ./...` still needs only Postgres. The `api` test job adds one step before the tests that starts Redpanda with `docker run` (same image and flags, port 19092) and waits up to 60 seconds for `docker exec <container> rpk cluster health --watch --exit-when-healthy`, failing the step if it isn't healthy, and sets `TEST_KAFKA_BROKERS=localhost:19092` and `KAFKA_REQUIRED=1`; R19's test skips when `TEST_KAFKA_BROKERS` is unset (local runs) but fails instead of skipping when `KAFKA_REQUIRED=1`, so CI can't silently skip it. The stack job (006 R27) is unchanged: it doesn't set `KAFKA_BROKERS`, so its API runs without a relay.

**Staging.** `deploy/base/redpanda.yaml`: a ClusterIP `Service` `redpanda` (port 9092) and a one-replica `StatefulSet` running `redpanda start --mode dev-container --smp 1 --memory 1G --kafka-addr 0.0.0.0:9092 --advertise-kafka-addr redpanda:9092 --set redpanda.auto_create_topics_enabled=false` (one unnamed listener, so the bind and advertised addresses match; Compose's named `internal`/`external` pair is only for reaching the broker from the host), `runAsNonRoot: true`, `runAsUser: 101`, `runAsGroup: 101` and `fsGroup: 101` (the image's `redpanda` user), `seccompProfile: RuntimeDefault`, `allowPrivilegeEscalation: false`, all capabilities dropped (the `restricted` level 007 R17 enforces), a readiness probe running `rpk cluster health --exit-when-healthy`, requests `100m` CPU and `1Gi` memory, limit `1280Mi`, and a 5 GiB `local-path` volume. `deploy/base/worker.yaml`: a one-replica `Deployment`, the API image with `command: ["/worker"]`, the same security context as `api`, `DATABASE_URL` from the `postgres` Secret, `KAFKA_BROKERS=redpanda:9092`, requests `10m` / `16Mi`, limit `64Mi`, `terminationGracePeriodSeconds: 20`. `api.yaml` gains `KAFKA_BROKERS=redpanda:9092`. The API Dockerfile copies `/worker` like `/seed`.

**Memory budget (R21).** Current limits at rest add up to 1,152 MiB (008's note: Postgres 512, API 256, web 384). Redpanda adds 1,280 and the worker 64, for 2,496 MiB under the new 2,560 MiB ceiling. `verify-staging.sh`'s `memory_budget` takes the new numbers, and the check is renamed `012 R21: memory limits and node usage fit the budget`; spec 007's R21 row and test plan point to it in the same PR, with a Changelog line, as README rule 5 requires for changing an approved spec. A new admin check `012 R21: booking-events exists with 3 partitions` runs `rpk topic describe booking-events` in the Redpanda pod.

**First deploy.** The Redpanda image is about 150 MB per architecture. The deploy applies the new StatefulSet without waiting on it (the API works without a broker, R8), so a slow first pull can't fail the API's rollout the way spec 020's web image did; `verify-staging.sh smoke` doesn't check Redpanda. `deploy.sh`'s `rollout()` does wait for `deploy/worker` as well as `deploy/api` and `deploy/web`: the worker uses the API image the deploy already pulled, and a worker that exits at startup (R16) should fail the deploy and roll back.

### 6.9 Rollout

- **PR 1** adds migration `000006`, the schema file, and the outbox INSERT in `confirm` and `Cancel`, with tests for R1 to R5, R17 (write side), R18 and R20 (payload). No relay yet: on staging, events accumulate unpublished, which is harmless (a few rows a day) and proves the write path in production-like conditions.
- **PR 2** adds `internal/outbox` (relay, `KafkaPublisher`, cleanup), `KAFKA_BROKERS` parsing, the relay wiring in `cmd/api`, Redpanda in Docker Compose, and kfake tests for R6 to R9, R14 to R17 and R20 (message value). Staging still has no `KAFKA_BROKERS`, so its relay stays off.
- **PR 3** adds `cmd/worker` and `internal/consumer` (both consumers, the fake mailer, cleanup), the worker in Docker Compose, the CI Redpanda step, and tests for R9 to R13, R15, R16, R19 and R20 (logs).
- **PR 4** adds Redpanda and the worker to staging, sets `KAFKA_BROKERS` on the API, updates `verify-staging.sh` and spec 007's R21 pointer, adds the runbook sections ("Read the fake mailbox", "Drill: broker down") and records R21 and R22 from Art's `verify-staging.sh admin` run and the drill. The first relay pass publishes everything PR 1 left in the outbox; the worker's groups start at the earliest offset, so the backlog gets its emails once.

Each PR leaves `main` deployable: no PR requires the next one to be safe.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Transactional outbox (chosen) vs publish after commit vs publish inside the transaction | The event commits with the booking; the broker can be down; no lock is held across a network call | One more table and a relay; events are delayed by up to a poll interval | Outbox. The other two lose or invent events (section 2) |
| Polling relay (chosen) vs change data capture (Debezium, or a logical replication slot) | Plain SQL; no Postgres configuration change; nothing new to run | Polls every 500 ms; reads the table it writes | Polling. Debezium needs Kafka Connect, a JVM of about 1 GB that the staging budget can't afford; logical replication needs `wal_level = logical` and a slot that can fill the disk if the reader stops. Worth revisiting at real scale |
| Poll every 500 ms (chosen) vs `LISTEN/NOTIFY` to wake the relay | One code path; measurable latency (R19) | Up to 500 ms of extra delay; an idle index probe twice a second | Poll. `NOTIFY` can be added later without changing the contract |
| One leader by advisory lock (chosen) vs every relay claims rows with `FOR UPDATE SKIP LOCKED` and a lease (like 010's reconciler) vs a separate one-replica relay Deployment | Ordered publishing per booking; no row locks; works with the two pods of a rolling deploy | Only one pod publishes; a held connection | Advisory lock. `SKIP LOCKED` workers can reorder a booking's two events across pods; a separate Deployment costs memory and still has two pods during its own rollout |
| Relay inside the API process (chosen) vs inside the worker | The outbox belongs to the service that writes it; the API already runs background loops (sessions, holds, reconciler) | The API pod gains a Kafka client | Inside the API |
| Consumers in a separate `worker` process (chosen) vs goroutines in the API | A slow or crashing consumer can't affect bookings; scales and restarts on its own; shows the pattern | One more Deployment (64 MiB) | Separate worker, same image |
| Consumers write to the shared Postgres (chosen) vs a separate database per consumer | No new database to run on a 12 GB VM; one backup | Not the "each service owns its data" ideal | Shared database, separate tables. The consumers only reach each other through the topic, so splitting the database later changes no message |
| Dedupe table `processed_events` (chosen) vs natural idempotency only (for example `sent_emails.event_id UNIQUE`) | One pattern for both consumers; works for counters, which are not naturally idempotent | One extra insert per message | Dedupe table; `sent_emails.event_id UNIQUE` stays as a second guard |
| At-least-once + idempotent consumers (chosen) vs Kafka transactions and exactly-once semantics | Simple producer; correctness lives in one place we can test | Duplicates reach consumers | At-least-once. Kafka's exactly-once covers Kafka-to-Kafka pipelines; our side effects are Postgres writes, which it can't include |
| Log and skip poison messages (chosen) vs a dead-letter topic | No second topic and no replay tooling | A bad message is only in the logs and the topic's 7 days | Skip. Only our own relay writes the topic, and its messages are schema-checked in tests, so a poison message means a bug, which the log line points to |
| JSON with a JSON Schema file (chosen) vs Avro or Protobuf with a schema registry | Readable with `rpk topic consume`; reuses the contract-test library; no registry to run | Bigger messages; no enforced compatibility at the broker | JSON. The same contract-first idea as P6, at demo scale |
| Look the email address up when sending (chosen) vs put it in the event | No personal data in a topic every consumer reads for 7 days | The email consumer reads `users` | Look it up |
| Redpanda (chosen) vs Apache Kafka (KRaft) vs NATS or Redis Streams | Kafka API (the skill employers ask for) in one binary with no JVM; fits the budget | Not Apache Kafka itself | Redpanda, as the backlog planned |
| franz-go (chosen) vs confluent-kafka-go vs segmentio/kafka-go | Pure Go, idempotent producer by default, `kadm` for topics, `kfake` for tests | A smaller community than Confluent's | franz-go. confluent-kafka-go needs cgo and librdkafka, which the static distroless image can't run |
| Fake mailbox (chosen) vs real email | No account, DNS records or secrets | Nobody receives an email | Fake: Art's choice on 2026-12-18 |

## 8. Test plan

**Fixtures.** Tests that commit rows follow 009 and 010's section 8 rules (own hotel in a unique test city, own users, shared catalog lock `20091`, `20092` for pinned-clock `ExpireHolds` and `Reconcile`). New rules:

- Tests that run a `Relay` hold a new advisory lock `20093` exclusively, pass their own `LockKey` and topic, and assert only on their own bookings' outbox rows: a relay publishes every unpublished row in the database, including other packages' events. No other test asserts on `published_at`.
- `TestEndToEnd_R19_*` holds the catalog lock `20091` exclusively (R19), like `cmd/seed`'s tests, so other packages' events don't reach its relay or skew its timing.
- Consumer tests use their own kfake cluster (or, for R19, their own topic and consumer group names on the real broker), so they never see another test's messages.
- `t.Cleanup` deletes `sent_emails`, then `outbox_events` (both also cascade from `bookings`), and the test's `processed_events` rows by `event_id`.

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | CI step + integration | Migration up, down, up in CI; `TestMigration_R1_EventsSchemaAndConstraints` (PR 1: each `CHECK` refuses its illegal row; `outbox_events_one_per_transition` refuses a second event of one type; `processed_events` primary key; `ON DELETE` behaviour of every foreign key); `TestSeed_R1_ResetClearsEventsKeepsProcessed` (PR 1, `cmd/seed`) |
| R2 | Integration | `TestEvents_R2_OneEventPerTransition` (PR 1: confirm via `Book` and via `Reconcile`, cancel; and none for a replay of each 010 R7 state, a second cancel, a decline, a given-up payment, and a `confirm` that finds the booking no longer `pending`) |
| R3 | Integration | `TestEvents_R3_PayloadMatchesBookingAndSchema` (PR 1: every event validates against the schema file; fields equal `getBooking`'s; `occurredAt`; `refundAmount` `null` on confirmed, on a non-refundable cancel, and on a `0.00` total, and equal to `refund.amount` on a refundable cancel) |
| R4 | Integration | `TestEvents_R4_EventAndChangeCommitTogether` (PR 1: a test hook fails the transaction after the outbox INSERT, then with a failing INSERT: no event, booking still `pending` or `confirmed`, inventory unchanged, error returned) |
| R5 | Integration (concurrency) | `TestEvents_R5_ConcurrencyMatchesTransitions` (PR 1, `-race`: 010 R10 (b), R12's 20 cancels, R8's 3 reconcilers and R14's mixed workload, each followed by its event count) |
| R6 | Integration (kfake) | `TestRelay_R6_PublishesInOrderAndMarksAfterAck` (PR 2: key, value, order, `published_at` only after ack, full-batch repoll, back-off 1, 2, 4 … 30 s with an injected clock, `publish_attempts`, leader connection failure ends leadership); `TestRelay_R6_PublishStopsWhenBrokerDrops` (the broker goes away after a successful publish: the timeout and a cancelled context each end `Publish` with an error); `TestRelay_R6_NoTransactionWhilePublishing` (PR 2: while `Publish` blocks, another connection's `SELECT ... FOR UPDATE NOWAIT` on the batch rows succeeds and `pg_stat_activity` shows the leader connection `idle`, not `idle in transaction`) |
| R7 | Integration (kfake, concurrency) | `TestRelay_R7_SingleLeaderAndFailover` (PR 2: three relays on one pool, a publisher that records which relay called it, never two at once; cancel the leader, a new event is published within 10 s; terminate the leader's backend with `pg_terminate_backend`, same; after each, no pooled connection holds the lock, checked in `pg_locks`); `TestRelay_R7_ConfirmedBeforeCancelledPerBooking` (PR 2: read each partition from offset 0) |
| R8 | Integration (kfake) | `TestRelay_R8_BrokerDownBookingsUnaffected` (PR 2: kfake stopped, `Book` and `Cancel` return as in 010 and `/readyz` is `200`; rows stay unpublished; a new kfake on the same address, all published within 35 s) |
| R9 | Integration (kfake) | `TestRelay_R9_PublishedButNotMarkedIsRepublished` (PR 2: the mark `UPDATE` fails once; the batch appears twice in the topic with the same `eventId`s); `TestConsumers_R9_DuplicatesChangeNothing` (PR 3: consumers over that topic give the same rows as over a clean one) |
| R10 | Integration (kfake) | `TestConsumers_R10_IdempotentAndOrderInsensitive` (PR 3: every event twice, reversed the second time, vs once in order: identical `sent_emails` and `booking_daily_stats`); `TestConsumers_R10_CommitsOnlyAfterDBCommit` (PR 3: a failing transaction leaves the committed offset unchanged and the same message is retried with back-off until the database recovers; cancelling the context mid-batch commits only the handled records, and a restarted consumer receives the rest; a fetch error still allows rebalancing); `TestConsumers_R10_NewGroupStartsAtEarliest` (PR 3) |
| R11 | Unit + integration | `TestEmail_R11_Templates` (PR 3: both kinds, 1 and 2 nights, refund and no refund, CR/LF in a hotel name); `TestEmail_R11_SendsOncePerEvent` (PR 3: `to_address` is the user's email at processing time) |
| R12 | Integration | `TestAnalytics_R12_StatsEqualBookings` (PR 3: after a workload of confirms and cancels, refundable and not, across two UTC days with a pinned clock, the section 6.7 (c) query returns `missing = 0`, `extra = 0`) |
| R13 | Integration (kfake) | `TestConsumers_R13_PoisonMessagesSkipped` (PR 3: each malformed case from R13 is logged once with partition and offset and without the value, changes nothing, and the next valid message is processed); `TestConsumers_R13_ForeignKeyViolationSkipped` (PR 3: an event for a deleted booking, and an email event for a missing user) |
| R14 | Integration (kfake) | `TestRelay_R14_EnsuresTopic` (PR 2: creates with 3 partitions, RF 1 and 7-day retention; an existing topic with 1 partition is used and logged; a failing `CreateTopics` publishes nothing) |
| R15 | Integration | `TestRelay_R15_CleanupDeletesOnlyOldPublished` (PR 2: 2,500 old published rows deleted in 3 statements; unpublished and recent rows kept); `TestWorker_R15_CleanupProcessedEvents` (PR 3) |
| R16 | Unit | `TestConfig_R16_KafkaBrokers` (PR 2: every accepted and refused value in the edge-case list, in R16's check order, the error names the first bad entry or the limit); `TestAPI_R16_NoBrokersNoRelay` (PR 2, `cmd/api`: unset `KAFKA_BROKERS` starts no relay and logs `outbox relay disabled` once); `TestWorker_R16_RequiresKafkaBrokers` (PR 3) |
| R17 | Integration | Covered by R6's no-transaction test and R5's deadlock-free runs; `TestEvents_R17_OutboxInsertIsLastLock` (PR 1: while a confirm is paused after its inventory update, its outbox row is not yet inserted, checked with a statement hook) |
| R18 | Measured | 010 R18's (a) and (c) with migration `000006` and the outbox INSERT, `KAFKA_BROKERS` unset; recorded in PR 1's summary and section 11 |
| R19 | Integration (real Redpanda in CI) + measured | `TestEndToEnd_R19_BookingToEmailLatency` (PR 3: R19's exact setup; asserts p95 < 2 s and every booking has one email and one stats increment; logs p50, p95 and max, recorded in section 11) |
| R20 | Unit + integration | `TestEvents_R20_PayloadHasOnlyAllowedFields` (PR 1: schema `additionalProperties: false`, and a scan of every payload for the forbidden values of the test's own user and booking); `TestRelay_R20_MessageValueHasOnlyAllowedFields` (PR 2: the `message_json` the relay sends validates against the schema and contains none of the forbidden values); `TestConsumers_R20_NoSecretsLogged` (PR 3: captures relay and worker `slog` output over a run that includes poison messages carrying the forbidden values, asserts the expected lines are present and none of the forbidden values appear) |
| R21 | Shell checks (admin mode) | `012 R21: memory limits and node usage fit the budget`; `012 R21: booking-events exists with 3 partitions` (PR 4, Art's run) |
| R22 | Measured (drill) | Runbook "Drill: broker down" on staging (PR 4, Art's run): time from Redpanda ready to both `sent_emails` rows, recorded in section 11 |

## 9. Tasks

- [x] PR 1: Migration `000006_events`; `api/events/booking-event.v1.schema.json`; the outbox INSERT in `confirm` and `Cancel`; `cmd/seed` reset test; R18 measured in the summary (R1 to R5, R17, R18, R20 payload).
- [x] PR 2: `internal/outbox` (relay, `KafkaPublisher`, topic, cleanup); `KAFKA_BROKERS` in `internal/config`; relay wiring in `cmd/api`; Redpanda in Docker Compose; franz-go, kadm and kfake dependencies (R6 to R9, R14, R15 relay, R16 API, R17, R20 message value).
- [x] PR 3: `cmd/worker` and `internal/consumer` (email with the fake mailer, analytics, offsets, poison handling, cleanup); the worker in Docker Compose and the Dockerfile; the CI Redpanda step and `TestEndToEnd_R19_*` (R9 to R13, R15 worker, R16 worker, R19, R20 logs).
- [x] PR 4: Staging: `redpanda.yaml`, `worker.yaml`, `KAFKA_BROKERS` on the API, `verify-staging.sh` checks and budget, spec 007 R21 pointer, runbook sections; R21 and R22 recorded from Art's runs (R21, R22).

## 10. Risks and open questions

- **A reused booking ID after `seed -reset`.** The nightly staging reseed truncates bookings and restarts their IDs. An event for old booking 5 that is still unconsumed when a new booking 5 exists would pass the foreign key and send an email about the wrong stay. It needs a consumer that is minutes behind at 03:00 Bangkok time and a guest who books in those minutes; the data is fake. Not worth a fix here; a real system never resets IDs.
- **A real mailer can't join the consumer's transaction.** The fake writes `sent_emails` inside the consumer's transaction, so "sent" and "processed" commit together. A real provider is an outside call: the consumer would record the event as processed and the send as pending, call the provider with an idempotency key built from `eventId` (as 010 does for payments), then record the result. Recorded for whoever plugs in a real mailer.
- **One broker, no replication.** A lost Redpanda volume loses messages that were published but not yet consumed. Accepted for staging (Assumptions).
- **Redpanda's memory on the VM.** 1 GB with `--smp 1` in `dev-container` mode is what Redpanda's own single-broker examples run with; PR 4 measures the node and lowers the limit if the pod stays well under it. If staging can't fit it, R21's numbers change in a spec PR, not silently.
- **Spec 013 may want hold events.** If cache invalidation needs to know when a hold takes or returns a room, 013 adds `hold.*` types to `outbox_events_event_type_check`, the schema (as a new file or a `version` bump) and the INSERT in the hold code; the relay doesn't change.
- **Not a risky spec.** 012 adds no endpoint and no authentication, and its only change to booking code is one `INSERT` per transition, covered by 010's concurrency tests plus R5. So it is not added to `RISKY_SPECS`, and its code PRs get the light review only. Art can ask for a security review on PR 1 if he wants one.

No [BLOCKING] questions.

## 11. Outcome

Shipped in four PRs: [#108](https://github.com/artaro/roomlock/pull/108) (migration `000006`, the event schema and the outbox INSERT), [#110](https://github.com/artaro/roomlock/pull/110) (the single-leader relay, `KafkaPublisher` and Redpanda in Compose), [#111](https://github.com/artaro/roomlock/pull/111) (the worker with the email and analytics consumers, and the CI Redpanda step) and [#129](https://github.com/artaro/roomlock/pull/129) (Redpanda and the worker on staging).

**Reviews:** every code PR had the light review. #129 had one should-fix: the worker Deployment had no readiness probe, so a worker that exits at startup could pass the rollout. Fixed with `minReadySeconds: 10`. The review log has the rows.

**Measurements:**

- **R18 (booking path, PR 1):** 010 R18's data and requests, `KAFKA_BROKERS` unset, local API and Postgres 16. `POST /bookings` p95 3.27 ms (50 requests, target 50 ms; 2.76 ms on `main`). `POST /bookings/{id}/cancel` p95 2.25 ms (50 requests, target 50 ms; 2.08 ms on `main`).
- **R19 (booking to email, PR 3):** CI, real Redpanda v26.3.2, 50 bookings after 5 warm-up bookings: p50 305 ms, p95 494 ms, max 503 ms (target p95 under 2 s). Most of the delay is the relay's 500 ms poll interval.
- **R21 (staging budget, PR 4, Art's run on 2026-12-21):** `verify-staging.sh admin` on the server passed all 7 checks, including `012 R21: memory limits and node usage fit the budget` (limits add up to 2,496 MiB, under 2,560) and `012 R21: booking-events exists with 3 partitions`.
- **R22 (broker down, PR 4, Art's drill on 2026-12-21):** with Redpanda scaled to 0, a booking and its cancellation both succeeded and both `outbox_events` rows had no `published_at`. The broker pod was Ready at 04:08:25 UTC; the `booking_confirmed` and `booking_cancelled` rows in `sent_emails` appeared at 04:08:36.774 and 04:08:36.781, 11 s later (limit 2 minutes), once each.

**What to know:**

- **Dev-container mode and fsync.** `--mode dev-container` turns on `unsafe_bypass_fsync` and write caching. After a hard crash or power loss of the VM (not a clean reboot), messages that Redpanda had acknowledged can be lost, and the relay has already marked their rows published, so those emails would never be sent. R8's "none lost" holds for a broker that is down, not for one that loses acknowledged writes. Accepted for staging; a real deployment would set `redpanda.unsafe_bypass_fsync=false`.
- **No authentication on the broker.** The Kafka listener and Redpanda's admin API (port 9644) accept any pod in the cluster, and the namespace has no NetworkPolicy, so another pod could publish a forged `booking-events` message. Fine for a single-tenant staging node. Spec 017 should add SASL or a NetworkPolicy that lets only the API and the worker reach port 9092.
- **Rollout.** The worker needs `minReadySeconds` because a process with no port has no readiness probe; without it, a startup crash (R16) can race the rollout check.

## 12. Interview notes

"After spec 010, confirming a booking changed the database and nothing else, and I wanted emails and analytics to react without touching the booking code. The trap is the dual write: if you commit the booking and then publish to Kafka, a crash in between loses the event; publish first and a rollback invents one. So the booking transaction also inserts an event row into an outbox table, and it commits or rolls back with the booking. A relay in the API, elected leader with a Postgres advisory lock so a rolling deploy doesn't double-publish, reads unpublished rows in ID order, publishes them to Redpanda keyed by booking ID, and marks them published only after the broker acknowledges. It never remembers a high-water mark, because IDs are handed out in insert order but committed in any order. If the relay dies after publishing and before marking, the events go out twice, so delivery is at least once, and the consumers make it effectively exactly once: each one records the event ID in the same database transaction as its effect, and commits its Kafka offset only after that. I proved it by delivering every event twice and in reverse order and checking that the analytics table still equals a query over the bookings table. And with Redpanda switched off, bookings keep working; the events just wait."

## 13. Further reading

- Chris Richardson, [Pattern: Transactional outbox](https://microservices.io/patterns/data/transactional-outbox.html) and [Pattern: Idempotent consumer](https://microservices.io/patterns/communication-style/idempotent-consumer.html).
- Brandur Leach, [Transactionally staged job drains in Postgres](https://brandur.org/job-drain): why the relay re-reads by state, not by ID.
- Confluent, [Message Delivery Guarantees](https://docs.confluent.io/kafka/design/delivery-semantics.html).
- Apache Kafka, [Introduction](https://kafka.apache.org/documentation/#introduction): topics, partitions, offsets and consumer groups.
- Martin Kleppmann, *Designing Data-Intensive Applications*, chapter 11 ("Stream Processing"), on logs, change capture and idempotence.
- franz-go, [README and examples](https://github.com/twmb/franz-go), including `kfake`.
- PostgreSQL 17 docs, [Advisory Locks](https://www.postgresql.org/docs/17/explicit-locking.html#ADVISORY-LOCKS).

## Changelog

- 2026-12-18: Draft created and opened for review. Email delivery is a fake mailbox in Postgres (Art's choice, 2026-12-18).
- 2026-12-18: Implementing (PR 1). No requirement changed.
- 2026-12-18: Approved (#102 merged after a clean round 2 review). Round 2 nits fixed in the Approved PR: the P3 checklist's user-lookup line, R20 added to PR 2's scope, bounded IDs and amounts in the property table, and `jsonschema.UnmarshalJSON` for the 64-bit maximum.
- 2026-12-18: Review round 1 (#102): the consumer commits only the records it handled (`CommitRecords`), stops a batch on shutdown and always allows rebalancing; the relay unlocks on a fresh context and closes, never pools, a connection that may hold the lock; staging Redpanda flags and security context made explicit; the schema lives in an `api/events` Go package with `go:embed`, is compiled with `AssertFormat()` and `Decode` checks values Postgres would refuse; a missing user is skipped; R19 names hold timing, stay, warm-up drain, test lock and CI readiness wait; R16 states whitespace, port syntax, repeats, the count error and the order with `DATABASE_URL`; cross-references, the `processed_events` cleanup SQL, template details, `Relay` defaults and the worker rollout wait fixed.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
- 2026-12-21: Done. R21 and R22 recorded from Art's staging runs; section 11 filled in.
- 2026-12-26: R16 points to spec 014, which gives the worker more variables. No requirement changed.
- 2026-12-28: Spec 014 PR 5 raises R21's budget for Prometheus, Tempo and Grafana, and R21 points to it. The check keeps its name.
- 2026-12-28: Two fixes. The relay's 5-second timeout (R6 (b)) and a shutdown now also end a publish whose broker went away; it used to block until the broker came back. `Decode` now refuses two values that Postgres can't store (R13), which the consumer would have retried forever.
