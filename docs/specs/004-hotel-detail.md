# 004: Hotel detail and availability

| | |
| --- | --- |
| Status | Done |
| Depends on | 002, 003 |
| Implementation PRs | [#19](https://github.com/artaro/roomlock/pull/19) |

## 1. Summary

`GET /hotels/{id}` returns one hotel with all its details and the room types that fit the guests. When the request has dates, each room type also says whether it is available for the whole stay, how many rooms are left, and the total price. This is the data behind the hotel page in spec 006 and the "choose a room" step before a hold in spec 009.

**At a glance**

- **Key decision:** Unavailable room types are listed, not hidden: a `LEFT JOIN` keeps them, and rooms left is the minimum over the stay's nights. The availability rule is written twice, in search and in detail, and a test proves the two agree instead of sharing one SQL fragment.
- **Result:** p95 1.2 ms (target under 50 ms). The agreement test compares search and detail over 30 generated hotels, 5 stays and 3 sort orders.
- **Read first:** section 6, **Queries**.

## 2. Why

Search (002, 003) answers "which hotels?" with one number per hotel, the cheapest price. A guest then needs to see the rooms themselves: which room types fit, which are free for these dates, what each costs, and that "only 2 left" nudge. Without this endpoint there is nothing to click on in a search result, and nothing to pick before booking.

It is also the first endpoint that addresses one thing by its id. That raises questions search never had: what if the hotel doesn't exist (404, not 400)? And what if the dates are left out? It is also the first time two endpoints must agree about the same fact. If search says a hotel is available from ฿8,553.60, the hotel page must say the same.

## 3. Concepts

**Resources and path parameters.** REST treats things as resources with addresses. `/hotels` is the collection, and `/hotels/42` is one hotel. The id is part of the path, not the query string, because it says *which* resource. Query parameters (`checkIn`, `guests`) only change *how* we look at it. Read: [MDN, an overview of HTTP: resources and URIs](https://developer.mozilla.org/en-US/docs/Web/HTTP/Basics_of_HTTP/Identifying_resources_on_the_Web).

**400 vs 404.** `400 Bad Request` means "your request is malformed": `/hotels/abc` or `/hotels/-1` can never name a hotel. `404 Not Found` means "the request is fine, but nothing lives there": `/hotels/999999` is a valid id that just doesn't exist. The difference tells a client whether to fix its code (400) or show "hotel not found" (404). Read: [MDN: HTTP response status codes](https://developer.mozilla.org/en-US/docs/Web/HTTP/Status).

**LEFT JOIN and FILTER.** An inner `JOIN` drops room types that have no inventory rows for the dates. That's right for search, but wrong here: the page should still list a room type as "not available" rather than hide it. A `LEFT JOIN` keeps every room type, with NULLs where there is no inventory. `COUNT(...) FILTER (WHERE ...)` then counts only the free nights, in the same pass. Read: [Postgres: aggregate expressions and FILTER](https://www.postgresql.org/docs/current/sql-expressions.html#SYNTAX-AGGREGATES).

**The bottleneck night.** "Rooms left" for a stay isn't the free rooms on the first night. It's the **minimum** over all nights, because you need the same room every night. If a room type has 9 free on Friday and 2 free on Saturday, a Friday-to-Sunday stay has 2 left. That's `MIN(total - held - booked)` over the stay.

**One rule, two endpoints.** Search and detail both answer "is this room type free for the stay?". If they used different logic, a guest could click a search result showing ฿8,553 and land on a page saying "sold out". Both use the same rule, the 002 R2 and R3 predicate (a free room on every night of the half-open range), and a test (R10) checks they agree on real data.

**Sharing validation.** 002 and 003 validate dates and guests inside `ParseSearchParams`. Detail needs the same checks, so this spec extracts them into one function used by both. Then "check-in can't be in the past" is written once and can't drift. Read: [The DRY principle, and when it applies](https://martinfowler.com/ieeeSoftware/repetition.pdf).

## 4. Scope

**In scope**

- `GET /hotels/{id}` with optional `checkIn` and `checkOut` (as a pair), and optional `guests`
- Room types with per-stay availability, rooms left and total price
- 404 for an unknown hotel and 400 for a malformed id
- Extracting the shared date and guests validation, and a shared error writer, out of the search code
- The OpenAPI change (version 0.4.0)

**Out of scope**

- Per-night price breakdown on the page: the total is enough for 006. It can be added to the contract later without breaking it.
- Room photos, amenities and policies: no data for them. Not planned.
- Holding or booking a room: spec 009.
- Caching: spec 013.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | WHEN `GET /hotels/{id}` names an existing hotel, THE system SHALL return 200 with `{"data": Hotel, "meta": {"nights": n}}`, where `Hotel` has `id`, `name`, `city`, `stars`, `rating` (null when unrated), `description`, `lat`, `lng` (null when unknown) and `roomTypes`. |
| R2 | WHEN no hotel has that id, THE system SHALL return 404 `{"error": "not_found"}`. |
| R3 | WHEN `{id}` does not match `^[1-9][0-9]{0,18}$` or is greater than 9223372036854775807, THE system SHALL return 400 on field `id` and SHALL NOT query the database. So `+1` and `007` are rejected, and each hotel has exactly one URL. |
| R4 | WHEN `checkIn` and `checkOut` are given, THE system SHALL give each room type `availability` = `{"available": bool, "roomsLeft": int, "totalPrice": string or null}`. `available` is true only if the room type has a free room on every night from `checkIn` up to but not including `checkOut` (the 002 R2 and R3 rule). `roomsLeft` is the smallest number of free rooms on any night of the stay, or 0 when not available. `totalPrice` is the sum of the nightly prices as a 2-decimal string, or `null` when not available. |
| R5 | WHEN neither `checkIn` nor `checkOut` is given (an empty value such as `checkIn=` counts as not given, as in 003 R13), THE system SHALL set every room type's `availability` to `null` and `meta.nights` to `null`. |
| R6 | WHEN only one of `checkIn` and `checkOut` is given, and it is a valid date, THE system SHALL return 400 on the missing one. Checks run in this order: first each given value's format (R7), then the pair, then the date-range rules. So `?checkIn=abc` alone is a 400 on `checkIn`. |
| R7 | WHEN dates or guests are given, THE system SHALL apply the same rules, with the same fields and messages, as `GET /hotels` does today, through code shared with search. The rules: `checkIn` and `checkOut` real `YYYY-MM-DD` dates; `checkIn` not before today (UTC); `checkOut` after `checkIn`; at most 30 nights; `guests` a whole number from 1 to 10. |
| R8 | THE system SHALL list only room types with `capacity >= guests`, where `guests` defaults to 1. A hotel where none fit SHALL return 200 with `"roomTypes": []`, not 404. |
| R9 | WHEN dates are given, THE system SHALL order room types with available ones first, then by `totalPrice` ascending (unavailable ones have none), then by `basePrice` ascending, then by `id`. WHEN dates are not given, it SHALL order them by `basePrice` ascending, then by `id`. |
| R10 | For any search without `minPrice` or `maxPrice` (price filters change `fromPrice` on purpose, 003 R1), search and detail SHALL agree both ways, for the same dates and guests. **(a)** A hotel in the search results SHALL have at least one available room type in `GET /hotels/{id}`, and the lowest of their `totalPrice` values SHALL equal its `fromPrice`. **(b)** A hotel in that city with an available room type in `GET /hotels/{id}` SHALL appear in the search results, across all pages. Since [spec 013](013-search-caching.md), search may briefly lag Postgres: see its R4 and R8. |
| R11 | WHEN the database query fails, THE system SHALL return 500 `{"error": "internal_error"}` with no internal details, and SHALL log the error. |
| R12 | WHEN `checkIn`, `checkOut` or `guests` is sent more than once, THE system SHALL return 400 on that field (as 003 R12). Other query parameters are ignored. |
| R13 | THE endpoint SHALL be described in `api/openapi.yaml` with `info.version` 0.4.0, `Error.error` SHALL gain `not_found`, and the Redocly lint SHALL pass. |
| R14 | WHEN the database holds the default seed, `GET /hotels/{id}?checkIn=<today+7>&checkOut=<today+10>&guests=2` SHALL complete with p95 under 50 ms, measured over 100 sequential requests cycling through hotel ids 1 to 20 (5 each), against a local API and Postgres. |

### Edge cases and failure modes

- `/hotels/0`, `/hotels/-1`, `/hotels/abc`, `/hotels/1.5`, `/hotels/+1`, `/hotels/007`, `/hotels/9223372036854775808` (one more than int64 allows): 400 on `id` (R3).
- `/hotels/` and `/hotels/42/` with a trailing slash: chi treats them as different routes, so they're a 404 from the router, the same as any unknown path (spec 001 R7). That 404 is the router's plain-text body, not the JSON `not_found` of R2. Making every unknown route answer in JSON is out of scope here (noted for spec 017).
- Past dates, for example on a shared link opened a week later: 400 on `checkIn` (R7), so the page can't show availability. The web app (006) should then reload the hotel without dates rather than show an error.
- A room type with no inventory rows for some night of the stay: listed with `available: false`, `roomsLeft: 0` and `totalPrice: null`. It isn't hidden (R4, LEFT JOIN).
- A room type full on only one night: not available, `roomsLeft` 0 (R4, the bottleneck night).
- A room type full only on the check-out date: available (R4 uses the 002 R3 rule).
- A hotel with no room types at all: 200 with `roomTypes: []` (R8).
- `guests=10` at a hotel whose biggest room sleeps 4: 200 with `roomTypes: []` (R8).
- Dates given and a valid hotel id that doesn't exist: 404, not a validation error (R2). Validation runs first, so bad dates on an unknown hotel are a 400 (R7 before R2).
- Unknown query parameters such as `city` and `sort`: ignored, as in 002, even when repeated (R12).
- `checkIn=` with an empty value: treated as not given (R5).

### Assumptions

- A hotel has at most about 10 room types, so the response needs no pagination.
- `lat` and `lng` may be null in the schema (the columns are nullable), although the seed fills them.

## 6. Design

**Request flow:** chi route `/hotels/{id}` → `httpapi/hotel_detail.go` rejects repeated parameters (R12) and parses `{id}` (R3) → `hotel.ParseDetailParams(raw, today)` validates the optional dates and guests using the shared `parseStay` (R6, R7) → `Repository.Detail(ctx, id, params)` runs two queries → the handler writes JSON or a 404.

**Refactor (no behaviour change for search).**

- `parseStay(checkIn, checkOut string, today time.Time) (Stay, error)` and `parseGuests(raw string) (int, error)` move out of `ParseSearchParams`. `Stay` holds only `CheckIn` and `CheckOut`, because detail accepts `guests` without dates. Search calls both, and its tests stay unchanged and must still pass. Detail calls `parseGuests` always, and calls `parseStay` only when a date is given, after the R6 pair check.
- `writeError(w, status, code, *ValidationError)` in `httpapi/errors.go` replaces the inline `errorBody` writes. Spec 002's risk section predicted this extraction for when a second endpoint arrived.

**Go types:**

```go
type Stay struct {
    CheckIn, CheckOut time.Time
}

type DetailParams struct {
    Stay   *Stay // nil when no dates were given (R5)
    Guests int   // default 1, applies with or without dates (R8)
}

type HotelDetail struct {
    ID          int64      `json:"id"`
    Name        string     `json:"name"`
    City        string     `json:"city"`
    Stars       int        `json:"stars"`
    Rating      *float64   `json:"rating"`
    Description string     `json:"description"`
    Lat         *float64   `json:"lat"`  // null when unknown
    Lng         *float64   `json:"lng"`
    RoomTypes   []RoomType `json:"roomTypes"` // never null (R8)
}

type RoomType struct {
    ID           int64         `json:"id"`
    Name         string        `json:"name"`
    Capacity     int           `json:"capacity"`
    BasePrice    string        `json:"basePrice"`
    Availability *Availability `json:"availability"` // null without dates (R5)
}

type Availability struct {
    Available  bool    `json:"available"`
    RoomsLeft  int     `json:"roomsLeft"`
    TotalPrice *string `json:"totalPrice"`
}

var ErrNotFound = errors.New("hotel not found") // handler maps it to 404 (R2)
```

**Queries** (`api/internal/hotel/detail.go`). First, the hotel (no row → `ErrNotFound`):

```sql
SELECT id, name, city, stars, rating::float8, description, lat, lng
FROM hotels WHERE id = $1
```

Then its room types. Dates are `NULL` when not given: `night >= NULL` matches nothing, so the LEFT JOIN brings no inventory, and `$5` (nights) is 0. Prototyped on the default seed on 2026-12-05: 1.1 ms with dates, 0.6 ms without, and `EXPLAIN ANALYZE` reports 0.13 ms of execution.

```sql
WITH rooms AS (
    SELECT rt.id, rt.name, rt.capacity, rt.base_price,
           -- free nights, counted only where a row exists and has a room (R4)
           COUNT(i.night) FILTER (WHERE i.total - i.held - i.booked > 0) = $5 AS available,
           MIN(i.total - i.held - i.booked) AS min_free,   -- the bottleneck night
           SUM(i.price)                     AS stay_total
    FROM room_types rt
    LEFT JOIN inventory i ON i.room_type_id = rt.id
                         AND i.night >= $2 AND i.night < $3   -- half-open (002 R3)
    WHERE rt.hotel_id = $1 AND rt.capacity >= $4               -- guests (R8)
    GROUP BY rt.id
)
SELECT id, name, capacity, base_price::text AS base_price_text, available,
       CASE WHEN available THEN COALESCE(min_free, 0) ELSE 0 END AS rooms_left,  -- NULL without dates
       CASE WHEN available THEN stay_total::text END   AS total_price
FROM rooms
ORDER BY available DESC,                                          -- R9
         CASE WHEN available THEN stay_total END NULLS LAST,
         base_price, id
```

Without dates every row has `available = (0 = 0)`, which is true, and `stay_total` is NULL, so the order falls through to `base_price, id`. That is exactly R9's no-dates order. `min_free` is NULL as well, and the `COALESCE` keeps it scannable into a Go `int`, which can't hold NULL. Otherwise every request without dates would be a 500. The Go code then sets `Availability` to nil (R5), so that meaningless `true` and 0 never reach the client.

The text column is aliased `base_price_text` on purpose. Written as plain `base_price::text`, it keeps the name `base_price`, and `ORDER BY base_price` then sorts the text, so "500.00" lands after "4000.00". It's the same trap as search's `cursor_key` (003), and `TestDetail_R9_RoomTypeOrder` caught it during implementation.

The prototype also showed why `total_price` must be nulled when unavailable. Before that change, a sold-out Family Suite reported a total of 17,107.20, because `SUM` adds every night in range that has a row, the full nights included.

**API contract** (changes to `api/openapi.yaml`):

```yaml
info:
  version: 0.4.0
paths:
  /hotels/{id}:
    get:
      operationId: getHotel
      summary: One hotel with its room types, and availability when dates are given
      parameters:
        - { name: id,       in: path,  required: true,  schema: { type: integer, format: int64, minimum: 1, maximum: 9223372036854775807 } }
        - { name: checkIn,  in: query, required: false, schema: { type: string, format: date }, description: "With checkOut; both or neither" }
        - { name: checkOut, in: query, required: false, schema: { type: string, format: date }, description: "With checkIn; both or neither" }
        - { name: guests,   in: query, required: false, schema: { type: integer, minimum: 1, maximum: 10, default: 1 } }
      responses:
        "200":
          description: The hotel
          content:
            application/json:
              schema:
                type: object
                required: [data, meta]
                properties:
                  data: { $ref: "#/components/schemas/HotelDetail" }
                  meta:
                    type: object
                    required: [nights]
                    properties:
                      nights: { type: [integer, "null"] }
        "400": { $ref: "#/components/responses/InvalidRequest" }
        "404": { $ref: "#/components/responses/NotFound" }
        "500": { $ref: "#/components/responses/InternalError" }
components:
  schemas:
    HotelDetail:
      type: object
      required: [id, name, city, stars, rating, description, lat, lng, roomTypes]
      properties:
        id:          { type: integer, format: int64 }
        name:        { type: string }
        city:        { type: string }
        stars:       { type: integer, minimum: 1, maximum: 5 }
        rating:      { type: [number, "null"], minimum: 0, maximum: 10 }
        description: { type: string }
        lat:         { type: [number, "null"] }
        lng:         { type: [number, "null"] }
        roomTypes:   { type: array, items: { $ref: "#/components/schemas/RoomType" } }
    RoomType:
      type: object
      required: [id, name, capacity, basePrice, availability]
      properties:
        id:           { type: integer, format: int64 }
        name:         { type: string }
        capacity:     { type: integer, minimum: 1 }
        basePrice:    { type: string, pattern: "^[0-9]+\\.[0-9]{2}$", description: "Typical nightly price, THB" }
        availability:
          type: [object, "null"]
          description: "null when the request has no dates"
          required: [available, roomsLeft, totalPrice]
          properties:
            available:  { type: boolean }
            roomsLeft:  { type: integer, minimum: 0 }
            totalPrice: { type: [string, "null"], pattern: "^[0-9]+\\.[0-9]{2}$", description: "Total for the stay, THB; null when not available" }
    Error:
      properties:
        error: { type: string, enum: [invalid_request, not_found, internal_error] }
        # details.field can now also be "id"
  responses:
    NotFound:
      description: No hotel with this id
      content: { application/json: { schema: { $ref: "#/components/schemas/Error" } } }
```

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Dates optional (chosen) vs required | Optional: the page can be shared and opened without dates, as on real travel sites | Two response shapes (availability null or not) | Optional, as a pair. The null is explicit in the contract |
| List unavailable room types (chosen) vs hide them | Listing: the guest sees "Family Suite: sold out" and can change dates | Slightly bigger response | List them; the UI can grey them out |
| Hide room types that don't fit the guests (chosen) vs list with a flag | Hiding matches search, where only fitting room types count | A guest can't see that a bigger room exists | Hide, for consistency with search. Changing `guests` reveals them |
| Two queries (chosen) vs one query joining hotel and rooms | Two: simple, and "hotel not found" is just "no row" on the first | Two round trips (about 1 ms each locally) | Two. One query would repeat hotel columns per room and make "hotel exists, no rooms fit" harder to tell from "no hotel" |
| Share the availability SQL with search vs prove agreement with a test | Sharing: one place to change | Search aggregates per hotel and filters with an inner join; detail keeps unavailable rows with a left join, so a shared fragment would be awkward | Same rule written twice, plus R10's cross-check test against the seed |
| 404 vs 200 with `data: null` for an unknown hotel | 404 is what HTTP clients, caches and crawlers understand | none | 404 |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Integration + unit | `TestDetail_R1_ReturnsHotelAndRoomTypes`, `TestGetHotel_R1_OK` |
| R2 | Integration + unit | `TestDetail_R2_UnknownIDIsNotFound`, `TestGetHotel_R2_NotFound` |
| R3 | Unit | `TestGetHotel_R3_BadIDNeverQueries` (0, -1, abc, 1.5, +1, 007, 2^63) and the largest valid id, 9223372036854775807, reaching the repository |
| R4 | Integration | `TestDetail_R4_AvailabilityPerRoomType` (free every night; full one night; missing row; full only on check-out; roomsLeft is the minimum) |
| R5 | Integration | `TestDetail_R5_NoDatesMeansNullAvailability` |
| R6 | Unit | `TestParseDetailParams_R6_DatesComeAsAPair` (incl. `checkIn=abc` alone → `checkIn`, and empty values) |
| R7 | Unit | `TestParseDetailParams_R7_SameValidationAsSearch` (the date and guests cases from the search tests cases, run through both parsers, must give the same field and message); the 002 and 003 tests pass unchanged |
| R8 | Integration | `TestDetail_R8_OnlyRoomTypesThatFit` (includes a hotel where none fit) |
| R9 | Integration | `TestDetail_R9_RoomTypeOrder` (with dates, including two unavailable room types ordered by `basePrice`, and without dates) |
| R10 | Integration | `TestDetail_R10_AgreesWithSearch`: builds a fixture in the test (3 cities, about 30 hotels, room types with mixed full, missing and free nights), then for several stays checks (a) every search result against detail and (b) every detail-available hotel against all search pages |
| R11 | Unit | `TestGetHotel_R11_InternalError` |
| R12 | Unit | `TestGetHotel_R12_RepeatedParameter` |
| R13 | CI step | Redocly lint |
| R14 | Measured | As 002 R15, recorded in section 11 |

## 9. Tasks

- [x] PR 1 ([#19](https://github.com/artaro/roomlock/pull/19)): Shared `parseStay` and `writeError` refactor, with no behaviour change, plus the `GET /hotels/{id}` endpoint, queries, tests and OpenAPI 0.4.0 (R1–R13). This fits one PR: the endpoint is small, and the refactor exists for it.
- [x] After PR 1: measure R14 and record the Outcome (R14)

## 10. Risks and open questions

- **Two copies of the availability rule.** If spec 009 changes what "free" means (for example, counting expired holds as free), both queries must change. R10's test would catch a mismatch on the seed data, and spec 009 must list both queries in its design.
- **`description` is plain text.** If it ever holds user-written HTML, the web app must escape it. React does by default. Noted for 006.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

**Shipped** in [#19](https://github.com/artaro/roomlock/pull/19). Every requirement from R1 to R13 has a test named after it (section 8), and R14 was measured. Three were mutation-checked: deliberately breaking the code made the test fail.

- Counting the check-out night (`night <= checkOut`) fails `TestDetail_R4_AvailabilityPerRoomType` and `TestDetail_R10_AgreesWithSearch`.
- Reporting a total for unavailable room types fails `TestDetail_R4_AvailabilityPerRoomType`.
- Sorting `basePrice` as text (below) fails `TestDetail_R9_RoomTypeOrder` and `TestDetail_R8_OnlyRoomTypesThatFit`.

`TestDetail_R10_AgreesWithSearch` builds 30 hotels in 3 cities with a fixed random seed: 0 to 3 room types each, and nights that are free, full or missing. It compares search and detail for 5 stays, 3 sort orders and pages of 4. It checks 50 or more search results each run, and fails if the fixture ever gets too sparse to prove anything.

**Measured (R14)** on 2026-12-05 in a dev container with Postgres 16 and the default seed (500 hotels, 135,810 inventory rows), using exactly the R14 request (`checkIn` 2026-12-12, `checkOut` 2026-12-15, `guests=2`). There were 100 sequential requests over hotel ids 1 to 20, after 5 warm-up requests.

| p50 | p95 | max |
| --- | --- | --- |
| 0.9 ms | 1.2 ms | 1.3 ms |

Target p95 < 50 ms: **met**, by a wide margin. Both queries look up rows by primary key or index for one hotel, so the cost doesn't grow with the number of hotels. As with 002 and 003, this is single-client latency; concurrency is spec 018.

**What surprised us**

- The spec's own SQL had the text-sort trap that 003 warned about. `base_price::text` keeps the column name, so the order was by text. The prototype checked the numbers, not the order, so it missed this even though 120 seeded hotels would have shown room types in the wrong order. The R9 test used prices with different digit counts on purpose, and failed on the first run.
- Sharing the validation was smaller than expected. Detail uses the same date check and range check as search, with the "both or neither" rule between them, so R6's order of checks fell out of the code's shape.

**What we would do differently**

- Whenever a query casts a column to text for output, give it a new name. Make that a checklist item in every SQL design section.

## 12. Interview notes

"The hotel page needed room-level availability, and the subtle parts were all about edge cases. Rooms left for a stay is the minimum over the nights, because the bottleneck night decides. I used a LEFT JOIN so sold-out room types still show up instead of vanishing. I also had to null the total for unavailable rooms; otherwise SUM quietly adds up the nights that do exist. Search and detail both answer 'is this free?', so I wrote a test that runs real searches and checks every result's price against the detail endpoint. If the two ever drift, CI fails before a guest clicks a ฿8,000 hotel and sees 'sold out'. And it's a 404 for an unknown hotel but a 400 for `/hotels/abc`, because one is a missing thing and the other is a broken request."

## 13. Further reading

- [MDN: HTTP response status codes](https://developer.mozilla.org/en-US/docs/Web/HTTP/Status)
- [Postgres: aggregate expressions and FILTER](https://www.postgresql.org/docs/current/sql-expressions.html#SYNTAX-AGGREGATES)
- [Postgres: LEFT JOIN (joined tables)](https://www.postgresql.org/docs/current/queries-table-expressions.html#QUERIES-JOIN)
- [Zalando RESTful API guidelines: use of HTTP status codes](https://opensource.zalando.com/restful-api-guidelines/#http-status-codes-and-errors)

## Changelog

- 2026-12-05: Draft created. Room-type query prototyped against the default seed before writing the design; the prototype found that SUM reports a total for sold-out room types.
- 2026-12-05: Independent review ([comment](https://github.com/artaro/roomlock/pull/18#issuecomment-7436290166)). R10 is limited to searches without price filters and checks both directions. R9 states the `basePrice` tie-break the SQL already used. R7 lists its rules instead of pointing at 002. R6 sets the order of checks. Empty dates count as omitted. R3 is a strict pattern. R12 covers only this endpoint's parameters. R14 gives exact inputs. The SQL `COALESCE`s `rooms_left` so requests without dates don't fail to scan. `guests` is parsed apart from the dates. The OpenAPI `id` has a maximum and `availability` is a nullable object. Depends on 002 and 003.
- 2026-12-05: Implemented in [#19](https://github.com/artaro/roomlock/pull/19). The room-type query now aliases the text column `base_price_text`, because `base_price::text` sorted `basePrice` as text (found by `TestDetail_R9_RoomTypeOrder`). R14 measured and the Outcome written. Status Done.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
- 2026-12-22: R10 points to spec 013 (R4, R8), because a cached search may briefly lag Postgres. No other change.
