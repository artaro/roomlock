# 002: Hotel search v1

| | |
| --- | --- |
| Status | Done |
| Depends on | 001 |
| Implementation PRs | [#6](https://github.com/artaro/roomlock/pull/6) (code written before this spec; updated to match it after approval) |

## 1. Summary

A guest can ask "which hotels in Bangkok have a room for 2 people from the 10th to the 13th?" and get back up to 20 hotels, each with the cheapest total price for the whole stay. A seed command fills the database with 500 realistic fake hotels so there is something to search.

**At a glance**

- **Key decision:** Availability is stored as one row per room type per night, not as date ranges per booking. A room type is free when its count of free nights in the stay equals the number of nights, which also catches missing rows.
- **Result:** p95 14.8 ms for a 3-night search over 500 hotels and 135,810 inventory rows (target under 100 ms).
- **Read first:** section 6, **The query**.

## 2. Why

Search is the front door of a booking site. Every later feature (hotel pages, holds, payment, caching, experiments) starts from a search result. The hard part isn't the HTTP endpoint; it's answering **"is a room free on every night of the stay?"** correctly and quickly. Getting that wrong shows hotels that can't actually be booked, which is the most frustrating bug a travel site can have.

This spec is **retroactive**: PR #6 was written before the project adopted spec-driven development. Per ADR 0003, PR #6 merges only after this spec is approved and the PR is updated to match it (section 9).

## 3. Concepts

**Per-night inventory.** Hotels don't sell "a room"; they sell "a room for a night". So availability is stored as one row per room type per night: `(room_type_id, night, total, held, booked, price)`. A stay from the 10th to the 13th touches 3 rows (the 10th, 11th and 12th). The 13th is the check-out day, which is not a night you sleep there. Prices can differ per night, for example on weekends. Read: spec 001, section 6.

**Half-open date ranges.** The stay is `[checkIn, checkOut)`: it includes check-in and excludes check-out. Writing it as `night >= checkIn AND night < checkOut` avoids the classic off-by-one bug, and two back-to-back stays (10th–13th, then 13th–15th) don't overlap. Read: [Why numbering should start at zero (Dijkstra), on half-open intervals](https://www.cs.utexas.edu/users/EWD/transcriptions/EWD08xx/EWD831.html).

**"Free on every night" with COUNT.** SQL is good at "for each group, count the rows that match". If a 3-night stay needs a room type to be free on all 3 nights, count the free nights per room type and keep those where the count equals 3. That turns a "for all" question into a simple equality. Read: [Postgres aggregate functions](https://www.postgresql.org/docs/current/tutorial-agg.html).

**CTE (common table expression).** `WITH stay AS (...) SELECT ...` names a sub-query so the main query reads like steps: first work out per-room-type availability, then join it to hotels. Read: [Postgres WITH queries](https://www.postgresql.org/docs/current/queries-with.html).

**Layered architecture.** The code has three layers with one job each. The HTTP handler parses the request and writes the response. Validation turns raw strings into a typed, checked `SearchParams`. The repository runs SQL. Each layer depends on the next through a small interface (`HotelSearcher`), so the handler can be tested with a fake and the SQL with a real database. Read: [Hexagonal architecture, briefly](https://alistair.cockburn.us/hexagonal-architecture/).

**Unit vs integration tests.** Unit tests check logic in isolation in milliseconds, such as validation rules and HTTP status codes. Integration tests run real SQL against real Postgres, because the most important logic here *is* the SQL, and a fake database can't prove it. Each integration test runs inside a transaction that is rolled back, so tests never leave data behind. Read: [Martin Fowler, Test Pyramid](https://martinfowler.com/articles/practical-test-pyramid.html).

**Money as decimal strings.** `0.1 + 0.2` is `0.30000000000000004` in floating point. Prices are stored as `NUMERIC(12,2)` in Postgres and returned as strings like `"6534.00"`, so no rounding error can creep in between the database and the screen. Read: [Floating point and money](https://www.moderntreasury.com/journal/floats-dont-work-for-storing-cents).

**Deterministic seed data.** The seed command uses a fixed random seed, so the same command always produces the same 500 hotels. Bugs found with seed data can be reproduced exactly. It inserts inventory with Postgres `COPY`, which is far faster than one `INSERT` per row. Read: [pgx CopyFrom](https://pkg.go.dev/github.com/jackc/pgx/v5#Conn.CopyFrom).

## 4. Scope

**In scope**

- `GET /hotels` with `city`, `checkIn`, `checkOut` and `guests`
- Input validation with field-level errors
- The availability query and cheapest-stay price
- The OpenAPI document `api/openapi.yaml`, starting with this endpoint (rule 7)
- The `cmd/seed` command and `make seed`

**Out of scope**

- Filters, sorting options and pagination: spec 003
- Hotel detail and per-room availability: spec 004
- Caching: spec 013
- Search by map area, free text or "nearby": not planned
- Time zones per hotel: dates are calendar dates, and "today" is the UTC date (see Assumptions)

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | WHEN `GET /hotels` is called with valid `city`, `checkIn`, `checkOut` and `guests`, THE system SHALL return 200 with `{"data": [Hotel...], "meta": {"count": n, "nights": k}}`, where `count` is the number of items in `data` and `nights` is the stay length. |
| R2 | WHEN searching, THE system SHALL include a hotel only if it has at least one room type with `capacity >= guests` that has at least one free room (`total - held - booked > 0`) on **every** night from `checkIn` up to but not including `checkOut`. Since [spec 013](013-search-caching.md), search may briefly lag Postgres: see its R4 and R8. |
| R3 | WHEN a room type is full only on the `checkOut` date, THE system SHALL still treat it as available. |
| R4 | WHEN matching `city`, THE system SHALL compare case-insensitively after trimming surrounding spaces, and SHALL require an exact match: `bangkok` matches `Bangkok`, but `Bang` does not. |
| R5 | WHEN returning a hotel, THE system SHALL set `fromPrice` to the lowest total stay price among its qualifying room types, where a room type's total is the sum of its nightly prices for the stay. It is formatted as a decimal string with 2 decimal places. |
| R6 | WHEN returning results, THE system SHALL order them by `rating` descending with unrated hotels last, then by `id` ascending. |
| R7 | WHEN more than 20 hotels match, THE system SHALL return the first 20 in R6 order. |
| R8 | WHEN no hotel matches, THE system SHALL return 200 with `"data": []` (an empty array, never `null`) and `"count": 0`. |
| R9 | WHEN `guests` is omitted, THE system SHALL treat it as 1. |
| R10 | WHEN input is invalid, THE system SHALL return 400 `{"error": "invalid_request", "details": {"field": <name>, "message": <text>}}` and SHALL NOT query the database. Invalid means any of these: `city` missing, blank, not valid UTF-8 or containing a NUL character; `checkIn` or `checkOut` not a real `YYYY-MM-DD` date; `checkIn` before today (UTC); `checkOut` not after `checkIn`; more than 30 nights; `guests` not an integer or outside 1 to 10. |
| R11 | WHEN the database query fails, THE system SHALL return 500 `{"error": "internal_error"}` with no internal details, and SHALL log the underlying error. |
| R12 | THE endpoint SHALL be described in `api/openapi.yaml` (OpenAPI 3.1), and CI SHALL fail if that file is not valid OpenAPI. |
| R13 | WHEN the seed command runs twice with the same `-seed` and `-reset`, THE database SHALL end up with identical hotels, room types and inventory. With defaults, that is 500 hotels across 10 cities, 2 to 4 room types each, and 90 days of inventory from today. |
| R14 | WHEN the seed command fails partway, THE database SHALL be left unchanged (all-or-nothing). |
| R15 | WHEN the database holds the default seed (500 hotels, about 136,000 inventory rows), a 3-night, 2-guest search for one city SHALL complete with p95 under 100 ms, measured over 100 sequential requests against a local API and Postgres. |

### Edge cases and failure modes

- Impossible dates such as `2027-02-30`: rejected as invalid dates (R10).
- `checkIn` equal to today: allowed, since you can book tonight (R10 forbids only the past).
- Exactly 30 nights: allowed. 31 nights: rejected (R10).
- A room type missing an inventory row for a night (no data rather than zero rooms): treated as not available for that night, because the count of free nights falls short (R2).
- A hotel with several qualifying room types appears once, with the cheapest (R5).
- `guests=2.5` or `guests=two`: 400 on field `guests` (R10).
- Unknown query parameters are ignored, not rejected. That keeps old clients working when spec 003 adds parameters.
- Database down: 500 (R11). `/readyz` already reports it (spec 001).

### Assumptions

- "Today" is the UTC date. A guest in Bangkok just after midnight local time (before 07:00 UTC) can't search for "today" in local terms until UTC catches up. Accepted for v1. Per-hotel time zones are not planned.
- Data volume stays around the seed size (500 hotels) until spec 018 tests larger volumes.
- Prices are in one currency (THB). Multiple currencies are not planned.

## 6. Design

**Request flow:** `httpapi/hotels.go` reads the query string and parses `guests` → `hotel.ParseSearchParams` validates and returns `SearchParams` or a `*ValidationError` → `hotel.Repository.Search` runs the query → the handler writes JSON.

**The query** (`api/internal/hotel/repository.go`):

```sql
WITH stay AS (
    SELECT i.room_type_id,
           SUM(i.price) AS total_price,
           COUNT(*)     AS free_nights
    FROM inventory i
    WHERE i.night >= $2               -- checkIn
      AND i.night <  $3               -- checkOut (half-open, R3)
      AND i.total - i.held - i.booked > 0
    GROUP BY i.room_type_id
)
SELECT h.id, h.name, h.city, h.stars, h.rating::float8,
       MIN(s.total_price)::text AS from_price          -- R5
FROM hotels h
JOIN room_types rt ON rt.hotel_id = h.id AND rt.capacity >= $4   -- guests
JOIN stay s        ON s.room_type_id = rt.id AND s.free_nights = $5  -- nights (R2)
WHERE lower(h.city) = lower($1)                        -- R4
GROUP BY h.id
ORDER BY h.rating DESC NULLS LAST, h.id                -- R6
LIMIT $6                                               -- 20 (R7)
```

**API contract** (to be added as `api/openapi.yaml`):

```yaml
openapi: 3.1.0
info:
  title: Roomlock API
  version: 0.2.0
  license: { name: MIT, identifier: MIT }
servers:
  - { url: "http://localhost:8080", description: Local development }
security: []  # public endpoints; spec 008 adds auth
paths:
  /hotels:
    get:
      operationId: searchHotels
      summary: Hotels with a room free on every night of the stay
      parameters:
        - { name: city,     in: query, required: true,  schema: { type: string, minLength: 1 } }
        - { name: checkIn,  in: query, required: true,  schema: { type: string, format: date } }
        - { name: checkOut, in: query, required: true,  schema: { type: string, format: date } }
        - { name: guests,   in: query, required: false, schema: { type: integer, minimum: 1, maximum: 10, default: 1 } }
      responses:
        "200":
          description: Matching hotels, best rated first, at most 20
          content:
            application/json:
              schema:
                type: object
                required: [data, meta]
                properties:
                  data: { type: array, items: { $ref: "#/components/schemas/HotelSummary" } }
                  meta:
                    type: object
                    required: [count, nights]
                    properties:
                      count:  { type: integer }
                      nights: { type: integer }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "500": { $ref: "#/components/responses/InternalError" }
components:
  schemas:
    HotelSummary:
      type: object
      required: [id, name, city, stars, rating, fromPrice]
      properties:
        id:        { type: integer, format: int64 }
        name:      { type: string }
        city:      { type: string }
        stars:     { type: integer, minimum: 1, maximum: 5 }
        rating:    { type: [number, "null"], minimum: 0, maximum: 10 }
        fromPrice: { type: string, pattern: "^[0-9]+\\.[0-9]{2}$", description: "Total for the stay, THB" }
    Error:
      type: object
      required: [error]
      properties:
        error:   { type: string, enum: [invalid_request, internal_error] }
        details:
          type: object
          properties:
            field:   { type: string }
            message: { type: string }
  responses:
    InvalidRequest:
      description: Invalid input
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
    InternalError:
      description: Unexpected server error
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
```

**Seed** (`api/cmd/seed`): a fixed PCG random seed (default 42). There are 10 cities with a typical nightly base price, 50 hotels each, 2 to 4 room types per hotel from 5 kinds, prices scaled by stars and room kind, a 20% weekend premium, and about 35% of nights partly or fully booked. Everything runs in one transaction (R14), and inventory goes in with `COPY`. The API image ships the `/seed` binary for `make seed`.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Availability as one row per night (chosen) vs date ranges per booking | Per-night: simple counting, precise row locks in 009, per-night prices | More rows: rooms × 365 per year | Per-night. 136k rows is tiny for Postgres |
| `COUNT = nights` vs `NOT EXISTS (a full night)` | COUNT also catches missing rows; one pass | Slightly less obvious to read | COUNT, with a comment in the code |
| Return price as a number vs a decimal string | Number: easier for clients | Float rounding errors | String; the web client formats it |
| `ILIKE '%city%'` vs exact case-insensitive match | Partial matches are friendlier | Ambiguous ("San" matches many cities), can't use the index well | Exact match; a city picker in the UI (006) avoids typos |
| OFFSET pagination now vs later | Complete feature now | Keyset pagination is better and deserves its own design | Fixed limit of 20 now, cursor in 003 |
| Mock the database in tests vs a real Postgres | Mock: faster, no setup | Can't prove the SQL, which is the core logic | Real Postgres in CI, rolled back per test |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Unit (handler with a fake) | `TestSearchHotels_R1_OK` |
| R2 | Integration | `TestSearch_R2_OnlyHotelsFreeEveryNight` (full one night, too small, other city all excluded) |
| R3 | Integration | `TestSearch_R3_CheckOutNightNotRequired` |
| R4 | Integration | `TestSearch_R4_CityCaseInsensitiveExact` (new: also proves a partial name does not match) |
| R5 | Integration | `TestSearch_R5_CheapestRoomTypeTotal` (new: two qualifying room types with different nightly prices) |
| R6 | Integration | `TestSearch_R6_OrderByRatingThenID` (new: includes an unrated hotel) |
| R7 | Integration | `TestSearch_R7_LimitTwenty` (new: 25 matching hotels) |
| R8 | Integration + unit | `TestSearch_R8_EmptyIsArray` (new: JSON has `[]`, not `null`) |
| R9 | Unit | `TestSearchHotels_R9_GuestsDefaultsToOne` (new) |
| R10 | Unit (table-driven) | `TestParseSearchParams_R10_*` (11 existing cases, plus an impossible date) and `TestSearchHotels_R10_BadRequest` (asserts the searcher was not called) |
| R11 | Unit | `TestSearchHotels_R11_InternalError` (new: also checks no error text leaks) |
| R12 | CI step | Lint `api/openapi.yaml` with Redocly CLI (new) |
| R13 | Integration | `TestSeed_R13_Deterministic` (new: run twice with a small size and compare a checksum of all rows) |
| R14 | Integration | `TestSeed_R14_AllOrNothing` (new: force a failure mid-seed and check counts are unchanged) |
| R15 | Measured | Measured on 2026-12-04 in a dev container with Postgres 16 and the default seed: **p50 14 ms, p95 17 ms, max 24 ms over 102 requests** (3 cities, 3 nights, 2 guests). `EXPLAIN ANALYZE` 10.5 ms. Target met with room to spare |

## 9. Tasks

- [x] Code: endpoint, validation, query, seed (PR #6, before this spec) (R1–R11, R13–R14)
- [x] Update PR #6 to match this spec: rename tests with requirement IDs; add the new tests for R4–R9, R11, R13 and R14; add `api/openapi.yaml` with the Redocly lint in CI (R1–R14)
- [x] Record R15 in Outcome after merge (R15)

## 10. Risks and open questions

- The availability CTE scans all inventory rows in the date range before filtering by city. At the seed size this is 10 ms. At 50× the data it may not be. Spec 018 will measure and, if needed, filter by city first or add an index on `inventory (night)`.
- The handler formats validation errors itself. When 003 and 004 add more endpoints, a shared error helper will be worth extracting. Not needed for one endpoint.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

**Shipped** in [PR #6](https://github.com/artaro/roomlock/pull/6) (merged 2026-12-05): `GET /hotels`, the seed command, and `api/openapi.yaml` linted in CI. R1 to R14 each have a test named after them (section 8), all green in CI against real Postgres.

**Measured (R15)**, re-run on merged `main` on 2026-12-05 in a dev container with Postgres 16, the default seed (500 hotels, 1,509 room types, 135,810 inventory rows), 102 sequential requests across 3 cities, 3 nights, 2 guests, warm cache:

| | p50 | p95 | max |
| --- | --- | --- | --- |
| Before approval (2026-12-04) | 14 ms | 17 ms | 24 ms |
| After merge (2026-12-05) | 11.5 ms | 14.8 ms | 30.9 ms |

Target p95 < 100 ms: **met**. One request, not a load test: concurrency is measured in spec 018.

**What surprised us**

- Writing the spec after the code still found gaps. Space trimming, impossible dates like `2027-02-30`, and "empty is `[]`, not `null`" were behaviours nobody had written down, and the handler did return `null` for a nil slice until R8 got its own test.
- The OpenAPI block in the approved spec didn't parse: an unquoted comma in a YAML description. Nobody spots that by reading. The lint did, on its first run, which is the argument for linting contracts in CI.
- Proving "the seed is all-or-nothing" (R14) needed a real failure, not a test-only hook. An oversized price that overflows `NUMERIC(12, 2)` fails mid-seed through the normal code path.

**What we would do differently**

- Write the spec first. Retrofitting meant renaming tests and refactoring the seed (`seedTx`) after the fact so it could be tested inside a rolled-back transaction.

## 12. Interview notes

"Search answers one hard question: is a room free on every night of the stay? I store inventory per room type per night, so the query sums the price and counts free nights per room type over a half-open date range, and keeps room types where the count equals the stay length. That one equality handles full nights and missing data. Money stays a decimal string end to end. The SQL is the core logic, so it's tested against real Postgres in CI, each test inside a rolled-back transaction. With 500 hotels and 136k inventory rows, p95 was 17 ms."

## 13. Further reading

- [Postgres: WITH queries (CTEs)](https://www.postgresql.org/docs/current/queries-with.html)
- [The Practical Test Pyramid](https://martinfowler.com/articles/practical-test-pyramid.html)
- [OpenAPI 3.1 specification](https://spec.openapis.org/oas/v3.1.0)
- [Use The Index, Luke: SQL indexing and tuning](https://use-the-index-luke.com/)

## Changelog

- 2026-12-04: Retroactive draft created from PR #6. Requirements written to match its existing behaviour (space trimming and impossible-date rejection were checked against the code). The OpenAPI contract (R12) was added per rule 7.
- 2026-12-05: Approved (merged in #10). Status set to Implementing. Contract fixes found by the Redocly lint, with no change to any requirement: quoted the `fromPrice` description (the unquoted comma broke the YAML), and added `license`, a local `servers` entry and `security: []` (public endpoints until spec 008).
- 2026-12-05: Done. PR #6 merged; Outcome recorded with R15 re-measured on `main`.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
- 2026-12-22: R2 points to spec 013 (R4, R8), because a cached search may briefly lag Postgres. No other change.
- 2026-12-28: R10 also rejects a `city` that is not valid UTF-8 or contains a NUL character. Postgres refuses both, so they answered 500 instead of 400.
