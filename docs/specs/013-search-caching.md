# 013: Search caching

| | |
| --- | --- |
| Status | Done |
| Depends on | 002, 003, 007, 009, 010, 012 |
| Implementation PRs | [#141](https://github.com/artaro/roomlock/pull/141), [#142](https://github.com/artaro/roomlock/pull/142), [#143](https://github.com/artaro/roomlock/pull/143) |

## 1. Summary

**Goal:** answer repeated hotel searches from Redis instead of Postgres, without showing a guest a room that has just been taken.

**Ships:**

- A repeated search is answered from Redis, with the same body Postgres would give (R1 to R3, R11).
- When a hold, release, expiry or cancellation changes which rooms are free, the next search shows it (R4 to R6).
- Many identical searches at once cost one query (R7).
- With Redis down, slow or not configured, search and booking still work (R8 to R10).
- Redis runs in Docker Compose, in CI and on staging, inside today's memory budget (R12, R13).

**Not in this spec:** caching the hotel page, caching in Next.js or the browser, and hit-rate metrics (section 4).

**At a glance**

- **Key decision:** Every cached page carries its city's version, and a write that changes availability gives the city a new version after it commits. Deleting pages instead lets a slow search store old rooms just after the delete, and outbox events arrive up to half a second late.
- **Result:** a cached search answers in 0.74 ms at p95, an uncached one in 15.47 ms. In a race of 600 writes against 8 readers, no search was wrong. With Redis off on staging, search and holds kept working (section 11).
- **Read first:** 6.2 Versions.

## 2. Why

Many guests search the same city and dates. Each search runs the full availability query, about 12 ms of work, in the database that also takes holds and payments.

A throwaway prototype (4 cores, default seed, Postgres 16, Redis 7.0, the search in 6.6 (a), inside Go without HTTP):

| | p50, 1 client | p95, 1 client | 32 clients for 5 s |
| --- | --- | --- | --- |
| Postgres | 11.8 ms | 14.4 ms | 211 searches/s |
| Redis hit | 0.1 ms | 0.2 ms | 24,084 searches/s |

The hard part is correctness: every hold, expiry and cancellation can make a page wrong.

## 3. Concepts

In [`docs/learn/013-search-caching.md`](../learn/013-search-caching.md): cache-aside, TTLs, the stale-write race, versions and the thundering herd.

## 4. Scope

**In scope**

- `api/internal/searchcache`: a cache in front of `hotel.Repository.Search`, and the version change after writes.
- `internal/hold` and `internal/booking` report the cities a transaction changed.
- `REDIS_ADDR`; Redis in Compose, CI and staging; a runbook drill.
- A pointer to R4 and R8 in 002 (R2) and 004 (R10), because search may now briefly lag Postgres.

**Out of scope**

- `GET /hotels/{id}`: p95 is already 1.2 ms (004), and it shows the live room count.
- Caching in Next.js, a CDN or the browser: a hold can't invalidate them.
- Hit-rate metrics (014) and load tests (018).
- 021's rate-limit buckets in Redis, authentication and high availability: spec 017.

## 5. Requirements

A "cached page" is one stored search result. "City" means the search's trimmed `city` with ASCII letters lowercased.

| ID | Requirement |
| --- | --- |
| R1 | WHEN `GET /hotels` is answered from the cache, THE status and body SHALL be byte for byte what Postgres would give for the same data, including `nextCursor`, `null` photos and ratings, and every following page. |
| R2 | TWO searches SHALL share a cached page exactly when city, `checkIn`, `checkOut`, `guests`, `minPrice`, `maxPrice`, `stars`, `minRating`, `sort`, `limit` and cursor position are all equal after 003's normalization. WHEN the city holds a non-ASCII byte or is longer than 100 bytes, THE search SHALL go to Postgres and never touch Redis. |
| R3 | WHEN Postgres answers a search, THE API SHALL store the result, empty results included, with a TTL of 60 seconds. A failed search SHALL NOT be stored. |
| R4 | WHEN a hold is created, released or expired, or a booking is cancelled, and on at least one night the room type goes from 1 free room to 0 or from 0 to 1 or more, THE API SHALL give the hotel's city a new version after the transaction has ended and before the call returns, even if the client has gone or `COMMIT` returned an error. Unless Redis failed (R8), any search that starts after that call returned SHALL show the change. |
| R5 | R4 SHALL hold even when a search that read Postgres before the commit stores its result later, or is still running when the new search starts. |
| R6 | WHEN a write leaves every night as it was, free or full (a hold that leaves a room, a confirmation, a declined payment, a replayed or refused request), THE city's version SHALL stay the same. |
| R7 | WHEN 200 identical searches with no cached page arrive at one API process at once, THE API SHALL run exactly 1 Postgres query and answer all 200 from it. WHEN the client whose request started the query disconnects, THE others SHALL still get their answer. |
| R8 | WHEN Redis refuses connections, never answers, or returns an error, `GET /hotels`, `/holds` and `/bookings` SHALL return the same statuses and bodies as without a cache, and `GET /readyz` SHALL NOT depend on Redis. Each Redis call SHALL end within 50 ms; a search SHALL make at most 3 and a write at most 1. WHEN a version change is lost, this way or because the process died, search SHALL show the change within 65 seconds of its commit. WHEN Redis is back, THE API SHALL use it again within 5 seconds, without a restart. |
| R9 | WHEN a cached page can't be decoded or has no `rows` array (`null`, `{}`), THE API SHALL treat it as missing and replace it. |
| R10 | `REDIS_ADDR` SHALL be read at startup, after `KAFKA_BROKERS`. Unset or empty: no cache, and one `warn` line `search cache disabled`. Otherwise it SHALL be one `host:port`, checked as 012 R16 checks a broker (whitespace first, then the entry); anything else stops the API with an error naming `REDIS_ADDR`. THE API SHALL start even when Redis is unreachable. It SHALL log one `warn` line when Redis calls start failing and one `info` line when they work again; a call ended by its client leaving is not a failure. |
| R11 | Measured as in section 6.6: (a) a cached search SHALL have p95 under 5 ms; (b) an uncached one p95 under 100 ms (002 R15's limit); (c) a hold that takes the last room and a release that returns it SHALL each have p95 under 25 ms (009 R14's limit). |
| R12 | `docker compose up`, CI's Go tests and CI's stack tests SHALL run with the cache on. |
| R13 | Staging SHALL run one Redis pod with no persistence, 32 MB of `maxmemory` and a 64 MiB memory limit, keeping all limits within 012 R21's 2,560 MiB. WHEN that pod is scaled to 0, a search and a hold on the site SHALL still work. |

### Edge cases and failure modes

- **Order of checks:** validation runs first (002 R10, 003 R12), so a `400` never touches Redis.
- **Repeated, empty and malformed parameters** keep 003's rules. An empty optional parameter equals an omitted one, `stars=5,4,4` equals `4,5`, and `minPrice=4000` equals `4000.00`, so each pair shares a page.
- **City:** 100 bytes is cached, 101 is not. `BANGKOK` and `bangkok` share a page (6.1).
- **Made-up searches:** a script can fill Redis with junk. At 32 MB Redis evicts pages, so real searches miss more often.
- **A version key is missing** (never set, expired, evicted, or Redis restarted): it counts as the empty string, which is safe (6.2).
- **A stale page can't oversell:** the hotel page shows live numbers, and `POST /holds` checks Postgres under a lock (009 R3).
- **Redis is down in a rush:** nothing is grouped; Postgres sees today's load.
- **Reseeding** (nightly on staging), hand-written SQL, and an old API pod in the deploy that turns the cache on don't change versions: right again within 65 seconds.
- **Two API pods in a deploy** group separately, so a herd costs at most 2 queries.

### Assumptions

- Only `CreateHold`, `ReleaseHold`, `ExpireHolds` and `Cancel` change free rooms. Only the seed changes prices or hotels.
- One Redis; a replica could return an old version.

## 6. Design

### 6.1 Reading

`searchcache.Cache` implements the handler's `Hotels` interface; `Detail` passes straight to the repository. Without `REDIS_ADDR`, `cmd/api` passes the repository itself.

| Key | Value | TTL |
| --- | --- | --- |
| `search:city:<city>` | the city's version, a random string | 1 hour, restarted by each change |
| `search:page:v1:<sha256>` | JSON: `version`, the one the page was read under, and `rows`, up to `limit + 1` | 60 seconds |

1. `MGET` the version and the page in one round trip, **before** any query.
2. If the page's version equals the city's version, answer from it.
3. Otherwise enter `singleflight` and read the page once more. If it carries step 1's version, answer from it. If not, run the query and store the result with that version.

The hash covers a JSON array of every field in R2. The cursor's `fingerprint` (003 R10) won't do: it leaves out `limit` and the cursor position, lowercases Unicode, and keeps only 48 bits.

**`v1` is the page's stored shape.** Any change to it, such as a new `hotel.Result` field, raises it, because old and new pods share Redis during a deploy. The city key has none, so both see each other's changes.

**Rows need their sort key.** `hotel.Result.SortKey` is tagged `json:"-"`, so plain JSON would drop it and the next page's cursor would fail. The stored row wraps it:

```go
type row struct {
	hotel.Result
	SortKey string `json:"sortKey"` // Result hides it from the API's JSON
}
```

**Why only ASCII cities.** `lower(city)` in the query depends on the database's locale. Go lowercases `U+212A`, the Kelvin sign, to `k`:

```sql
SELECT lower(U&'BANG\212AO\212A') = 'bangkok' AS c_utf8,
       lower(U&'BANG\212AO\212A' COLLATE "C") = 'bangkok' AS c;
--  c_utf8 | c
--  t      | f
```

With a `C` locale in Postgres, one search with Kelvin signs would store "no hotels" as Bangkok's page. ASCII is safe in both.

**One query for a herd (R7).** `singleflight.Do` with the key `version + "|" + page key`. Without the second read, a search that missed but arrived after the first query finished runs another: 152 of 200 prototype herds did with a 1 ms query, none with it. The query runs on a context detached from the client, with a 5-second limit covering the second read, the query and the store. `Do`, not `DoChan`, so a panic reaches the router's `Recoverer`. Callers share one slice, so they must not modify it.

### 6.2 Versions

**Why not delete the page?** One slow search beats it:

1. A search reads "1 room left" from Postgres and pauses.
2. A hold takes the room, commits, and deletes the cached page.
3. The search wakes up and stores "1 room left" for 60 seconds.

With versions, step 3 stores the page under the old version, so nobody reads it. The reader gets its version before its query and the writer changes it after its commit, so whoever sees the new version sees the new rooms. In the prototype:

```
delete the entry:   a new search after the hold shows 1 hotels (the truth is 0)
change the version: a new search after the hold shows 0 hotels (the truth is 0)
```

It also raced 600 holds and releases of a hotel's only room against 8 constant readers:

```
design                                   | wrong right after | still wrong 10 ms later
this spec                                |   0 of 600        |   0 of about 300
version changed before the commit        | 445 of 600        | 215 of about 300
singleflight's key without the version   |   2 of 600        |   0 of about 300
```

In the last row, a search joined a query older than the hold.

**The version is random (`crypto/rand.Text`), not a counter.** A counter that expired would restart at 1 and could match an old page. A version outlives every page stored before it (1 hour against 65 seconds), so when it expires no old page is left to match the empty version. Eviction uses `volatile-ttl`, which drops the keys closest to expiry first: pages before versions.

### 6.3 Which writes change search

Search shows a room type when `total - held - booked > 0` on every night, but not how many are left, so only a change between 0 and 1 or more matters. On the default seed, taking one room for 898 random 3-night stays:

```
a night went from 1 to 0 | the city's search changed | stays
no                       | no                        | 801
no                       | yes                       |   0
yes                      | no                        |  64
yes                      | yes                       |  33
```

No change was missed. Only 10.1% of the seed's 108,264 bookable 3-night stays have a night with exactly one free room.

`hold.Repository` and `booking.Service` each get one field, `nil` when there is no cache:

```go
// SearchChanged is called with the cities whose search results a transaction
// may have changed, once the transaction has ended.
SearchChanged func(ctx context.Context, cities []string)
```

- **`CreateHold`** already reads each night's free rooms under lock. Any `1` counts, once every night has passed the check: a refused `[1, 0]` stay doesn't (R6).
- **`ReleaseHold` and `Cancel`** add `RETURNING total - held - booked` to the inventory `UPDATE`; any `1` counts. `confirm` shares `moveNights` with `Cancel` but reports nothing (R6).
- **The city**, for these three, comes from its own `SELECT` in the same transaction, only when a night counts, and takes no row lock. A join in the existing `FOR UPDATE` queries would lock hotel rows.
- **`ExpireHolds`** gains one column:

```sql
released AS (
    UPDATE inventory i
    SET held = i.held - l.release_count
    FROM locked_inv l
    WHERE i.room_type_id = l.room_type_id AND i.night = l.night
    RETURNING i.room_type_id,
              i.total - i.held - i.booked = l.release_count AS was_full
)
SELECT (SELECT COUNT(*)::int FROM marked)   AS expired_holds,
       (SELECT COUNT(*)::int FROM released) AS updated_nights,
       ARRAY(SELECT DISTINCT h.city FROM released r
             JOIN room_types rt ON rt.id = r.room_type_id
             JOIN hotels h ON h.id = rt.hotel_id
             WHERE r.was_full) AS changed_cities
```

On the seed: `{}` when a room was still free, `{Bangkok}` for both holds of a full 2-room type, `{}` for an empty sweep.

`COMMIT` runs on a detached context with a 5-second limit, because pgx abandons a cancelled `COMMIT` that Postgres may still finish, and the version would then change first. `SearchChanged` runs after the transaction returns, even with an error: a connection lost during `COMMIT` can hide a success, and an extra version change only costs misses. `Cancel` calls it before the refund, which can take 5 seconds. The call sends one pipeline (`SET key <random> EX 3600` per city) on a detached context.

**Missing values (P3).** `MGET` returns `nil` for a missing key: a missing version becomes `""`, a missing page is a miss. `photo` and `rating` are pointers, so `null` and `0` both survive the JSON round trip. `changed_cities` scans into `[]string` and is never NULL. An empty result is stored and returned as `[]` (002 R8).

### 6.4 When Redis is in trouble

By default, [go-redis](https://github.com/redis/go-redis) `v9.24.1` ignores a context's deadline once connected. Each call with a 50 ms context took:

| Options | Refused | Never answers |
| --- | --- | --- |
| Library defaults | 50 ms | 5,000 ms |
| This spec | under 1 ms | 50 ms |

```go
redis.Options{
	Addr:        addr,
	DialTimeout: opTimeout, ReadTimeout: opTimeout, WriteTimeout: opTimeout, // 50 ms
	ContextTimeoutEnabled: true, // without it, a stalled Redis costs 5 s a call
	MaxRetries:            -1,   // none: Postgres is the retry
	DialerRetries:         1,
	MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
}
```

Every call also gets a 50 ms context. If the `MGET` fails, the search has no version, goes to Postgres and stores nothing. After 200 failed calls, recovery took 1 second. A no-op `redis.SetLogger` stops go-redis printing each failed dial. "Works again" (R10) needs 5 seconds without a failure.

### 6.5 Running it

- **Compose and CI:** image `redis:8.12.2-alpine`, with `redis-server --save "" --appendonly no --maxmemory 32mb --maxmemory-policy volatile-ttl`. In CI's `api` and `stack` jobs it is a service with that `command`.
- **Staging:** `deploy/base/redis.yaml`, a Service and a one-replica Deployment with Compose's flags, running as the image's `redis` user (999:1000) with a read-only root filesystem and no volume. The strategy is `Recreate`: with two pods, a version could be written to one and read from the other. The API gets `REDIS_ADDR=redis:6379`; a deploy doesn't wait for Redis.
- **Memory:** a 20-row page took about 6 KB in Redis 7.0, so 32 MB holds about 5,000. PR 3 filled 8.12.2 past 32 MB on arm64, staging's architecture: at 300 new pages a second of mixed sizes, more than the 211 searches a second in section 2, the container peaked at 38 MiB. A script that changed every page's size twice within a minute, storing up to 3,000 pages a second in between, got past the pod's 64 MiB (74 MiB without a limit). Kubernetes then restarts Redis empty, and R8 covers the gap. Limits before this spec are 2,496 MiB (012 section 11), so Redis's 64 takes them to exactly 2,560, and spec 014 needs a new budget.
- **Contract:** the response doesn't change. `GET /hotels` in `api/openapi.yaml` says results can lag by up to 65 seconds, with a patch version bump and regenerated web types.

### 6.6 Measurements (R11)

Local API, Postgres and Redis; default seed after `ANALYZE`; sequential HTTP requests:

- **(a) Cached:** `GET /hotels?city=Bangkok&checkIn=<today+7>&checkOut=<today+10>&guests=2`; 5 uncounted requests, then 100.
- **(b) Uncached:** Redis emptied, then 100 different searches once each: the seed's 10 cities with `checkIn` from today + 1 to today + 10, 3 nights, `guests=2`. Before that, 5 uncounted searches with `checkIn` today + 20.
- **(c) Writes:** room type 1 on `[today+7, today+10)` set to `total = 1, held = 0, booked = 0`. One signed-in user sends `POST /holds` (2 guests, a fresh key), then `POST /holds/{id}/release`: 5 uncounted pairs, then 50. Every request changes the version.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Version per city (chosen) vs deleting pages | Safe against slow searches | One hotel's change drops its whole city | Version (6.2) |
| Change the version directly after commit (chosen) vs an event through 012's outbox | Visible before the guest's response; no `hold.*` events | A crash or a Redis failure at that moment loses it | Direct. The outbox takes 305 ms at p50 (012 R19), so a guest could hold the last room and still see it |
| TTL only | Simplest | A sold-out room shows for a minute | Only as the safety net |
| Version in Postgres, changed in the transaction | Can't be lost | Holds in one city lock the same row, and hits still query Postgres | Redis |
| Version per city and night | January stays cached when a December night sells out | Up to 30 more keys per search | Per city, until 014's hit rate says otherwise |
| `REDIS_ADDR` (chosen) vs `REDIS_URL` | A check we already have | No password or TLS | `REDIS_ADDR`. As a URL, go-redis silently reads `redis:6379` as `localhost:6379` |

## 8. Test plan

Go tests skip locally without `TEST_REDIS_ADDR` and `TEST_DATABASE_URL`. In CI, `REDIS_REQUIRED=1` makes a missing `TEST_REDIS_ADDR` fail, like 012's `KAFKA_REQUIRED`.

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | HTTP: every page of 3 sorts, twice, with and without the cache; no photo, no rating, rating 0 | `TestSearchCache_R1_SameBodyAsPostgres` | The sort key is lost (page 2 breaks), or a `null` becomes a value |
| R2 | Table: change one field at a time; equal spellings | `TestSearchCache_R2_KeySeparatesSearches` | A field is missing from the key, or equal searches get two pages |
| R2 | Kelvin-sign Bangkok, `Ö`, 101 bytes | `TestSearchCache_R2_OddCitiesBypassRedis` | A non-ASCII city writes or reads any key |
| R3 | TTL of a page, of an empty page, and after a failing query | `TestSearchCache_R3_StoresOnlySuccess` | The TTL is missing or over 60 s, or an error is stored |
| R4 | Search, write, search: the last room held, released, expired and cancelled through the real services | `TestSearchCache_R4_NextSearchShowsTheWrite` | One of the four writes doesn't report its city |
| R4 | Client gone during and right after `COMMIT`; `COMMIT` that succeeds but returns an error | `TestSearchCache_R4_VersionChangesWhateverHappensToTheCall` | `COMMIT` or the version change uses the client's context, or is skipped on an error |
| R4, R5 | 6.2's race of 600 writes and 8 readers, with `-race` | `TestSearchCache_R4_RacingSearches` | The version changes before the commit |
| R4 | The whole API on its own database: a hold and a cancellation | `TestAPI_R4_WritesReachTheCache` | `cmd/api` doesn't connect holds or bookings to the cache |
| R5 | Fake repository paused in 6.2's three steps | `TestSearchCache_R5_SlowSearchCantStoreOldRooms` | Pages are deleted instead of versioned, or the version is read after the query |
| R5 | A search starts after the version changed, while an old query is paused | `TestSearchCache_R5_NewSearchDoesNotJoinOldQuery` | `singleflight`'s key leaves out the version |
| R5 | Search, change the version, search again: 2 queries | `TestSearchCache_R5_OldPageIsNotServed` | Either read accepts a page without comparing its version |
| R6 | Each write in R6, and a refused stay with nights `[1, 0]` | `TestSearchCache_R6_VersionStaysTheSame` | A confirmation, a refusal, or a hold that leaves a room changes the version |
| R7 | 50 herds of 200 goroutines released together, each herd in its own city; a counting fake that answers after 1 ms | `TestSearchCache_R7_HerdRunsOneQuery` | Any herd runs more than 1 query: no `singleflight`, or no second read |
| R7 | The first caller's context is cancelled | `TestSearchCache_R7_FirstClientLeaves` | The others get `context canceled` |
| R8 | HTTP: a closed port, a listener that never answers, a server that returns errors; search, hold, release, booking, `/readyz` | `TestSearchCache_R8_RedisDown` | A status or body changes, or a search takes over 150 ms longer than its query |
| R8 | A lost version change, with the page's TTL read back; then a proxy to Redis closed and reopened | `TestSearchCache_R8_LostChangeAndRecovery` | A page can outlive 60 s, or the client stays broken for over 5 s |
| R8 | One sweep changes two cities and Redis stores one version | `TestSearchCache_R8_OneOfTwoVersionsLost` | The first failure stops the second change, or isn't logged |
| R9 | A page overwritten with `{`, `null` and `{}`, in a city with no version | `TestSearchCache_R9_BrokenPageIsReplaced` | The search fails, answers "no hotels", or the broken page stays |
| R10 | Table: unset, empty, whitespace, no port, port 0 and 65536, two entries, valid | `TestLoad_R10_RedisAddr` | A bad value starts the API, or the error doesn't name `REDIS_ADDR` |
| R10 | 50 searches: Redis down, up, refusing writes; a client leaving during `MGET` | `TestSearchCache_R10_LogsChangesOfState` | One line per request, none, or a `warn` for the client that left |
| R10 | `cmd/api` with no `REDIS_ADDR`, and with an unreachable one | `TestAPI_R10_StartsWithoutRedis` | The API won't start, or the `warn` line is missing |
| R11 | Measured as in 6.6 | PR 2's body and section 11 | A p95 is over its limit |
| R12 | CI: `api` sets `REDIS_REQUIRED=1`; `stack` fails if Redis holds no `search:page:v1:*` key | Existing `006 R27`, `011 R24` and `020 R19` tests | A page breaks with the cache on, or a job ran without it |
| R13 | Admin-mode shell checks | `013 R13: search pages are cached in Redis`, `012 R21: memory limits and node usage fit the budget` | No page is stored after a search on the site, a flag is missing, or limits pass 2,560 MiB |
| R13 | Drill by Art, recorded in section 11 | Runbook "Drill: Redis down" | A search or a hold on the site fails |

**Isolation (P11).** Packages run in parallel against one Redis and one Postgres.

- Each test uses its own random city, so it owns that city's version and pages. No test runs `FLUSHDB`.
- Tests that write inventory commit their own hotel and hold catalog lock `20091` shared, as in 009. Those that call `ExpireHolds` then take `20092`.
- The R8 and R10 tests use their own listeners and proxies, never stopping the shared Redis.
- The 50 ms limit is a field of `Cache`, which R7's tests raise, so a slow CI machine can't turn a herd into fallbacks to Postgres.

## 9. Tasks

- [x] PR 1: `internal/searchcache`, `REDIS_ADDR`, wiring in `cmd/api`, Redis in Compose and CI's `api` job (R1 to R3, R5, R7, R9, R10, and R8 for search; part of R12). Staging has no `REDIS_ADDR` yet, so nothing changes there.
- [x] PR 2: `SearchChanged` in `internal/hold` and `internal/booking`; the race test; Redis in the `stack` job; the OpenAPI sentence; the pointers in 002 and 004; measurements (R4 to R6, R8 for writes and lost changes, R11, rest of R12).
- [x] PR 3: `deploy/base/redis.yaml`, `REDIS_ADDR` on staging, the admin check and the runbook drill (R13).

## 10. Risks and open questions

- **A stalled Redis slows every search** by R8's limits, too little to need a circuit breaker.
- **A new writer of inventory could forget to report its city.** The TTL limits the damage; its spec must add it to R4.
- **No password on Redis.** Any pod in the namespace could change results, as with Redpanda. Spec 017 owns this.
- **Not a risky spec,** like 012: no endpoint, no user data, and no change to what hold and booking code writes.

No [BLOCKING] questions.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules)):

