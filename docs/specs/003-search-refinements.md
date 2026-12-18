# 003: Search refinements

| | |
| --- | --- |
| Status | Done |
| Depends on | 002 |
| Implementation PRs | [#15](https://github.com/artaro/roomlock/pull/15) (filters and sort), [#16](https://github.com/artaro/roomlock/pull/16) (pagination) |

## 1. Summary

The search from 002 gets the controls every travel site has: filter by price, stars and guest rating, sort by rating or price, and page through all results instead of stopping at 20. Paging uses an opaque cursor (`nextCursor`), so page 5 costs the same as page 1 and no hotel shows up twice.

**At a glance**

- **Key decision:** Keyset pagination with an opaque cursor instead of `OFFSET`, so every page costs the same and no hotel appears twice. The cursor carries a fingerprint of the search, so it can't be replayed against a different one.
- **Result:** p95 15.1 ms for page 1 and 17.2 ms for page 2 (target under 100 ms). A test walks every page for all 3 sorts and finds each hotel exactly once.
- **Read first:** section 6, **Fingerprint (R10)** and **The query**.

## 2. Why

Spec 002 returns the 20 best-rated hotels and nothing else. A guest with a budget can't find the cheap ones, and anyone who wants hotel number 21 can't see it at all. Filters, sorting and paging are what turn a demo query into a search page that the web app (spec 006) can build on.

They are also where search APIs usually go wrong, in three ways:

- **SQL injection** through the sort option.
- **Duplicates and gaps between pages** when the data changes or ties aren't broken.
- **Slow deep pages**, because of `OFFSET`.

This spec designs all three out.

## 3. Concepts

**Optional filters in one SQL statement.** Each filter is a parameter that may be `NULL`, written as `($6::numeric IS NULL OR price >= $6)`. When the guest didn't set the filter, the condition is always true. The query text never changes, so there is nothing to glue together and nothing to inject. The cost is that Postgres plans one query for every combination of filters, which is fine at our size (section 7 compares the alternative). Read: [Use The Index, Luke: smart logic](https://use-the-index-luke.com/sql/where-clause/obfuscation/smart-logic).

**Safe dynamic ordering.** `ORDER BY` can't take a bind parameter the way `WHERE x = $1` can. That tempts people to paste the user's `sort` value into the SQL string, which is a classic injection hole (`sort=name;DROP TABLE hotels`). The safe ways are an allowlist that maps each allowed value to a fixed piece of SQL, or a `CASE` expression on a bound parameter. We validate `sort` against an enum in Go and use `CASE` in SQL, so user text never becomes SQL text. Read: [OWASP SQL injection prevention, "Escaping and allowlisting"](https://cheatsheetseries.owasp.org/cheatsheets/SQL_Injection_Prevention_Cheat_Sheet.html).

**OFFSET pagination and its two problems.** `LIMIT 20 OFFSET 40` means "build the first 60 rows, then throw 40 away", so page 50 does 50 times the work of page 1. Worse, if a hotel above your position drops out between page 1 and page 2 (someone books its last room), every row shifts up by one. You then miss a hotel, or see one twice. Read: [Use The Index, Luke: paging through results](https://use-the-index-luke.com/no-offset).

**Keyset (cursor) pagination.** Instead of "skip 40 rows", say "give me the rows that come after the last one I saw". If results are ordered by `(sort_key, id)` and the last row on page 1 was `(6969.60, 40)`, page 2 is `WHERE (sort_key, id) > (6969.60, 40)`. Postgres compares the pair like a dictionary compares words: first by `sort_key`, then by `id` on a tie. Because `id` is unique, every row has exactly one position, so no row can be returned twice and no row can be skipped while the data doesn't change. Read: [Postgres row constructor comparison](https://www.postgresql.org/docs/current/functions-comparisons.html#ROW-WISE-COMPARISON).

**One ascending sort key.** Row comparison `(a, b) > (x, y)` works only when both columns sort the same way. "Rating high to low, then id low to high" mixes directions. The trick is to turn every sort into one number that sorts ascending. For price low to high it is `price`; for price high to low it is `-price`; and for rating it is `-rating`, with `-1` for unrated hotels so that they land last. Then every sort is `ORDER BY sort_key, id`, and one keyset condition serves them all.

**Opaque cursors.** The client gets the position as a string such as `eyJ2IjoxLC...`. It is base64url-encoded JSON, which the client should treat as a black box: send it back, never build or parse it. That leaves us free to change what is inside. The cursor also carries a fingerprint of the search, so a cursor from a Bangkok search can't be replayed against a Phuket search. Read: [Stripe API: pagination](https://docs.stripe.com/api/pagination).

**Fetch one extra row.** To know whether there is a next page without counting everything, ask for `limit + 1` rows. If the extra row comes back, there is more: drop it and return a `nextCursor`. If it doesn't, this is the last page and `nextCursor` is `null`.

## 4. Scope

**In scope**

- New optional query parameters on `GET /hotels`: `minPrice`, `maxPrice`, `stars`, `minRating`, `sort`, `limit` and `cursor`
- `meta.nextCursor` in the response
- Validation for every new parameter
- The OpenAPI change (version 0.3.0)

**Out of scope**

- A total result count ("142 hotels found"): it needs a second, full `COUNT` query on every page. The web app can say "more results" instead. Revisit in 006 if the design needs the number.
- Price per night as a filter or display. Prices stay totals for the stay, as in 002.
- Filters on amenities, distance or free cancellation: these need data we don't model. Not planned.
- Sorting by distance or by "popularity": no data for either. Not planned.
- Caching search results: spec 013.
- A new endpoint. Hotel detail is spec 004.

## 5. Requirements

All requirements apply to `GET /hotels`, on top of every requirement in spec 002 (which stay unchanged unless R15 says otherwise).

| ID | Requirement |
| --- | --- |
| R1 | WHEN `minPrice` and/or `maxPrice` is given, THE system SHALL treat a room type as qualifying only if its total stay price is between them (both inclusive), and SHALL set `fromPrice` to the cheapest qualifying room type. A hotel with no room type in range is excluded. |
| R2 | WHEN `stars` is given as a comma-separated list such as `4,5`, THE system SHALL return only hotels whose star rating is in the list. |
| R3 | WHEN `minRating` is given, THE system SHALL return only hotels with `rating >= minRating`. Unrated hotels are excluded. |
| R4 | WHEN several filters are given, THE system SHALL return only hotels that pass all of them (AND), together with the availability rules of 002 R2 and R3. |
| R5 | WHEN `sort` is `price_asc`, THE system SHALL order by `fromPrice` ascending; WHEN `sort` is `price_desc`, by `fromPrice` descending; WHEN `sort` is `rating`, by `rating` descending with unrated hotels last. In every case ties SHALL be broken by `id` ascending. |
| R6 | WHEN `sort` is omitted, THE system SHALL use `rating`, so the default order is the same as 002 R6. |
| R7 | WHEN `limit` is given, THE system SHALL return at most that many hotels; WHEN omitted, at most 20. `meta.count` is the number returned. |
| R8 | WHEN more hotels match after the last one returned, THE system SHALL set `meta.nextCursor` to a non-empty string; otherwise it SHALL set `meta.nextCursor` to `null`. |
| R9 | WHEN a request repeats the same search with `cursor` set to the previous response's `nextCursor`, THE system SHALL return the hotels that come next in the R5 order. Following `nextCursor` until it is `null` SHALL return every matching hotel exactly once, in order, as long as the data does not change between requests. |
| R10 | WHEN a `cursor` is sent with a search that differs from the one that produced it (any of `city`, `checkIn`, `checkOut`, `guests`, `minPrice`, `maxPrice`, `stars`, `minRating` or `sort`), THE system SHALL return 400 on field `cursor`. `limit` may differ between pages. |
| R11 | WHEN `cursor` is not a cursor this API produced, THE system SHALL return 400 on field `cursor` and SHALL NOT query the database. Not produced by this API means any of these: longer than 256 characters; bad base64url; bad JSON; a version other than 1; a missing field; `k` not a finite decimal matching `^-?[0-9]{1,12}(\.[0-9]{1,2})?$` (so `NaN`, `Infinity` and `abc` are rejected); `id` less than 1. |
| R12 | WHEN a new parameter is invalid, THE system SHALL return 400 in the 002 R10 format and SHALL NOT query the database. Invalid means any of these: `minPrice` or `maxPrice` not a non-negative decimal with at most 2 decimal places and at most 10 digits before the point; `minPrice` greater than `maxPrice`; `stars` with an entry that is not an integer from 1 to 5, or more than 5 entries; `minRating` not a decimal from 0 to 10 with at most 1 decimal place; any parameter sent more than once (`stars=4&stars=5`, `limit=10&limit=60`); `stars` with spaces (`4, 5`); `sort` not one of `rating`, `price_asc` or `price_desc`; `limit` not an integer from 1 to 50. |
| R13 | WHEN an optional parameter is present but empty (`stars=`), THE system SHALL treat it as omitted. |
| R14 | THE changes SHALL be described in `api/openapi.yaml`, with `info.version` set to `0.3.0`, and the Redocly lint from 002 R12 SHALL pass. |
| R15 | WHEN a request uses only the parameters of spec 002, THE system SHALL return the same `data` as 002 did. `meta` gains `nextCursor`; nothing else changes. |
| R16 | WHEN the database holds the default seed, the search `city=Bangkok`, `checkIn` 7 days from today, `checkOut` 3 days later, `guests=2`, `minPrice=1000`, `maxPrice=50000`, `stars=3,4,5`, `minRating=6`, `sort=price_asc`, `limit=20` (37 matches on the seed, so 2 pages) SHALL complete with p95 under 100 ms, both for the first page and for the second page reached by sending that response's `nextCursor`, measured over 100 sequential requests each against a local API and Postgres. |

### Edge cases and failure modes

- `minPrice` equal to `maxPrice`: allowed; matches room types whose total is exactly that (R1).
- Price filter and `fromPrice`: a hotel with rooms at 3,000 and 5,000 and `minPrice=4000` is returned with `fromPrice` `"5000.00"`, not `"3000.00"` (R1).
- `stars=5,5`: duplicates are allowed and mean the same as `5` (R2). `stars=4,,5` or `stars=six`: 400 (R12).
- `minRating=0`: excludes unrated hotels and keeps every rated one (R3).
- Several hotels with the same price or rating: ordered by `id`, so the order is stable between requests and pages (R5).
- `limit=50` with only 7 matches: 7 results and `nextCursor: null` (R7, R8).
- Exactly `limit` matches: one page, `nextCursor: null`, because the extra row is not there (R8).
- Changing `limit` between pages: allowed; the next page simply has a different size (R10).
- A hotel is booked out between page 1 and page 2: it disappears from later pages. Hotels already shown don't shift, and no other hotel is skipped or repeated (keyset, R9).
- A hotel's `fromPrice` changes between pages under a price sort: it may be seen twice or not at all, because its position moved. This happens through **normal bookings**, not only price edits: when a guest books out a hotel's cheapest room type, `fromPrice` jumps to its next room type. A booking can also move a hotel into or out of the price filter range. Accepted; section 10 explains why.
- A cursor whose `checkIn` has since moved into the past: rejected by the normal 002 R10 date check, as for any request.
- Edited or forged cursor that still decodes and passes R11: it only moves the starting position within the same public search, so it can't reveal anything (section 10). A cursor whose `k` is not a valid decimal (`abc`, `NaN`) never reaches Postgres (R11).
- `stars=` (empty): the parser returns `nil`, not an empty list, because `'{}'` in SQL would match no hotel at all (R13).
- `cursor` together with different filters: 400, not a silently wrong page (R10).

### Assumptions

- About 50 hotels per city (the default seed), so a city has at most 3 pages of 20 until spec 018 grows the data.
- Clients send the cursor back unchanged (rule of opaque cursors). The web client in 006 is the only planned client.
- The availability query from 002 stays the base; this spec adds conditions and an order to it, not a new data model.

## 6. Design

**Request flow** (unchanged layers from 002): `httpapi/hotels.go` reads the raw query values into a `hotel.RawQuery` struct → `hotel.ParseSearchParams(raw, today)` validates everything, including decoding and checking the cursor, and returns `SearchParams` or a `*ValidationError` → `hotel.Repository.Search` runs the query with `limit + 1` → the handler trims the extra row, builds `nextCursor` from the last returned row, and writes JSON.

**Go types** (`api/internal/hotel`):

```go
type Sort string

const (
    SortRating    Sort = "rating"     // default
    SortPriceAsc  Sort = "price_asc"
    SortPriceDesc Sort = "price_desc"
)

type SearchParams struct {
    City              string
    CheckIn, CheckOut time.Time
    Guests            int
    MinPrice          *string // decimal string, nil = no filter
    MaxPrice          *string
    Stars             []int   // nil = no filter; never an empty non-nil slice (R13)
    MinRating         *string // decimal string, 1 decimal place
    Sort              Sort
    Limit             int     // 1..50, default 20
    After             *Cursor // nil = first page
}

// Cursor is the position after the last row of the previous page.
type Cursor struct {
    Key string // sort_key of the last row, as exact decimal text
    ID  int64  // id of the last row
}

// cursorJSON is what the opaque string decodes to. Pointer fields, so a
// missing field is detected (R11) instead of silently becoming 0 or "".
type cursorJSON struct {
    V      *int    `json:"v"`  // format version, 1
    Key    *string `json:"k"`
    ID     *int64  `json:"id"`
    Search *string `json:"f"`  // fingerprint of the search (R10)
}
```

Prices and ratings stay decimal strings in Go and are cast to `numeric` in SQL, so no float rounding happens on the way (same rule as 002).

**Fingerprint (R10).** The first 12 characters of the hex SHA-256 of a canonical JSON array of the search fields, built **after** validation and defaults, for example `[1,"bangkok","2027-01-10","2027-01-13",2,"4000.00",null,[4,5],"7.5","price_asc"]`. Equivalent searches give the same fingerprint:

- the city is trimmed and lowercased;
- prices are normalized to 2 decimals (`4000` → `"4000.00"`) and `minRating` to 1 (`7` → `"7.0"`);
- stars are sorted with duplicates removed;
- defaults are filled in first, so leaving out `sort` and sending `sort=rating` are the same search;
- an omitted filter is `null`.

A JSON array, rather than joining fields with a separator such as `|`, means a city name containing the separator can't make two different searches look the same. `limit` and `cursor` are not part of it.

**Encoding.** `base64.RawURLEncoding` of the JSON above. URL-safe, so it needs no escaping in a query string. Decoding checks the length (at most 256 characters) before doing anything else, then every field (R11), so a hand-edited cursor can't make Postgres fail with a 500.

**The query** (`api/internal/hotel/repository.go`). The 002 query, with filters in the join, the sort key computed after grouping, and the keyset condition on top:

```sql
WITH stay AS (                                         -- unchanged from 002
    SELECT i.room_type_id,
           SUM(i.price) AS total_price,
           COUNT(*)     AS free_nights
    FROM inventory i
    WHERE i.night >= $2 AND i.night < $3
      AND i.total - i.held - i.booked > 0
    GROUP BY i.room_type_id
),
matched AS (
    SELECT h.id, h.name, h.city, h.stars, h.rating,
           MIN(s.total_price) AS from_price            -- cheapest room in range (R1)
    FROM hotels h
    JOIN room_types rt ON rt.hotel_id = h.id AND rt.capacity >= $4
    JOIN stay s        ON s.room_type_id = rt.id AND s.free_nights = $5
    WHERE lower(h.city) = lower($1)
      AND ($6::numeric    IS NULL OR s.total_price >= $6)   -- minPrice (R1)
      AND ($7::numeric    IS NULL OR s.total_price <= $7)   -- maxPrice (R1)
      AND ($8::smallint[] IS NULL OR h.stars = ANY ($8))    -- stars (R2)
      AND ($9::numeric    IS NULL OR h.rating >= $9)        -- minRating (R3)
    GROUP BY h.id
),
keyed AS (
    SELECT m.*,
           CASE $10                                    -- sort, validated in Go (R5)
               WHEN 'price_asc'  THEN  m.from_price
               WHEN 'price_desc' THEN -m.from_price
               ELSE                   -COALESCE(m.rating, -1)   -- unrated last
           END AS sort_key
    FROM matched m
)
SELECT id, name, city, stars, rating::float8, from_price::text,
       sort_key::text AS cursor_key                    -- NOT named sort_key: see below
FROM keyed
WHERE $11::numeric IS NULL OR (sort_key, id) > ($11, $12)   -- keyset (R9)
ORDER BY sort_key, id
LIMIT $13                                              -- limit + 1 (R8)
```

A trap found while prototyping this query: if the text column in the `SELECT` list is also called `sort_key`, `ORDER BY sort_key` picks the **output** column, which is text, and sorts `-6.0` before `-6.4` as strings. Naming it `cursor_key` keeps the order numeric. A test for R5 catches this, because the seed has ratings like 6.0 and 6.4.

Prototyped against the default seed on 2026-12-05: each variant ran in about 9 to 11 ms, and `EXPLAIN ANALYZE` shows one sort of the matched hotels (about 50 rows) in 27 kB of memory.

**API contract** (changes to `api/openapi.yaml`):

```yaml
info:
  version: 0.3.0
paths:
  /hotels:
    get:
      parameters:
        # ...city, checkIn, checkOut, guests unchanged...
        - { name: minPrice,  in: query, required: false, schema: { type: string, pattern: "^[0-9]{1,10}(\\.[0-9]{1,2})?$" }, description: "Lowest total stay price, THB" }
        - { name: maxPrice,  in: query, required: false, schema: { type: string, pattern: "^[0-9]{1,10}(\\.[0-9]{1,2})?$" }, description: "Highest total stay price, THB" }
        - name: stars
          in: query
          required: false
          description: "Comma-separated star ratings, e.g. 4,5"
          style: form
          explode: false
          schema: { type: array, maxItems: 5, items: { type: integer, minimum: 1, maximum: 5 } }
        - { name: minRating, in: query, required: false, schema: { type: string, pattern: "^(10(\\.0)?|[0-9](\\.[0-9])?)$" }, description: "0 to 10, at most 1 decimal place" }
        - { name: sort,      in: query, required: false, schema: { type: string, enum: [rating, price_asc, price_desc], default: rating } }
        - { name: limit,     in: query, required: false, schema: { type: integer, minimum: 1, maximum: 50, default: 20 } }
        - { name: cursor,    in: query, required: false, schema: { type: string, maxLength: 256 }, description: "meta.nextCursor from the previous page. Opaque." }
      responses:
        "200":
          content:
            application/json:
              schema:
                properties:
                  meta:
                    required: [count, nights, nextCursor]
                    properties:
                      nextCursor: { type: [string, "null"], description: "Pass as cursor to get the next page; null on the last page" }
```

`Error.details.field` gains the new field names. The full file is updated in the implementation PR, and the lint must pass (R14).

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Keyset cursor (chosen) vs `OFFSET` | Keyset: constant cost per page, no duplicates or gaps when rows drop out | Can't jump to "page 7"; cursor logic is more code | Keyset. Infinite scroll and "next" are what travel sites use |
| Opaque base64 cursor vs exposing `afterId` and `afterKey` | Opaque: free to change the format, harder to misuse | Harder to debug by eye | Opaque, with a version field |
| Signing the cursor (HMAC) vs plain encoding | Signing: tampering is detected | Needs a secret and key rotation, for data that is public anyway | Plain, plus the fingerprint check. A forged cursor can only skip ahead in the same public results |
| `($6 IS NULL OR …)` in one statement vs building SQL per filter combination | One statement: simple, no string building, one plan to read | Postgres may pick a generic plan that ignores a selective filter | One statement. At 50 hotels per city the plan doesn't matter; spec 018 revisits with real volume |
| `CASE` sort key vs one query per sort option | `CASE`: one query, one keyset condition | The sort can't use an index | `CASE`. The sort is over about 50 matched hotels in memory; an index wouldn't help after aggregation anyway |
| Price filter on room types (chosen) vs on the hotel's cheapest price | Per room type: "show me rooms in my budget" is what the guest means, and `fromPrice` stays truthful | Slightly harder to explain | Per room type, with an edge case in section 5 |
| `stars=4,5` vs `stars=4&stars=5` | Comma: shorter URLs, the OpenAPI `explode: false` style | Repeated keys are the default of some clients | Comma, declared in OpenAPI so the generated client in 006 does it right |
| Total count in `meta` vs none | Count: "142 hotels" in the UI | A second full aggregate per page, which keyset pagination exists to avoid | None for now (section 4) |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Integration | `TestSearch_R1_PriceRangeFiltersRoomTypes` (a hotel with rooms at two prices; `minPrice` between them returns the dearer one as `fromPrice`; both bounds inclusive) |
| R2 | Integration | `TestSearch_R2_StarsFilter` |
| R3 | Integration | `TestSearch_R3_MinRatingExcludesUnrated` |
| R4 | Integration | `TestSearch_R4_FiltersCombineWithAnd` (each hotel fails exactly one filter, plus one that passes all) |
| R5 | Integration | `TestSearch_R5_SortOrders` (table: three sorts, with tied prices and ratings like 6.0 and 6.4 to catch text ordering) |
| R6 | Unit + integration | `TestParseSearchParams_R6_DefaultSortIsRating`; the 002 R6 test still passes |
| R7 | Unit + integration | `TestParseSearchParams_R7_LimitDefaultAndBounds`, `TestSearch_R7_LimitRespected` |
| R8 | Integration | `TestSearch_R8_NextCursorOnlyWhenMore` (limit+1 rows, exactly limit rows, fewer) |
| R9 | Integration | `TestSearch_R9_WalkingPagesReturnsEachHotelOnce` (for every sort and limits 1, 2, 7 and 50: follow cursors to the end and compare with one unpaginated query) |
| R10 | Unit | `TestParseSearchParams_R10_CursorBoundToSearch` (table: change each bound field in turn; changing `limit` is allowed) |
| R11 | Unit | `TestDecodeCursor_R11_RejectsMalformed` (257 characters, bad base64, bad JSON, version 2, missing field, `k` of `abc`, `NaN` and `Infinity`, `id` 0) and `TestSearchHotels_R11_BadCursorNeverQueries` |
| R12 | Unit (table-driven) | `TestParseSearchParams_R12_Validation` and `TestSearchHotels_R12_BadRequest` (asserts the searcher was not called) |
| R13 | Unit | `TestParseSearchParams_R13_EmptyMeansOmitted` (asserts `Stars == nil`, not an empty slice) |
| R14 | CI step | The Redocly lint from 002, on the updated file |
| R15 | Integration + unit | All 002 tests pass unchanged; `TestSearchHotels_R15_MetaHasNextCursor` |
| R16 | Measured | Same method as 002 R15, recorded in section 11 for page 1 and page 2 |

## 9. Tasks

- [x] PR 1: Filters and sorting. `RawQuery`, validation of the new parameters, the extended query, OpenAPI parameters for filters and sort (R1–R6, R12, R13, R14, R15)
- [x] PR 2: Pagination. `limit`, `Cursor` encode and decode with fingerprint, `limit + 1` and `nextCursor`, keyset condition, OpenAPI `limit`, `cursor` and `meta.nextCursor` (R7–R11, R12, R14)
- [x] After PR 2: measure and record R16 in section 11 (R16)

## 10. Risks and open questions

- **Moving rows under a price sort.** Keyset pagination guarantees no duplicates or gaps only while a row's sort key doesn't change. Under a price sort the key is `fromPrice`, and ordinary bookings change it: when a hotel's cheapest room type sells out, `fromPrice` becomes the next room type's price, and the hotel moves down the list. Once holds exist (spec 009), this will happen during normal traffic, not only after an admin price edit. The effect is a hotel seen twice or missed while paging, never an unbookable hotel shown, because availability is checked on every page. A snapshot cursor that freezes results would fix it, but it needs server-side state per search. Not worth it for a hotel list; re-checked in the Outcome.
- **Forged cursors.** A client can hand-edit a cursor that still decodes, passes R11 and matches the fingerprint. The worst result is starting the same public list at a different position. R11 stops malformed values before they reach Postgres, and the fingerprint stops cross-search reuse, which is the case that would produce confusing pages.
- **Generic plans.** Postgres may switch prepared statements to a generic plan after 5 executions, ignoring which filters are `NULL`. Harmless at seed size; spec 018 measures at larger volume and can split the query per filter combination if needed.
- **Validation is getting long.** `ParseSearchParams` grows from 4 to 11 inputs. The design moves raw values into a `RawQuery` struct so the signature stays readable. If 004 needs the same date checks, extract them then.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

**Shipped** in [#15](https://github.com/artaro/roomlock/pull/15) (filters and sort) and [#16](https://github.com/artaro/roomlock/pull/16) (pagination). Every requirement from R1 to R15 has a test named after it (section 8). Two of them were mutation-checked: deliberately breaking the code made the test fail.

- Making the sort key compare as text (the trap in section 6) fails `TestSearch_R5_SortOrders`.
- Dropping `id` from the keyset condition fails `TestSearch_R9_WalkingPagesReturnsEachHotelOnce`. That test walks every page for all 3 sorts and page sizes 1, 2, 7 and 50 over hotels with tied ratings and prices.

**Measured (R16)** on 2026-12-05 in a dev container with Postgres 16.1 and the default seed (500 hotels, 135,810 inventory rows), using exactly the R16 search. It matched 37 hotels: 20 on page 1 and 17 on page 2, with no overlap and `nextCursor: null` on page 2. Timings are over 100 sequential requests each:

| | p50 | p95 | max |
| --- | --- | --- | --- |
| Page 1 | 12.0 ms | 15.1 ms | 19.8 ms |
| Page 2 (via `nextCursor`) | 12.2 ms | 17.2 ms | 34.1 ms |

Target p95 < 100 ms: **met**. Page 2 costs the same as page 1, which is the point of keyset pagination. As with 002, this is single-client latency; concurrency is spec 018.

**What surprised us**

- The text-alias ordering trap was found while prototyping, before any code existed. Writing it into the spec meant the test for it existed from the first PR.
- The independent reviews caught real problems that reading the spec didn't. The spec review found that a hand-edited cursor (`"k":"abc"`) would have reached Postgres and caused a 500. The code review found that `stars=4&stars=5` would silently be read as `4`.
- The fingerprint had to be built after defaults and normalization. Otherwise `sort` omitted and `sort=rating` would have been "different searches", and a client following the API's own cursor could have been rejected.

**What we would do differently**

- Prototype the SQL before writing the requirements, every time. That habit is what found the ordering trap.

## 12. Interview notes

"Search needed filters, sorting and paging. Two things mattered. First, the sort option is user input, and you can't bind `ORDER BY` as a parameter, so I validate it against an enum and pick the order with a `CASE` on a bound value: user text never becomes SQL. Second, paging. `OFFSET` gets slower with every page and shifts rows when hotels get booked, so I used keyset pagination: every sort becomes one ascending key, ties broken by id, and the next page is `WHERE (sort_key, id) > (last_key, last_id)`. The client gets that position as an opaque cursor with a fingerprint of the search, so it can't be replayed against a different search. The test that proves it walks every page for every sort and checks each hotel appears exactly once."

## 13. Further reading

- [Use The Index, Luke: paging through results (no OFFSET)](https://use-the-index-luke.com/no-offset)
- [Use The Index, Luke: smart logic (optional filters)](https://use-the-index-luke.com/sql/where-clause/obfuscation/smart-logic)
- [Postgres: row constructor comparison](https://www.postgresql.org/docs/current/functions-comparisons.html#ROW-WISE-COMPARISON)
- [OWASP SQL Injection Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/SQL_Injection_Prevention_Cheat_Sheet.html)
- [Stripe API: pagination](https://docs.stripe.com/api/pagination)
- [OpenAPI 3.1: parameter serialization (style and explode)](https://spec.openapis.org/oas/v3.1.0#style-values)

## Changelog

- 2026-12-05: Draft created. Query prototyped against the default seed before writing the design.
- 2026-12-05: Independent review ([comment](https://github.com/artaro/roomlock/pull/13#issuecomment-7435603694)). R11 now validates the cursor's position value and length, so a hand-edited cursor can't cause a 500; the "moving rows" risk corrected (normal bookings move `fromPrice`, not only price edits); R16 states exact parameters; fingerprint is a JSON array after defaults, with `minRating` normalized; `minRating` is a pattern-checked string in OpenAPI; empty `stars` is `nil`; `cursor` has `maxLength: 256`.
- 2026-12-05: Approved (merged in #13). Status set to Implementing.
- 2026-12-05: From the independent review of #15: R12 now names the repeated `stars` key and spaces in the list as invalid, so neither is silently misread.
- 2026-12-05: Done. Pagination shipped in #16; Outcome recorded with R16 measured.
- 2026-12-05: From the independent review of #16: R12 now rejects any repeated parameter, not only `stars`; the section 6 sketch shows the `Cursor` / `cursorJSON` split as built; `Page` refuses to emit a cursor the API would reject.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
