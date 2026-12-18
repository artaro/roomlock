# 020: Hotel photos and amenity badges

| | |
| --- | --- |
| Status | Done |
| Depends on | 004, 005, 006 |
| Implementation PRs | [#62](https://github.com/artaro/roomlock/pull/62), [#65](https://github.com/artaro/roomlock/pull/65), [#66](https://github.com/artaro/roomlock/pull/66) |

## 1. Summary

Hotels and room types get real photos, and room types get two perks, "Free cancellation" and "Breakfast included", shown as badges. The photos are self-hosted WebP files in two sizes; the database stores only a photo key, and the API turns it into URLs. Search cards show the perks of the room type behind their "from" price, so the card and the hotel page always agree.

**At a glance**

- **Key decision:** The database stores only a photo key and one Go function builds the URLs, instead of storing full URLs, so moving to a CDN is a one-line change. A search card shows the perks of the room behind its "from" price, not the perks of any room.
- **Result:** 68 WebP files totalling 3.94 MB (limit 5 MB). Search p95 of 21.6 ms and detail p95 of 1.2 ms after the change, and the card and hotel page agree on all 493 seeded hotels.
- **Read first:** section 6, **Search SQL**.

## 2. Why

Spec 005's Harbour design gave every hotel card, the hotel page and every room row a photo slot, and showed perk badges as ideas. The API had no data for either, so 006 shipped a grey placeholder in every slot and no badges. A hotel site where every hotel is a grey box with an icon looks unfinished to anyone opening the staging link, which for a portfolio is the first impression. The perks are also what a guest compares after price: two rooms at the same price are not the same deal if only one can be cancelled.

The item has been in BACKLOG.md's "Not yet scheduled" list since spec 005. Art picked it up on 2026-12-11, before 008 (accounts and auth), which stays paused.

## 3. Concepts

**Responsive images (`srcset` and `sizes`).** A photo that fills a 375 px phone screen and one that sits in a 224 px column on a desktop card need different files. `srcset` lists the files the browser may pick, each with its width (`hotel-07-640.webp 640w, hotel-07-1280.webp 1280w`). `sizes` tells it how wide the image will be drawn (`(min-width: 640px) 224px, 100vw`), before any CSS loads. The browser multiplies that by the screen's pixel density and downloads the smallest file that is big enough. Read: [MDN: responsive images](https://developer.mozilla.org/en-US/docs/Web/HTML/Guides/Responsive_images).

**Layout shift.** An image with no reserved space is drawn at 0 px high, then jumps to full size when it arrives, pushing everything below it down. If the user was about to tap "See rooms", they tap something else. Google measures this as Cumulative Layout Shift (CLS). Spec 005 already fixed each photo slot's size in CSS (an aspect ratio, or a fixed width), so filling it with an image must not change any box on the page. Read: [web.dev: Cumulative Layout Shift](https://web.dev/articles/cls).

**Lazy loading and the LCP image.** `loading="lazy"` makes the browser fetch an image only when it gets near the screen, so a page of 20 cards doesn't download 20 photos up front. The opposite applies to the biggest thing on the first screen, the Largest Contentful Paint (LCP) element: on the hotel page that is the hero photo, so it loads eagerly with `fetchpriority="high"`. Read: [web.dev: browser-level lazy loading](https://web.dev/articles/browser-level-image-lazy-loading).

**Picking a row's value by the minimum of another ("argmin").** Search reports one price per hotel, `MIN(total_price)`. Now it also needs the perks of *the room type that has that price*. `MIN` can't give you another column of the winning row. In Postgres, `(array_agg(perk ORDER BY total_price, base_price, id))[1]` sorts the group's values by the same rule and takes the first; `DISTINCT ON` and window functions are the other ways. The `ORDER BY` must break ties the same way the hotel page sorts its rooms (004 R9), or the two pages could pick different rooms at the same price. Read: [Postgres: aggregate expressions with ORDER BY](https://www.postgresql.org/docs/current/sql-expressions.html#SYNTAX-AGGREGATES).

**Expand-only migrations.** On staging, the migration runs before the new API starts (007), and for a moment the old API runs against the new schema. Adding nullable columns, or columns with a default, is safe for the old code, which simply doesn't read them. Renaming or dropping a column isn't. This spec only adds. Read: [Martin Fowler: parallel change](https://martinfowler.com/bliki/ParallelChange.html).

**Decorative images and `alt=""`.** Screen readers read an image's `alt` text. When the image adds nothing the text next to it doesn't already say, `alt=""` tells them to skip it. Our photos are stock pictures, not the real hotel, so describing them ("a pool at sunset") would be noise at best and misleading at worst; the hotel's name is right next to them. Read: [W3C WAI: decorative images](https://www.w3.org/WAI/tutorials/images/decorative/).

## 4. Scope

**In scope**

- Migration `000002`: a nullable photo key on hotels and room types, and two perk flags on room types.
- About 34 licensed stock photos (24 hotels, 10 rooms) in `web/public/photos/`, in two sizes, with a credits file.
- The seed assigns photos and perks, without changing any existing seeded value.
- API: `photo` on `HotelSummary`, `HotelDetail` and `RoomType`; `freeCancellation` and `breakfastIncluded` on `RoomType` and on `HotelSummary` (for the room type behind `fromPrice`). OpenAPI 0.5.0.
- Web: HotelPhoto shows the image, with the placeholder for `null` and for a failed load; perk badges on room rows and search cards; fixtures, mockups and the `/design` page updated.

**Out of scope**

- Uploading or managing photos, and object storage or a CDN: no admin exists until 016. The key-to-URL rule lives in one Go function, so moving the files later changes one place (noted for 017).
- More than one photo per hotel (a gallery).
- Hotel facilities such as pool, Wi-Fi or parking: not planned. They would be a list on the hotel, not a perk of a room; this spec's badge component would show them unchanged.
- Rate plans (the same room sold with and without breakfast, at two prices): perks belong to the room type here (section 7). Not planned.
- Filtering or sorting by a perk ("free cancellation only"): not planned.
- What "Free cancellation" means for a booking: spec 010, which must honour the flag (section 10).

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE system SHALL add migration `000002` that adds `hotels.photo_key` and `room_types.photo_key` (`TEXT`, nullable, `CHECK (photo_key ~ '^[a-z0-9-]{1,40}$')`), and `room_types.free_cancellation` and `room_types.breakfast_included` (`BOOLEAN NOT NULL DEFAULT false`). It SHALL only add columns, and its down migration SHALL drop exactly these four. |
| R2 | WHEN a hotel's or room type's `photo_key` is not NULL, THE API SHALL return `"photo": {"url": "/photos/<key>-1280.webp", "smallUrl": "/photos/<key>-640.webp"}` for it; WHEN it is NULL, `"photo": null`. Both URLs are paths on the web app's origin. One Go function builds them, for `GET /hotels` (on each `HotelSummary`) and `GET /hotels/{id}` (on the hotel and on each room type). |
| R3 | THE API SHALL return `freeCancellation` and `breakfastIncluded` (booleans, never null) on every room type of `GET /hotels/{id}`, from the room type's columns, with or without dates, and whether or not the room type is available. |
| R4 | THE API SHALL return `freeCancellation` and `breakfastIncluded` on every `HotelSummary` of `GET /hotels`, equal to those of the hotel's **from room type**: of the room types that count for the search (they fit the guests, are free every night of the stay, and are inside `minPrice` and `maxPrice`), the one with the lowest stay total, then the lowest `base_price`, then the lowest `id`. Its stay total is the hotel's `fromPrice`. |
| R5 | For any search without `minPrice` or `maxPrice`, and the same dates and guests, every hotel in the `GET /hotels` results SHALL have the same `photo` as `GET /hotels/{id}`, and the same `freeCancellation` and `breakfastIncluded` as the first room type `GET /hotels/{id}` lists (004 R9's order, which puts that room type first). This extends 004 R10 and its test. |
| R6 | `api/openapi.yaml` SHALL describe the new fields as required, with `photo` as a nullable `Photo` object, and set `info.version` to 0.5.0. The Redocly lint and the P6 contract test SHALL pass, with cases for both a `null` and an object `photo`. |
| R7 | WHEN the database holds the default seed with photos and perks, the 003 R16 search (both pages) SHALL still complete with p95 under 100 ms, and the 004 R14 detail request with p95 under 50 ms, each measured with the same requests, data and environment as those requirements (100 sequential requests, local API and Postgres), after 5 warm-up requests of the same kind that are not counted. |
| R8 | THE seed SHALL give each hotel a photo key from `hotel-01` to `hotel-24`, or NULL for about 1 hotel in 20; each room type the key `room-<kind>-1` or `room-<kind>-2`, where `<kind>` is its name in lower case with spaces as hyphens (`room-family-suite-2`); `free_cancellation` true for about 60% of room types and `breakfast_included` for about 40%. These values SHALL come from a second random stream, so the same flags produce exactly the same hotels, room types and inventory as before this spec, and the same photo keys and perks on every run. |
| R9 | `web/public/photos/` SHALL hold, for every key the seed can write (24 hotel and 10 room keys), a `<key>-1280.webp` of 1280 × 720 px and at most 200 KB and a `<key>-640.webp` of 640 × 360 px and at most 60 KB, and no other image. `web/public/photos/CREDITS.md` SHALL list each key with its source URL, photographer and licence (Unsplash License or Pexels License only). The directory SHALL total at most 5 MB. |
| R10 | WHEN `photo` is an object, HotelPhoto SHALL render an `<img>` with `src` = `url`, `srcset` = `"<smallUrl> 640w, <url> 1280w"`, a `sizes` value matching its slot (section 6), `alt=""`, `width="1280"`, `height="720"` and `object-fit: cover`, filling the slot that 005 sized. WHEN `photo` is `null`, it SHALL render 005's placeholder unchanged. |
| R11 | THE photo slots SHALL NOT move anything when their images load: on the search page and the hotel page, at 375 px and 1280 px wide, every card, room row, heading and button SHALL have the same bounding box with images blocked as with images loaded. |
| R12 | Images in search cards and room rows SHALL load lazily (`loading="lazy"`). The hotel page's hero photo SHALL load eagerly with `fetchpriority="high"`. WHEN the search page is opened at 1280 × 800 px with a device pixel ratio of 1, THE browser SHALL request only `-640.webp` files. |
| R13 | WHEN an image fails to load (for example a 404), THE slot SHALL show the 005 placeholder instead of the browser's broken-image icon, with the same bounding box. |
| R14 | Each room row SHALL show a "Free cancellation" badge when `freeCancellation` is true and a "Breakfast included" badge when `breakfastIncluded` is true, in that order, on the line under the room name next to "Up to N guests", and no badge when false. They SHALL show with or without dates and on sold-out rows (greyed like the rest of the row). "Only N left" stays by the room name, and the price and Reserve button keep the same right edge with or without badges. |
| R15 | Each search card SHALL show the same badges for its `freeCancellation` and `breakfastIncluded`, right-aligned directly above "from ฿x", because they describe that price. The price's right edge SHALL be the same with or without badges. |
| R16 | Perk badges SHALL use the Badge `secondary` variant with a lucide icon (`CircleCheck` for Free cancellation, `Coffee` for Breakfast included) marked `aria-hidden`, so the text alone carries the meaning. No new colour token is added, and text contrast SHALL meet 005 R2 in light and dark. The 006 R23 axe check SHALL pass on states with photos, without photos and with badges. |
| R17 | The mockup fixtures SHALL include a hotel with a photo and one with `photo: null`, room types with each combination of perks, and a sold-out room type with perks; `/design` SHALL show HotelPhoto with a photo, without one, and after a failed load, and the perk badges. The 005 and 006 tests SHALL still pass, changed only where they assert the placeholder or the old field set. |
| R18 | WHEN the pages load with photos, THE browser SHALL still make no request to another origin (006 R24). Photo requests are same-origin `/photos/` paths. |
| R19 | Against the real API and the default seed (006 R27's stack job), a search card's badges SHALL match the badges of the first room row on its hotel page, opened from that card. |

### Edge cases and failure modes

- `photo_key` NULL on a hotel or room type: `photo: null`, placeholder (R2, R10). About 1 hotel in 20 in the seed, so the placeholder stays exercised on staging.
- A key with no file behind it (a typo, or a file deleted later): the API can't know; the browser gets a 404 and R13 shows the placeholder. R9's test stops the seed and the files drifting apart.
- A malformed key such as `../etc/passwd` or `Hotel 1`: refused by R1's `CHECK`, so it can never reach a URL. The API doesn't re-check it.
- A room type with no inventory for the dates: still listed (004 R4), still with its perks (R3).
- A hotel whose cheapest room type is filtered out by `minPrice`: `fromPrice` comes from the cheapest room type inside the range (003 R1), and so do the card's perks (R4). The hotel page shows all room types, so its first one may differ; that is why R5 excludes price filters, as 004 R10 does.
- Two room types with the same stay total: the lower `base_price` wins, then the lower `id`, in both search (R4) and detail (004 R9). The seed has no such tie for its 493 matching hotels (section 6), so the test fixture builds one.
- Both perks false: no badge, and the card's price block is exactly as in 006.
- Slow photos (a slow phone network): the slot shows the `--photo` background until the image arrives, and nothing moves (R11).
- Staging right after the deploy: the migration adds the columns as NULL and false, so staging shows placeholders and no badges until the daily 03:00 (Bangkok) reseed, or until the reseed job is run by hand (section 6, rollout).
- No new request parameter, so P2's input checks don't apply: all new values are output only.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: no new inputs (R2–R4 are outputs). The seed's new values are constrained by R1's `CHECK` and tested by R8 and R9.
- [x] P4: R7 reuses the exact requests of 003 R16 and 004 R14 and states the warm-up (5 requests, not counted); R12 names the viewport and pixel ratio.

### Assumptions

- Stock photos are acceptable for a demo: they illustrate the layout and are never presented as the real hotel (hence `alt=""`, R10).
- 24 hotel photos are enough. With 500 hotels, a page of 20 cards may show the same photo twice; that is acceptable for seed data.
- The repository can carry about 5 MB of images (R9); they rarely change, so history grows little after the first commit.

## 6. Design

**Migration** (`api/migrations/000002_photos_and_perks.up.sql`):

```sql
ALTER TABLE hotels
    ADD COLUMN photo_key TEXT CHECK (photo_key ~ '^[a-z0-9-]{1,40}$');

ALTER TABLE room_types
    ADD COLUMN photo_key          TEXT CHECK (photo_key ~ '^[a-z0-9-]{1,40}$'),
    ADD COLUMN free_cancellation  BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN breakfast_included BOOLEAN NOT NULL DEFAULT false;
```

The down migration drops the four columns. Adding a column with a constant default doesn't rewrite the table in Postgres 11 and later, so it is instant on staging.

**Null handling (P3).**

| Value | Can be missing? | Go | JSON |
| --- | --- | --- | --- |
| `hotels.photo_key`, `room_types.photo_key` | NULL | `*string`, turned into `*Photo` by `photoFor(key *string) *Photo` | `"photo": null`, or the object |
| `room_types.free_cancellation`, `breakfast_included` | no (`NOT NULL`) | `bool` | `true` / `false` |
| Search's from-room perks (R4) | no: a hotel is in the results only if at least one room type matched (inner join), so the array has at least one element | `bool` | `true` / `false` |
| Detail perks without dates | no: they are columns, not availability | `bool` | `true` / `false` (unlike `availability`, never null) |

**Go types** (additions):

```go
// Photo is built only by photoFor, the one place that knows where photos live (R2).
type Photo struct {
    URL      string `json:"url"`      // "/photos/<key>-1280.webp"
    SmallURL string `json:"smallUrl"` // "/photos/<key>-640.webp"
}

func photoFor(key *string) *Photo {
    if key == nil {
        return nil
    }
    return &Photo{URL: "/photos/" + *key + "-1280.webp", SmallURL: "/photos/" + *key + "-640.webp"}
}

// Result (search) gains:      Photo *Photo `json:"photo"`; FreeCancellation, BreakfastIncluded bool
// HotelDetail gains:          Photo *Photo `json:"photo"`
// RoomType gains:             Photo *Photo `json:"photo"`; FreeCancellation, BreakfastIncluded bool
```

**Search SQL** (`searchSQL` in `api/internal/hotel/repository.go`; only `matched` and the final `SELECT` change):

```sql
matched AS (
    SELECT h.id, h.name, h.city, h.stars, h.rating, h.photo_key,
           MIN(s.total_price) AS from_price,
           -- the from room type's perks (R4): same tie-break as 004 R9
           (array_agg(rt.free_cancellation  ORDER BY s.total_price, rt.base_price, rt.id))[1] AS free_cancellation,
           (array_agg(rt.breakfast_included ORDER BY s.total_price, rt.base_price, rt.id))[1] AS breakfast_included
    FROM hotels h
    JOIN room_types rt ON ...      -- unchanged
    JOIN stay s        ON ...      -- unchanged
    WHERE ...                      -- unchanged, so price filters apply before the pick
    GROUP BY h.id                  -- h.photo_key is allowed: h.id is the primary key
),
...
SELECT id, name, city, stars, rating::float8, from_price::text,
       photo_key, free_cancellation, breakfast_included,
       sort_key::text AS cursor_key
```

The text-alias trap from 003 doesn't arise: no new column is cast to text, and none takes part in `ORDER BY` or the cursor.

**Detail SQL.** The hotel query adds `photo_key`; the room-types query adds `rt.photo_key, rt.free_cancellation, rt.breakfast_included` to the CTE and the final `SELECT`. `GROUP BY rt.id` already allows them. Ordering is unchanged.

**Prototype against the seed (P1).** Run on 2026-12-11 with Postgres 16, the default seed (500 hotels, 1,509 room types, 135,810 inventory rows), after adding the R1 columns and filling them with stand-in values (5% of hotels without a photo, 60% free cancellation, 40% breakfast, by id arithmetic rather than the seed's random stream). Stay 2026-12-18 to 2026-12-21 (today + 7, 3 nights), 2 guests, every city, no price filter. The search side is the R4 aggregate; the detail side is 004's room query with `DISTINCT ON (hotel_id)` in 004 R9's order:

```sql
-- s: search's from room type per hotel (R4); d: detail's first room type per hotel (004 R9)
SELECT count(*) AS search_hotels,
       count(*) FILTER (WHERE d.available AND d.stay_total = s.from_price
                          AND d.free_cancellation  = s.free_cancellation
                          AND d.breakfast_included = s.breakfast_included) AS agree,
       count(*) FILTER (WHERE s.free_cancellation)  AS fc_true,
       count(*) FILTER (WHERE s.breakfast_included) AS bf_true
FROM s JOIN d ON d.hotel_id = s.id;
```

```
 search_hotels | agree | fc_true | bf_true
---------------+-------+---------+---------
           493 |   493 |     283 |     192
```

All 493 agree on the price and both perks (R5). A second query counted hotels where two matching room types have the same stay total: **0**. The seed never exercises the tie-break, so `TestSearch_R4_FromRoomTypeTieBreak` builds a tie in its fixture.

Timing, with `EXPLAIN ANALYZE` over 30 runs of the 003 R16 first page (37 matches) before and after the change: median 14.2 ms before and 14.1 ms after, slowest-but-one 18.0 ms and 19.2 ms. The two `array_agg`s sort at most 4 values per hotel, so R7 should hold with the same margin; it is re-measured through the API after PR 2.

**API contract** (changes to `api/openapi.yaml`):

```yaml
info:
  version: 0.5.0
components:
  schemas:
    Photo:
      type: object
      description: "Paths on the web app's origin. A 16:9 WebP in two widths."
      required: [url, smallUrl]
      properties:
        url:      { type: string, pattern: "^/photos/[a-z0-9-]{1,40}-1280\\.webp$" }
        smallUrl: { type: string, pattern: "^/photos/[a-z0-9-]{1,40}-640\\.webp$" }
    HotelSummary:
      required: [id, name, city, stars, rating, fromPrice, photo, freeCancellation, breakfastIncluded]
      properties:
        # existing properties unchanged
        photo:             { oneOf: [{ $ref: "#/components/schemas/Photo" }, { type: "null" }] }
        freeCancellation:  { type: boolean, description: "Of the room type that sets fromPrice" }
        breakfastIncluded: { type: boolean, description: "Of the room type that sets fromPrice" }
    HotelDetail:
      required: [id, name, city, stars, rating, description, lat, lng, photo, roomTypes]
      properties:
        photo: { oneOf: [{ $ref: "#/components/schemas/Photo" }, { type: "null" }] }
    RoomType:
      required: [id, name, capacity, basePrice, photo, freeCancellation, breakfastIncluded, availability]
      properties:
        photo:             { oneOf: [{ $ref: "#/components/schemas/Photo" }, { type: "null" }] }
        freeCancellation:  { type: boolean }
        breakfastIncluded: { type: boolean }
```

**Seed** (`api/cmd/seed`). The current loop draws from `rng` in a fixed order, so one extra draw would shift every hotel after it. The new values come from a second generator, `extra := rand.New(rand.NewPCG(opts.Seed, opts.Seed^0x9E3779B97F4A7C15))`, drawn once per hotel (photo) and once per room type (photo variant, then each perk). `rng` is untouched. `TestSeed_R8_ExistingDataUnchanged` seeds with a fixed `Today` and compares a SHA-256 of the hotel, room-type and inventory rows (old columns only, in id order) with the value recorded from `main` before the change. The keys live in a Go slice `photoKeys`; `TestSeed_R9_EveryKeyHasFiles` reads `../../../web/public/photos/` and checks both directions: every key has both files, and every file belongs to a key.

**Photos.** Sourced by the implementer from Unsplash or Pexels (licences that allow free commercial use without permission), cropped to 16:9, and exported as WebP at quality about 75 in both widths. Hotel photos show exteriors, lobbies and pools; room photos show a bed of the right kind (a family suite has more than one bed). `CREDITS.md` has one table row per key. A web unit test (`node:fs`, no new dependency) reads each file's RIFF/VP8 header for its size and checks R9's dimensions, byte limits, total and credits rows.

**HotelPhoto** (`web/src/components/roomlock/hotel-photo.tsx`) becomes a client component with props `photo: Photo | null`, `sizes: string`, `priority?: boolean` and `className`. The slot `div` keeps its classes and `--photo` background and gains `relative overflow-hidden`: `relative` makes it the box the `<img>` is positioned in, and `overflow-hidden` lets the callers' `rounded-lg` and `rounded-xl` clip the image's corners. The `<img>` is absolutely positioned inside it (`absolute inset-0 size-full object-cover`), so the slot's size never depends on the image (R11).

A failed load (R13) is recorded as `failedUrl`, the URL that failed, and the placeholder shows while `failedUrl === photo.url`. Keying it to the URL means a component that later receives another photo tries again instead of staying on the placeholder. Two paths set it. `onError` catches a failure after hydration. Because `/search` and `/hotels/[id]` render the `<img>` on the server, the browser can finish a 404 before React attaches `onError`, so a `useEffect` also checks the element on mount (`img.complete && img.naturalWidth === 0` means it already failed). R13's e2e test serves a 404 for one photo on a server-rendered page, which covers the second path. It uses a plain `<img>` with one `eslint-disable-next-line @next/next/no-img-element` and a comment saying why (section 7).

| Slot | `sizes` | Loading |
| --- | --- | --- |
| HotelCard | `(min-width: 640px) 224px, calc(100vw - 32px)` | lazy |
| Hotel page hero | `(min-width: 896px) 864px, calc(100vw - 32px)` (the page is `max-w-4xl` with `px-4`) | eager, `fetchpriority="high"` |
| RoomTypeRow | `(min-width: 640px) 96px, calc(100vw - 64px)` | lazy |

At 1280 px and a pixel ratio of 1, a card needs 224 px and a room row 96 px, so the browser picks the 640 file (R12). A phone at 375 px and a ratio of 2 needs 686 px for a card and picks the 1280 file, which is right for a full-width image; the hero at 1280 px needs 864 px and picks the 1280 file too.

**PerkBadges** (`web/src/components/roomlock/perk-badges.tsx`): takes `freeCancellation`, `breakfastIncluded` and `align: "start" | "end"`, and renders nothing when both are false. RoomTypeRow puts it in the "Up to N guests" line (a `flex-wrap` row, R14). A sold-out row is greyed with `text-muted-foreground`, which a Badge's own `text-secondary-foreground` would override, so PerkBadges takes `muted?: boolean` and then uses `text-muted-foreground` on the same `bg-secondary`. That pair already meets 005 R2, because `secondary` equals `muted`. No `opacity-*` is used, since it would fail R16's contrast check; HotelCard puts it inside the right-aligned price block, above "from" (R15). Neither changes the price's column, which is what keeps its right edge fixed.

**Rollout.** The migration (PR 1) only adds columns, so the running API ignores them. The API change (PR 2) is safe for the running web app, which ignores unknown fields. But every merge to `main` runs every CI job (`ci_changes.py --all`), including the web job's check that `web/src/lib/api/schema.ts` matches `api/openapi.yaml` and 005 R10's check of the fixtures against the contract. So PR 2 also regenerates `schema.ts` and adds the new required fields to `web/src/fixtures/` (with no change to what the pages show), and `main` stays green and deployable between PR 2 and PR 3. On staging, the columns are NULL and false until the reseed. To fill them at once: `sudo k3s kubectl -n roomlock-staging create job reseed-now --from=cronjob/reseed`, added to the runbook in PR 1.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] Every requirement about ordering, equality, or consistency between two endpoints was run against seed data, and the query and its result are pasted here (R4, R5: 493 of 493 agree; 0 ties).
- [x] Every column cast to text for output has a new name: no new cast.
- [x] P3: the null-handling table above covers the photo keys, the perks and the search aggregate.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Self-hosted files in `web/public` (chosen) vs hotlinking Unsplash URLs vs object storage (S3, R2, MinIO) | Self-hosted: no third-party request (006 R24 keeps holding), works offline in CI and e2e, no account or bucket | About 5 MB in the repository; no uploads | Self-hosted. Hotlinking breaks 006 R24 and makes tests depend on a CDN; object storage only pays off with uploads, which need the admin of 016 |
| Database stores a key, the API builds URLs (chosen) vs storing full URLs | Key: the URL rule lives in one Go function, and a later CDN changes one line, not every row; the `CHECK` rules out path tricks | The API knows the web app serves `/photos/` | Key |
| `photo` object with two URLs (chosen) vs one `photoUrl` plus a naming rule for the small file | Object: the contract says exactly which files exist; no string surgery in the client | One more schema | Object |
| Plain `<img>` with `srcset` (chosen) vs `next/image` with its optimizer vs `next/image` `unoptimized` | Plain: the files are already sized and compressed, so nothing runs at request time | One lint rule disabled, with a reason | Plain `<img>`. The optimizer needs `sharp` in the arm64 image and spends CPU on a 2-core VM to redo work done once; `unoptimized` emits no `srcset` |
| Perks on `room_types` (chosen) vs a `rate_plans` table vs hotel-level amenities | Columns: two booleans, one migration, enough for the demo | One rate per room type; a real hotel sells the same room with and without breakfast | Columns. A rate plan table would change search, detail, holds and payment; if a later spec needs it, it migrates these columns |
| Card perks of the from room type (chosen) vs "any room type has it" (`bool_or`) | From room type: "from ฿5,202, Free cancellation" is true of the room that costs ฿5,202 | Slightly harder SQL | From room type. `bool_or` would advertise a perk that only the most expensive room has |
| `array_agg(... ORDER BY ...)[1]` (chosen) vs `DISTINCT ON` subquery vs window function | Fits in the existing `GROUP BY`; measured no slower (section 6) | Postgres-specific | `array_agg`, with the tie-break spelled out |
| `alt=""` (chosen) vs descriptive `alt` text | Stock photos aren't the real hotel; the name is next to them | none | `alt=""` |
| Badge `secondary` with an icon (chosen) vs a new "success" green | No new token or contrast pairs; keeps 005's "one loud thing per card" | Perks are quieter than on some travel sites | `secondary`. Blue stays for actions and amber for urgency |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | CI step + integration | Migration up, down and up again in CI; `TestMigration_R1_PhotoKeyCheck` (an insert with `../x` or `Hotel 1` fails, `hotel-07` passes) |
| R2 | Unit + integration | `TestPhotoFor_R2_URLsFromKey`, `TestSearch_R2_Photo`, `TestDetail_R2_Photo` (a hotel and room type with and without a key) |
| R3 | Integration | `TestDetail_R3_RoomTypePerks` (with dates, without dates, and on an unavailable room type) |
| R4 | Integration | `TestSearch_R4_FromRoomTypePerks` (the cheapest room type's perks, not another's), `TestSearch_R4_FromRoomTypeTieBreak` (equal totals: lower `base_price`, then lower `id`), `TestSearch_R4_PerksFollowPriceFilter` |
| R5 | Integration | `TestDetail_R10_AgreesWithSearch` extended to compare `photo` and both perks |
| R6 | CI step + unit | Redocly lint; `TestContract_R6_PhotoNullAndObject` in `contract_test.go` |
| R7 | Measured | As 003 R16 and 004 R14, recorded in section 11 |
| R8 | Integration | `TestSeed_R8_ExistingDataUnchanged`, `TestSeed_R8_PhotosAndPerksDeterministic` (two runs, same values; shares close to 5%, 60% and 40%) |
| R9 | Unit (Go + web) | `TestSeed_R9_EveryKeyHasFiles`, `020 R9: photo files have the right size, weight and credits` |
| R10 | Unit | `020 R10: HotelPhoto renders the image or the placeholder` |
| R11 | e2e | `020 R11: images don't move the layout` (per page and width) |
| R12 | e2e | `020 R12: cards load lazily and the hero eagerly`, `020 R12: desktop search requests only small photos` |
| R13 | e2e | `020 R13: a missing photo shows the placeholder` |
| R14 | e2e | `020 R14: room rows show perks and keep the price edge` |
| R15 | e2e | `020 R15: cards show the from room's perks above the price` |
| R16 | Unit + e2e | `020 R16: perk badges meet contrast in both themes`, `006 R23: no axe violations` (with the new states) |
| R17 | e2e | `020 R17: design page shows photo states and perks`; the 005 and 006 suites pass |
| R18 | e2e | `006 R24: no request leaves the origin` (now with photos) |
| R19 | e2e (stack job) | `020 R19: card perks match the hotel page's first room` |

## 9. Tasks

- [x] PR 1 ([#62](https://github.com/artaro/roomlock/pull/62)): Migration `000002`, the seed's photo keys and perks with the unchanged-data checksum, the photo files and `CREDITS.md`, and the runbook's reseed line (R1, R8, R9).
- [x] PR 2 ([#65](https://github.com/artaro/roomlock/pull/65)): OpenAPI 0.5.0 first, then the search and detail queries, types and handlers, contract and agreement tests (R2–R6). In the same PR, regenerate `web/src/lib/api/schema.ts` and add the new fields to `web/src/fixtures/`, with no UI change, so `main`'s web job stays green (section 6, rollout). Measure and record R7 after it merges (measured in PR 3's summary; section 11 gets it at Done).
- [x] PR 3 ([#66](https://github.com/artaro/roomlock/pull/66)): Web: HotelPhoto with the image, PerkBadges, fixtures, mockups and `/design`, the e2e tests and the stack test (R10–R19). Screenshots of every changed state for Art.

## 10. Risks and open questions

- **"Free cancellation" promises something nothing enforces yet.** Bookings and cancellation arrive in 010. Until then the badge is display only, on a demo with no booking. Spec 010 must read `free_cancellation` when it cancels (refund or not), and its spec should say so.
- **Perks on the room type, not a rate plan.** If 010 or 016 needs two prices for one room (with and without breakfast), these columns move to a `rate_plans` table, and search and detail change with them.
- **Photo licences.** Unsplash and Pexels licences allow this use without attribution, but they can't be checked by CI. `CREDITS.md` keeps the source of each file, so any photo can be swapped if its licence is ever questioned.
- **Repeated photos.** With 24 photos for 500 hotels, one search page can show the same photo twice. More photos would cost repository size; 24 is the trade.
- **Staging shows placeholders for up to a day after PR 1 or 2 deploys**, until the reseed (rollout, section 6).

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in three implementation PRs: [#62](https://github.com/artaro/roomlock/pull/62) (migration `000002`, deterministic second-RNG seed for photos and perks, 34 two-width WebP photo pairs with `CREDITS.md`, and the staging reseed runbook line), [#65](https://github.com/artaro/roomlock/pull/65) (OpenAPI 0.5.0, `photoFor`, search from-room `array_agg` perks, detail photos and perks, contract and agreement tests, plus regenerated `schema.ts` and neutral fixtures), and [#66](https://github.com/artaro/roomlock/pull/66) (`HotelPhoto` with `srcset`/`sizes` and mount/error fallback, `PerkBadges`, updated search cards, hotel page, `/design`, and unit/Playwright/stack e2e tests). All 19 requirements (R1–R19) have passing named tests or recorded measurements, verified by `make check-specs`.

**Measurements:**

- **R7 (API latency after PR 2):** Measured on 2026-12-11 in a dev container with Postgres 16 and the default seed (500 hotels, 135,810 inventory rows, 480 hotels with a photo), local API built from `main` at `1f100b2`. Exact 003 R16 search (`checkIn` 2026-12-18, `checkOut` 2026-12-21; 37 matches, 20 on page 1 and 17 on page 2, `nextCursor: null` on page 2) and 004 R14 detail request (hotel ids 1 to 20, 5 each). Each run: 5 uncounted warm-up requests followed by 100 sequential requests.

| Request | p50 | p95 | max | Target p95 |
| --- | --- | --- | --- | --- |
| Search page 1 | 16.5 ms | 21.6 ms | 26.4 ms | < 100 ms |
| Search page 2 (via `nextCursor`) | 13.7 ms | 18.9 ms | 22.2 ms | < 100 ms |
| Hotel detail | 0.9 ms | 1.2 ms | 2.0 ms | < 50 ms |

  All three met their targets. Search is a few milliseconds slower than 003's 2026-12-05 baseline (p95 15.1 and 17.2 ms) in a different container; hotel detail is unchanged.
- **R9 (self-hosted photo assets):** 34 licensed Pexels photographs (24 hotel exteriors/lobbies/pools, 10 room interiors covering all five seeded room types), 68 WebP files total: 1280 × 720 max 177.4 KB (limit 200 KB), 640 × 360 max 54.2 KB (limit 60 KB), total directory size 3.94 MB (4,131,227 bytes, limit 5 MB).

**What surprised us and lessons:**

- **Rollout coupling caught before code.** Every merge to `main` runs the web job, which checks `web/src/lib/api/schema.ts` and fixtures against `api/openapi.yaml`. Catching that in the full spec review (#57) led PR 2 to regenerate the schema and add neutral fixture fields, keeping `main` green and deployable between PR 2 and PR 3.
- **Image pull latency versus rollout deadlines.** While #62 deployed, GHCR took 4 m 1 s to deliver the 92 MB web image, using up the 4-minute rollout timeout and triggering a rollback. #63 added a `prepull` Job before migrations so rollout deadlines measure container startup rather than registry download speed.
- **Role swap mid-spec.** PR 1 (#62) was implemented by Antigravity before Art swapped roles on 2026-12-11 (#64); PR 2 (#65) and PR 3 (#66) were implemented by Claude and reviewed by `roomlock-reviewer[bot]`. The light review on PR 3 caught a missing no-perk room type in the hotel fixture and untested no-badge and no-dates paths in R14.

## 12. Interview notes

"The design had a photo slot from day one, so adding photos was a data problem, not a layout one. I kept the database to a photo key and built URLs in one function, so moving to a CDN later is one line. The files are pre-sized WebP in two widths, and `srcset` with `sizes` lets the browser pick: a desktop card downloads the 640 px file, a phone the 1280. Each slot's size is fixed in CSS before the image arrives, which a test checks by comparing every box with images blocked and loaded. The interesting part was the badges on the search card. 'From ฿5,202, Free cancellation' has to be true of the room that costs ฿5,202, so search picks that room's perks with an ordered `array_agg`, using the exact tie-break the hotel page sorts by, and a test checks the two pages agree on all 493 hotels in the seed."

## 13. Further reading

- [MDN: responsive images](https://developer.mozilla.org/en-US/docs/Web/HTML/Guides/Responsive_images)
- [web.dev: optimize Cumulative Layout Shift](https://web.dev/articles/optimize-cls)
- [web.dev: optimize Largest Contentful Paint](https://web.dev/articles/optimize-lcp)
- [Postgres: aggregate functions](https://www.postgresql.org/docs/current/functions-aggregate.html)
- [W3C WAI: images tutorial](https://www.w3.org/WAI/tutorials/images/)

## Changelog

- 2026-12-11: Draft created from the "Not yet scheduled" backlog item. The search-to-detail agreement on perks (R5) and the search timing were prototyped against the seed before the requirements were written.
- 2026-12-11: Independent full review (1 blocker, 2 should-fix, 2 nits), all fixed. PR 2 now regenerates the web schema and fixtures, because every merge to `main` runs the web job. HotelPhoto's slot gets `relative overflow-hidden`, and a failed load is caught on mount too (a server-rendered 404 can finish before hydration) and keyed to the URL. R7 states its warm-up. Sold-out rows grey their badges with `muted` rather than opacity.
- 2026-12-11: Approved: Art merged the spec PR (#57).
- 2026-12-11: Implementing. PR 1 (#62) merged. From PR 2 on, Claude writes the code and Antigravity reviews, after Art swapped the roles.
- 2026-12-11: Done. Built in #62, #65 and #66. R7 measured after PR 2 and recorded in section 11.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