- [x] P1 and P3: claims were run, and missing values are covered (6.1 to 6.3).
- [x] P2 and P4: inputs and the order of checks (section 5); measurements (6.6).
- [x] P9: within the word limits, each fact written once.
- [x] P10 and P11: "Fails when" and isolation (section 8). The implementation PRs break the code once per new test.

## 11. Outcome

Shipped in three PRs on 2026-12-22: [#141](https://github.com/artaro/roomlock/pull/141) (reading through the cache, `REDIS_ADDR`, Redis in Compose and CI's Go tests), [#142](https://github.com/artaro/roomlock/pull/142) (new versions from holds, releases, expiries and cancellations, and the cache in CI's stack job) and [#143](https://github.com/artaro/roomlock/pull/143) (Redis on staging, the admin check and the drill). No requirement changed after approval.

**Measurements**

R11, as in section 6.6 (4 cores, Postgres 16, Redis 7.0; the slower of two runs, from #142):

| | p50 | p95 | Limit (p95) |
| --- | --- | --- | --- |
| (a) Cached search | 0.48 ms | 0.74 ms | 5 ms |
| (b) Uncached search | 10.73 ms | 15.47 ms | 100 ms |
| (c) Hold of the last room | 2.60 ms | 3.11 ms | 25 ms |
| (c) Release that returns it | 2.30 ms | 3.82 ms | 25 ms |

- **R4, R5 (race, #142):** 600 writes against 8 constant readers gave 0 wrong searches. With the version changed before the commit, 213 of 600 were wrong.
- **R13 (staging, Art's run on 2026-12-23):** `verify-staging.sh admin` passed all 8 checks, including `013 R13: search pages are cached in Redis` and `012 R21: memory limits and node usage fit the budget`.
- **R13 (Redis down, Art's drill on 2026-12-23):** with Redis scaled to 0, the search results and the checkout page after Reserve both appeared. The API logged one `search cache failing` line, at 01:55:21 UTC. With Redis back, all 8 checks passed again.
- **Memory (#143):** Redis 8.12.2 peaked at 38 MiB under a load heavier than Postgres could feed it (section 6.5).

**What surprised us**

- **A client that leaves can hide a commit.** pgx stops waiting for `COMMIT` when the request is cancelled, while Postgres may still finish it. The version then changed before the commit was visible, which is the race in 6.2 again. All four writers now wait for `COMMIT` on their own 5-second limit (`db.InTx`, rule P13).
- **Redis can fail by halves.** A Redis that answers reads and refuses writes made the log switch between "failing" and "works again" on every search. "Works again" now needs 5 seconds without a failure (rule P12).
- **`maxmemory` doesn't cap the process.** With 32 MB of `maxmemory`, a script that changes every page's size pushed the container past 64 MiB. That only empties the cache, so the flags stay; #143 has the measured fix if a restart ever shows up.

**Reviews ([ADR 0008](../adr/0008-two-reviews-at-most.md))**

| | PRs | Reviews per PR | Blockers | Should-fix | Third reviews |
| --- | --- | --- | --- | --- | --- |
| 012's code PRs | 4 | 1, 1, 1, 1 | 0 | 7 | none |
| 013's code PRs | 3 | 2, 2, 1 | 0 | 2 | none |

The two extra reviews checked fixes, which 012's PRs didn't get, and both were clean. Three PRs are too few to call it a trend. The comparison of spec PRs waits for the next spec.

**What we would do differently:** ask the P12 and P13 questions while writing the spec. Both bugs were in its design, and three spec reviews missed them. For spec 014: Redis took staging's memory limits to exactly 2,560 MiB, so any new pod needs a new budget first.

## 12. Interview notes

In [`docs/learn/013-search-caching.md`](../learn/013-search-caching.md), written when the spec is Done.

## 13. Further reading

In [`docs/learn/013-search-caching.md`](../learn/013-search-caching.md).

## Changelog

- 2026-12-22: Draft created, with a throwaway prototype for the numbers in sections 2 and 6.
- 2026-12-22: After review (#136): a second read inside `singleflight` makes R7's one query exact; a refused hold never changes the version; a page without `rows` counts as missing; 6.3 says where the city comes from and that `Cancel` reports before the refund.
- 2026-12-22: After the second review (#136): the second read compares versions; `v1` is in the page key only; CI fails without `TEST_REDIS_ADDR`.
- 2026-12-22: Status Approved after a clean third review (#136).
- 2026-12-22: Implementing (PR 1). No requirement changed; after review (#141), 6.4 says when R10's "work again" line is logged.
- 2026-12-22: PR 2. No requirement changed. Section 8 gains two tests: `cmd/api` connects both writers to the cache (R4), and a sweep whose second city loses its version (R8, rule P12). After review (#142), 6.3 says that `COMMIT` no longer stops with the client.
- 2026-12-22: PR 3. No requirement changed; 6.5 records Redis's measured peak.
- 2026-12-23: Done. Section 11 and the interview notes are filled in.
