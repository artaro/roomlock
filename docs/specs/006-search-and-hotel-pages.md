# 006: Search and hotel pages

| | |
| --- | --- |
| Status | Done |
| Depends on | 003 (search API), 004 (hotel API), 005 (Harbour components and mockups) |
| Implementation PRs | #27 (spec), #28, #30, #31, #32 |

## 1. Summary

Roomlock gets its first real pages: a home page with the search form, a search results page at `/search`, and a hotel page at `/hotels/{id}`. They are built from spec 005's Harbour components and look like its mockups, but the data now comes from the Go API through a **typed client generated from `api/openapi.yaml`**. The search, the filters and the sort live in the URL, so a search can be shared, bookmarked and reloaded. Every state the mockups designed (loading, empty, error, no dates, no rooms that fit, not found) is now reached by real requests, and a CI job runs the pages against the real API and database.

**At a glance**

- **Key decision:** Pages call the Go API from the Next.js server instead of the browser, through a client generated from `api/openapi.yaml`, and the whole search lives in the URL. CI fails when the generated types fall behind the contract.
- **Result:** p95 32 ms for `/search` and 16 ms for `/hotels/1` (limit 300 ms). First Load JS of 148 to 167 kB, under the 170 kB budget.
- **Read first:** section 6, **The client (R2, R3)** and **Search page flow**.

## 2. Why

Until now Roomlock is an API and a set of design pages. A recruiter who opens the site can't search for a hotel. This spec is the moment it becomes a product someone can use: type "Bangkok", pick dates, filter, open a hotel and see which rooms are left.

It is also where the frontend and backend meet, which is where bugs like to hide:

- **The contract can drift.** If the API renames a field and the web code still reads the old name, TypeScript won't notice with hand-written types. Generating the types from the OpenAPI file, and failing CI when the generated file is stale, turns that drift into a compile error.
- **Network failure is normal.** The API can be slow, down, or answer 400 to a hand-edited URL. Each of those needs a designed answer, not a blank page or a stack trace.
- **Dates cross time zones.** A day picked in Bangkok must reach the API as the same calendar day. One `toISOString()` in the wrong place shifts every stay by a day for half the world.

## 3. Concepts

**OpenAPI and code generation.** `api/openapi.yaml` is the written contract of the API: every path, parameter and response shape. A generator reads it and writes TypeScript types, so `hotel.fromPrice` is known to be a `string` and `hotel.ratting` is a compile error. The generated file is committed, and CI regenerates it and fails if anything changed, so a contract change can't land without the web code being updated in the same PR. Here `openapi-typescript` generates the types only, and `openapi-fetch` (about 6 kB) is a thin `fetch` wrapper that uses them to type each request's path, query and response. Read: [openapi-typescript docs](https://openapi-ts.dev/introduction).

**Server components and client components.** In the Next.js App Router, a component runs on the server by default. It can `await` data, and none of its code is sent to the browser. A component marked `"use client"` is also rendered on the server first, then "hydrated" in the browser so it can respond to clicks; its code is in the page's JavaScript. So the rule of thumb is: fetch data in server components, and use client components only for the interactive parts (the date picker, the filters). Here every API call happens on the Next server, so the browser never talks to the Go API, the API needs no CORS setup, and its address never reaches the browser. Read: [Next.js: server and client components](https://nextjs.org/docs/app/getting-started/server-and-client-components).

**The URL as state.** Where a search lives decides what users can do with it. In React state, it is lost on reload and can't be shared. In the URL (`/search?city=Bangkok&checkIn=…&stars=4,5`), the back button, bookmarks, sharing and server rendering all work for free, because the server can render the page from the URL alone. So the form and filters don't fetch anything: they change the URL, and the page renders whatever the URL says. Read: [Next.js: useSearchParams and URL state](https://nextjs.org/docs/app/api-reference/functions/use-search-params).

**Streaming with Suspense.** A server-rendered page normally waits for its slowest data before sending anything. With `<Suspense fallback={…}>`, Next sends the page's frame at once (header, search form, a skeleton where results will go) and streams the results into it when the API answers. A `key` on the Suspense boundary that changes with the search makes the skeleton show again for each new search. The trade-off: once streaming has started, the HTTP status is already sent as 200, so a "not found" found later can't become a 404 (see section 7). Read: [Next.js: loading UI and streaming](https://nextjs.org/docs/app/api-reference/file-conventions/loading).

**Error boundaries and expected errors.** There are two kinds of failure. *Expected* ones, such as no results, a bad URL or an unknown hotel, are normal answers and get their own designed state. *Unexpected* ones, such as the API being down or a timeout, end in an error state with "Try again". The API client turns every response into one of four outcomes (`ok`, `invalid`, `not_found`, `error`), so a page can't forget a case: TypeScript makes the `switch` exhaustive. Read: [Next.js: error handling](https://nextjs.org/docs/app/getting-started/error-handling).

**Server Actions.** A Server Action is a server function that a client component can call like a normal async function; Next turns the call into a POST request. "Load more" uses one: the browser asks the Next server for the next page, and the server calls the API with the cursor. Read: [Next.js: Server Actions](https://nextjs.org/docs/app/getting-started/updating-data).

**Testing against a fake API and the real one.** Most page tests run against a small fake API that serves spec 005's fixtures, which are validated against the OpenAPI contract (005 R10). It can fail, be slow or answer 404 on demand, so every state is tested quickly and repeatably. A few end-to-end tests then run against the real Go API and Postgres with seed data, to prove the pieces really fit. Read: [Martin Fowler: contract tests](https://martinfowler.com/bliki/ContractTest.html).

## 4. Scope

**In scope**

- `npm run gen:api`: types generated from `api/openapi.yaml`, committed, and checked in CI. The 005 fixtures use the generated types; the hand-written ones go. New pinned packages: `openapi-typescript` 7.13.0 (dev), `openapi-fetch` 0.17.0 and `server-only`.
- A server-only API client (`web/src/lib/api/`), with timeout, logging, and the four outcomes.
- URL parsing and building for search and hotel pages (`web/src/lib/search-url.ts`), and date conversion between the picker and the URL.
- Pages: `/` (home), `/search`, `/hotels/[id]`, with loading, empty, invalid, error and not-found states.
- 005's components wired to the URL. Today several read fixtures or hard-code links; they get props instead, and the mockups pass the fixture values, so they look and test the same:
  - SearchForm and SearchSummary: `city`, `checkIn`, `checkOut` (strings), `guests`, and an `onSearch` callback (the mockups pass none, so submit still does nothing there).
  - FiltersPanel, FiltersSide, FiltersSheet: `stars`, `minPrice`, `maxPrice` and `onApply`; FiltersSheet loses `count` (R13). SortSelect: `value` and `onChange`.
  - ResultsList: becomes a client component taking the first page, the search and the `loadMore` action (R8, R14). HotelCard: `href`.
  - EmptyState and ErrorState: `action` becomes a React node, so a page can pass a link or a button with a handler.
  - HotelOverview: `mapHref` (R20). SiteHeader: `homeHref`. RoomTypeRow: Reserve opens R21's note.
- A fake API for e2e tests (`web/e2e/mock-api.ts`) and a CI job that runs the pages against the real API and database.
- `API_URL` in `docker-compose.yml` for the web service.

**Out of scope**

- API changes. This spec adds no endpoint and changes no response; `api/openapi.yaml` stays at 0.4.0.
- Booking: "Reserve" opens a short note (R21); holds, payment and checkout come in 009 to 011.
- Hotel photos and amenity badges: the unscheduled backlog item. The photo slot stays a placeholder.
- A minimum-rating filter in the UI. The API supports `minRating`, but the Harbour design has no control for it; the web ignores the parameter.
- A city list or autocomplete. The API has no endpoint for cities; the home page offers a fixed list of popular cities (R22) instead.
- An embedded map. "View on map" opens OpenStreetMap in a new tab (R20).
- Caching search results in Next: every request goes to the API (`no-store`), because availability changes. Search caching is spec 013, in the API.
- Search engine optimisation beyond titles and `noindex` on not-found.
- Deploying the pages: spec 007.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE web app SHALL get its API types from `web/src/lib/api/schema.ts`, generated by `npm run gen:api` (openapi-typescript 7.13.0, pinned) from `api/openapi.yaml`, and committed. A CI step SHALL regenerate it and fail if the result differs from the committed file (`git diff --exit-code`). `web/src/fixtures/types.ts` SHALL only re-export generated types under its current names, so the 005 tests and mockups keep compiling, and no other hand-written type of an API body SHALL remain. |
| R2 | THE web app SHALL call the API only from the Next server, through `web/src/lib/api/client.ts`, which imports `server-only` so a client component that imports it fails the build. The base URL comes from the `API_URL` environment variable, read at request time. When it is unset, the client uses `http://localhost:8080` outside production; in production (`NODE_ENV=production`) each call returns the `error` outcome (R3) and logs `API_URL is not set`. Every call uses `cache: "no-store"` and a timeout of `API_TIMEOUT_MS` (default 5000 ms). WHEN a user searches, filters, sorts, loads more and opens a hotel, THE browser SHALL send no request to the API's origin, and the page's JavaScript SHALL not contain the value of `API_URL`. |
| R3 | THE API client SHALL turn every call into exactly one outcome: `ok` with the typed body, for 200; `invalid` with `field` and `message` from the `Error` body's `details`, for a 400 whose body is a JSON `Error` (`field` is `""` when `details` is missing); `not_found`, for 404; and `error` for anything else: any other status, a 400 whose body isn't a JSON `Error`, a network failure, the timeout, or a 200 whose body isn't JSON. For `error` and `invalid` it SHALL log one line with the operation (`searchHotels`, `getHotel`), the status or the error class, and the duration in ms, and never the response body. |
| R4 | THE search URL SHALL be `/search` with the parameters `city`, `checkIn`, `checkOut`, `guests`, `minPrice`, `maxPrice`, `stars` and `sort`. **Reading:** a repeated parameter uses its first value; an empty value (`stars=`) counts as absent; `city` is trimmed; `stars` is split on commas into a list of strings, and is sent to the API as one comma-separated value (`stars=4,5`, the contract's `explode: false`); every other value is passed to the API unchanged, so the API's validation stays the only one (003 R12). Other parameters, including `cursor`, `limit` and `minRating`, are ignored and not forwarded. **Writing** (the form, the filters, the sort, and every link the pages build): parameters in the order above; `guests` always present (1 when the URL had none, the API's default); `sort` left out when it is `rating` (the API's default); `stars` as one comma-separated value, ascending and without duplicates (`stars=4,5`); empty prices left out. For every value the UI can produce, reading the URL it writes SHALL give back the same values. |
| R5 | WHEN `city`, `checkIn` or `checkOut` is absent from `/search` (after R4), THE page SHALL call no API and show the start state: the heading "Where to next?", the search form filled with whatever was given, and the popular cities (R22). |
| R6 | THE date picker and the URL SHALL agree on the calendar day in every time zone. Dates cross from the server to client components only as `YYYY-MM-DD` strings, never as `Date` objects, because React sends a `Date` as a UTC instant, which shows as the day before west of UTC. In the browser, a URL date is read as local midnight of that day (`fromISODate`), and a picked day is written from its local year, month and day (`toISODate`; never `toISOString()`, which shifts the day east of UTC). A URL date that is malformed (`2027-1-5`) or impossible (`2027-02-30`) leaves the picker empty, but is still forwarded to the API, which answers 400 (R9). Unit tests run in `Asia/Bangkok` and `America/Los_Angeles`: picking 15 January 2027 writes `2027-01-15` in both, and reading `2027-01-15` selects 15 January in both. An e2e test with the browser in `America/Los_Angeles` and the Next server in UTC opens a search URL and sees its dates in the picker's trigger. |
| R7 | THE search form (home page, search page, and the mobile Sheet) SHALL have Where (a text field, `maxLength` 100), Dates (005's DateRangePicker) and Guests (005's GuestsStepper). Guests starts at 2 on the home page; on the search page it starts at the URL's `guests` when that is a whole number from 1 to 10, and at 1 otherwise (absent, malformed or out of range: the page then shows R9's message if the API rejected it). On submit it checks, in this order, that the trimmed city is not empty ("Enter a city") and that both dates are chosen ("Add your dates"). Each error shows under its field, linked by `aria-describedby`, with `aria-invalid="true"`, and focus moves to the first invalid field. A valid submit navigates (a new history entry) to the R4 URL for the new city, dates and guests, keeping the current price, star and sort filters. |
| R8 | WHEN the search has all required parameters, THE page SHALL render the API's first page of results on the server, in the API's order, as 005's HotelCards. The `h1` reads "{n} hotels in {city}" when no further page exists and "{n}+ hotels in {city}" when one does, where n is the number of hotels shown so far, so it grows with "Load more" (R14) ("1 hotel" for one), and {city} is the first hotel's `city` from the API (so `bangkok` shows "Bangkok"). (The 005 mockup says "stays"; the real pages say "hotels" everywhere, for one vocabulary.) A visually hidden `role="status"` region that stays mounted across searches announces the same text each time it changes, so a screen reader hears the new count after a search, a filter change or "Load more". Each card's name link and its "See rooms" link go to `/hotels/{id}?checkIn=…&checkOut=…&guests=…` with the search's dates and guests (R4's writing rules). |
| R9 | WHEN the API answers `invalid`, THE search page SHALL show the `h1` "Hotels in {city}" ({city} as typed, trimmed) and the message "We couldn't run this search" with one line chosen by the field, worded for people and never naming a parameter: `city` "Enter a city."; `checkIn` or `checkOut` "Pick dates from today onwards, for 1 to 30 nights."; `guests` "Choose 1 to 10 guests."; `minPrice` or `maxPrice` "Check the price filter: use amounts like 1500 or 1500.50, with the minimum not above the maximum."; `stars` "Star filters go from 1 to 5."; `sort` "Choose a sort order from the list."; any other field "Check your search and try again." For the price, star and sort fields it also shows a "Clear filters" link to the same search with only `city`, `checkIn`, `checkOut` and `guests`. The search form stays, filled from the URL (R6, R7). |
| R10 | WHEN the first page has no hotels, THE search page SHALL show the `h1` "Hotels in {city}" ({city} as typed, trimmed) and 005's EmptyState "No hotels match". With price or star filters in the URL, its help is "Try loosening the price or star filters." and its action is the "Clear filters" link (R9). Without them, the help is "Try other dates, or check the city's spelling." and the popular cities (R22) follow it. |
| R11 | WHEN the API answers `error`, THE search page SHALL show the `h1` "Hotels in {city}" and 005's ErrorState "We couldn't load hotels" with a "Try again" button. Pressing it re-runs the same request for the same URL without a full page reload (`router.refresh()`), and while that is pending the error is replaced by the skeleton of R12. The form stays, filled from the URL. A timeout (R2) ends here too. |
| R12 | WHILE the results for a new search URL are loading (the first visit, a new search, a filter or sort change, Back or Forward), THE page SHALL show the header, the search form and the filters at once, and 005's skeleton cards (`role="status"`, `aria-busy="true"`) under the `h1` "Searching {city}…" ({city} as typed, trimmed) in place of the results. Measured with the fake API delaying its answer by 1500 ms: the skeleton is visible before the results, and the results replace it. |
| R13 | THE filters and sort SHALL change the URL (a new history entry each), which starts a new search from page 1. Their controls, and the search form's, take their values from the URL whenever it changes, Back and Forward included, so they never show an older search than the results. Star chips are pressed for each value of `stars` that is a whole number from 1 to 5; the price fields show the URL's values as given; the sort shows `sort`, or "Best rated" when it is absent or unknown. A filter change writes only what the controls show (R4), so a stray value such as `stars=9` is dropped by the first chip toggle. **Desktop** (the side panel, from `lg`): a star chip applies when toggled; a price field applies when it loses focus or Enter is pressed, only if the range passes 005 R7 and differs from the URL (otherwise nothing navigates and 005 R7's error shows); a sort choice applies at once. **Mobile** (the Filters Sheet): changes are kept in the Sheet until "Show results" is pressed. If the price range fails 005 R7, the Sheet stays open with the error and nothing navigates; if nothing changed, the Sheet just closes; otherwise it closes and navigates. Closing it any other way (Esc, the close button, the overlay) discards the changes. The button reads "Show results" instead of the mockup's "Show N hotels", because the count for filters not yet applied is unknown. |
| R14 | THE "Load more" button SHALL show only when the last page loaded has a `nextCursor`. Pressing it calls a Server Action with the page's parsed search and the cursor; the action keeps only R4's parameters from what the client sent and a cursor of at most 256 characters, and fetches the next page. The new hotels are appended. While it loads, the button shows its loading state (`aria-busy`), and further presses are ignored, so a double click loads one page. After the new hotels are added, focus moves to the first new hotel's name link. If the outcome isn't `ok`, or the action itself throws (the Next server unreachable), the hotels already shown stay, and an inline alert "We couldn't load more hotels." appears with a "Try again" button that retries the same cursor. A change of the search URL drops the pages added by "Load more". |
| R15 | THE hotel page SHALL be `/hotels/{id}` with optional `checkIn`, `checkOut` and `guests`, read with R4's rules (first value, empty counts as absent) and forwarded unchanged. WHEN `{id}` matches `^[1-9][0-9]{0,18}$`, THE page SHALL show 005's HotelOverview, the dates and guests bar, and the RoomList in the API's order (004 R9), from at most one `GET /hotels/{id}` per page render (two with R17's retry), however many parts of the page (the `<title>`, the body) need it. The bar starts from the URL like R7's form: the picker shows the URL's dates when both are valid (R6), the stepper the URL's `guests` when it is a whole number from 1 to 10, and 1 otherwise. RoomList's "No rooms fit N guests" uses the same number. The page title is "{hotel name} · Roomlock". |
| R16 | WHEN `{id}` doesn't match `^[1-9][0-9]{0,18}$`, or the API answers `not_found` or `invalid` on field `id` (an id above the int64 maximum), THE hotel page SHALL show "Hotel not found" (the mockup's not-found state, from `not-found.tsx`) with a "Back to search" link to `/`, the title "Hotel not found · Roomlock", and `<meta name="robots" content="noindex">`. A malformed `id` makes no API call. The HTTP status is 200, not 404, because the page streams (section 7). |
| R17 | WHEN the API answers `invalid` on `checkIn`, `checkOut` or `guests` (for example an old link with past dates), THE hotel page SHALL call the API once more without those three parameters, and show the hotel without dates (005's no-dates state), with an Alert above the bar: "We couldn't use the dates or guests in this link. Choose them again to see prices." The bar then starts empty with 1 guest, as if the link had none. That is at most two API calls for one render. |
| R18 | WHEN the API answers `error` on the hotel page (either call), THE page SHALL show 005's ErrorState "We couldn't load this hotel" with a "Try again" button that re-runs the request without a full page reload. |
| R19 | THE hotel page's bar SHALL have an "Update" button (`outline`) that is `aria-disabled` and ignores presses while the chosen dates and guests equal the bar's starting values (R15, R17). Once they differ, pressing it navigates (a new history entry) to `/hotels/{id}` with the chosen values (R4's writing rules; without dates when none are chosen). Pressed with a check-in but no check-out, it shows "Add your check-out date" under the picker instead. Like R13, the bar takes its values from the URL again after Back or Forward. |
| R20 | THE hotel page's links SHALL be: "Back to results", to the R4 search URL for `{hotel.city}` with the dates and guests the page used (after R17's retry, the city and guests 1 only, so it opens the start state rather than an invalid search); and "View on map", shown by 005 R9's rule, to `https://www.openstreetmap.org/?mlat={lat}&mlon={lng}#map=16/{lat}/{lng}`, opening in a new tab with `rel="noopener noreferrer"` and the hidden text "(opens in a new tab)". No map or other cross-origin resource loads with the page (R24). |
| R21 | THE "Reserve" button SHALL stay where the mockup has it and open a Popover reading "Booking opens in a later release." It makes no request. |
| R22 | THE home page `/` SHALL show the site header, the heading "Find a room", the search form (R7) and "Popular cities" links for Bangkok, Chiang Mai, Phuket, Singapore, Tokyo and Seoul (`web/src/lib/cities.ts`). Each link goes to a 2-night search for 2 guests starting 14 days after today in UTC on the Next server, computed on every request: the page is dynamic (`await connection()`), because a static page would keep the dates of its build. Its title is "Roomlock: find a room". The site header's logo links to `/` on the real pages (and still to the mockup on the mockups). A footer links to `/design`. |
| R23 | WHEN the pages are loaded in Chromium at **375×812** and **1280×800**, in both themes, against the fake API, axe-core with the tags `wcag2a`, `wcag2aa`, `wcag21a` and `wcag21aa` SHALL report **0 violations** in each of these 16 states: home; search `results`, `last-page`, `start`, `loading`, `empty`, `invalid`, `error`, `load-more-error`; hotel `available`, `no-dates`, `no-fit`, `stale-link` (R17), `loading`, `not-found`, `error`. That's 16 × 2 × 2 = **64 scans**. Each state is reached by a real URL, and for `load-more-error` by pressing Load more (section 6 lists them). The 8 scans of 005 R12 with a modal open are repeated on the real `/search` (the date picker and the open sort listbox at 1280×800, the filters and search Sheets at 375×812, both themes), so **72 scans** in all. |
| R24 | WHEN the pages in R23 load, and while a user searches, filters, loads more and opens a hotel, THE browser SHALL make no request to another origin (005 R15's test, extended). Following "View on map" is a navigation in a new tab, not a request of the page. |
| R25 | WHEN each R23 state is shown at 375 px wide, THE page SHALL NOT scroll horizontally, and every interactive element SHALL be at least 24×24 CSS px except links inside a sentence (005 R14's rule, extended). |
| R26 | WHEN `npm run build` runs in `web/` on Node 22 with Next.js 15.5, THE First Load JS of `/`, `/search` and `/hotels/[id]` SHALL each be at most **170 kB**, checked by `scripts/check_first_load_js.py` (its page list extended). The API client and `openapi-fetch` run only on the server, so they add nothing to it. |
| R27 | A CI job SHALL run the pages against the real stack: Postgres 17, the migrations, the seed (`-hotels-per-city 50 -days 30`), the Go API, and `next start` with `API_URL` pointing at it. Its Playwright tests prove: **(a)** each popular city (R22) returns at least one hotel for its link's dates; **(b)** for the first 3 Bangkok results of that search, the hotel page's lowest available room price equals the card's "from" price (004 R10, seen through the UI); **(c)** pressing "Load more" until it disappears on the Bangkok search for 2 guests, 3 nights from today + 7, shows every hotel once, with no repeated hotel id, over at least 2 presses; **(d)** a past `checkIn` in the URL shows R9's dates message, so the web reads the real API's 400 body correctly. |
| R28 | WHEN the stack of R27 runs locally on the default seed (500 hotels, 90 days), THE server time of the two documents `GET /search?city=Bangkok&checkIn=<today+7>&checkOut=<today+10>&guests=2` and `GET /hotels/1?checkIn=<today+7>&checkOut=<today+10>&guests=2` (today in UTC), measured as curl's `time_total` for the whole streamed HTML, SHALL have a p95 under **300 ms** each, over 100 sequential requests after 10 warm-up requests, with `next start` (a production build). `scripts/measure_pages.sh` runs it and prints p50, p95 and max; the result goes into section 11. |

### Edge cases and failure modes

- **A hand-edited or old URL**: past dates, `guests=0`, `stars=9`, `minPrice=abc`, `sort=cheapest` all reach the API (R4) and come back as `invalid`, shown by R9. On the hotel page, bad dates or guests fall back to no dates (R17).
- **Repeated parameters** (`?city=Bangkok&city=Tokyo`): the first value is used (R4, R15). The API would reject a repeated parameter (003 R12), but the web never forwards a repeat, because it reads one value and writes one.
- **Empty parameters** (`?stars=&minPrice=`) count as absent (R4), the same rule as the API (003 R13).
- **A city typed with spaces or another case** (`  bangkok `): trimmed by the web, matched case-insensitively by the API (002 R4), shown as the API's "Bangkok" (R8).
- **A very long city** from the URL (more than 100 characters): forwarded unchanged; the API finds nothing and the page shows the empty state. The form's field limits typing to 100.
- **A hotel id that is not a number, has a leading zero or a plus sign, or is too large** (`abc`, `007`, `+1`, `9223372036854775808`): not-found without an API call when it fails the pattern (R16); the API's own check (004 R3) covers the 19-digit values above the int64 maximum.
- **The API is down, slow, or returns HTML from a proxy**: all become `error` (R3), shown by R11 or R18. A slow API is cut at 5 s.
- **Load more after the data changed**: the cursor still works (keyset, 003 R9); if the API rejects it, the inline error of R14 shows and the shown hotels stay.
- **A double click on Load more or Update**: one request (R14, R19).
- **Back and Forward** after filtering: the results, the filters and the form all show the URL's search (R12, R13, R19).
- **`guests` absent, `0`, `11` or `abc`**: the stepper shows 1 (R7, R15); absent is valid (the API's default is 1, and links then write `guests=1`), the others reach the API and get R9's or R17's message.
- **A 400 whose body isn't JSON** (a proxy's HTML page): `error`, not `invalid` (R3).
- **Picking dates near midnight in another time zone**: the calendar day is kept (R6), and the earliest bookable day is 005 R5a's.
- **A search for 1 guest, 1 night**: "1 stay", "1 guest", "1 night" wording comes from 005's `plural`.
- **The fake API and the real one disagree**: the fake API serves only fixtures that validate against the contract (005 R10), and R27 checks the real one.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the inputs are the search URL (R4: repeated, empty, unknown, malformed values, and the order is the API's), the form fields (R7: empty city, missing dates, length 100, the check order), the hotel id (R16: the pattern, leading zeros, too large), the hotel URL's dates and guests (R15, R17), and the price fields (005 R7, applied by R13).
- [x] P4: R28 names both requests with every parameter, the seed, the build, the count, the warm-up, and how time is measured. R12's 1500 ms delay and R26's build are stated.

### Assumptions

- Hotel ids stay below 2^53, so a JSON number holds them exactly in JavaScript. The seed has 500. A larger id would need the API to send ids as strings.
- The pages are rendered on every request. The 300 ms of R28 leaves room for the API's own p95 (17 ms for search, 002 R15) plus React rendering on a small machine.
- The six popular cities exist in the seed (`api/cmd/seed`), and have free rooms 14 days ahead. Checked on 2026-12-05 against R27's seed (`-hotels-per-city 50 -days 30`), for 2 guests and 2 nights from today + 14: Bangkok 50, Chiang Mai 50, Phuket 49, Singapore 49, Tokyo 50, Seoul 50 hotels. R27c's Bangkok search (3 nights from today + 7) returned 20 hotels with a next cursor, so Load more has pages to walk. R27a fails if the seed's cities change without `cities.ts`.
- Users have JavaScript. Without it, a search URL still renders its first page of results on the server, but the date picker, the filters, the search form and Load more don't work.

## 6. Design

**Where things live:**

```
web/
  src/lib/api/schema.ts          generated (R1), never edited by hand
  src/lib/api/client.ts          server-only: openapi-fetch, timeout, outcomes (R2, R3)
  src/lib/api/hotels.ts          searchHotels(q); loadHotel(id, checkIn, checkOut, guests), cached per render (R15, R17)
  src/lib/search-url.ts          readSearch(params), searchHref(s), readStay(params), hotelHref(id, s) (R4, R15)
  src/lib/dates.ts               + toISODate(d), fromISODate(s) (R6)
  src/lib/cities.ts              POPULAR_CITIES (R22)
  src/app/page.tsx               home (R22)
  src/app/search/page.tsx        search page: form, filters, <Suspense key> results (R5, R8–R13)
  src/app/search/results.tsx     server component: calls the API, picks the state
  src/app/search/announcer.tsx   client: the persistent status region (R8)
  src/app/search/actions.ts      "use server": loadMore(search, cursor) (R14)
  src/app/hotels/[id]/page.tsx   hotel page (R15–R21)
  (no loading.tsx: page.tsx wraps the hotel in a Suspense keyed by the URL, see the changelog)
  src/app/hotels/[id]/not-found.tsx (R16)
  src/fixtures/e2e.ts            extra pages for the fake API, validated like 005's fixtures
  e2e/mock-api.ts                the fake API (section 6, Testing)
  e2e/pages.spec.ts              R5–R25 against the fake API
  playwright.stack.config.ts     R27's config
  e2e/stack.spec.ts              R27 against the real stack
scripts/measure_pages.sh         R28
```

**Generation (R1).** `package.json` gets `"gen:api": "openapi-typescript ../api/openapi.yaml -o src/lib/api/schema.ts"`. The CI web job runs it after `npm ci` and then `git diff --exit-code -- src/lib/api/schema.ts`. `fixtures/types.ts` becomes:

```ts
import type { components, operations } from "@/lib/api/schema";
export type HotelSummary = components["schemas"]["HotelSummary"];
export type SearchResponse = operations["searchHotels"]["responses"][200]["content"]["application/json"];
// … HotelDetail, RoomType, Availability, DetailResponse, ApiError the same way
```

**The client (R2, R3).**

```ts
import "server-only";
import createClient from "openapi-fetch";
import type { paths } from "./schema";

export type Outcome<T> =
  | { kind: "ok"; data: T }
  | { kind: "invalid"; field: string; message: string }
  | { kind: "not_found" }
  | { kind: "error" };

function api() {
  const baseUrl = process.env.API_URL ?? (process.env.NODE_ENV === "production" ? undefined : "http://localhost:8080");
  if (!baseUrl) return null; // logged, and the caller returns { kind: "error" }
  return createClient<paths>({
    baseUrl,
    querySerializer: { array: { style: "form", explode: false } }, // stars=4,5, as the contract says
  });
}
```

Each call passes `signal: AbortSignal.timeout(timeoutMs)` and `cache: "no-store"`, wraps the call in `try/catch` (network error, timeout, JSON parse error → `error`), and maps `response.status` as R3 says. The values from the URL are strings; numbers in the contract (`guests`, the `stars` items, the path `id`) are forwarded as the URL gave them, so the API sees exactly what the user's URL said and validates it. `stars` is passed as an array of strings (`["4", "5"]`), which the serializer above writes as `stars=4,5`; a single string would be sent percent-encoded as one value. The TypeScript types say `number`, so `search-url.ts` returns them as strings and one `as unknown as number` cast in `hotels.ts` carries a comment explaining why.

**One call per render (R15, R17).** React's `cache()` remembers results by its arguments, comparing objects by reference, so two calls with equal but separate `{checkIn, …}` objects would both reach the API. So the cached function takes only strings: `loadHotel(id, checkIn, checkOut, guests)` (each `string | undefined`). It does R17's retry inside, so `generateMetadata` and the page, which call it with the same strings, share one result of at most two API calls. The fake API's call log proves the count.

**Search page flow.**

```
GET /search?city=Bangkok&checkIn=2027-01-15&checkOut=2027-01-17&guests=2&stars=4,5
  page.tsx (server)        readSearch(searchParams) → missing required? → start state (R5), no API call
                           otherwise renders at once: header, SearchForm, FiltersSide, heading slot,
                           <Suspense key={searchHref(s)} fallback={<LoadingCards/>}>
  results.tsx (server)       await searchHotels(s) → ok: data.length 0 → empty (R10)
                                                     ok: ResultsList (client) with page 1 (R8, R14)
                                                     invalid → R9 · error → R11 (not_found can't happen)
  browser                  SearchForm, chips, sort: router.push(searchHref(next)) (R7, R13)
                           Load more: loadMore(s, cursor) Server Action → appends (R14)
```

The `h1` with the count is rendered by the client `ResultsList`, because n grows with Load more (R8); the empty, invalid and error states render their own `h1`, and the skeleton shows "Searching {city}…" in its place. Live regions are only announced when they change *after* they mounted, so the announcement lives in `announcer.tsx`, a client component placed in `page.tsx` outside the Suspense boundary and kept across searches; `ResultsList` and the state components send it their heading text through a React context when they mount and after Load more. The Suspense `key` is the canonical URL from `searchHref`, so any change of the search, Back and Forward included, mounts a new boundary and shows the skeleton (R12), and `ResultsList`'s appended pages are dropped with the old boundary (R14). The client controls (form, filters, sort, the hotel bar) are keyed by the same canonical URL, so they remount with the URL's values after Back or Forward (R13, R19). "Try again" calls `router.refresh()` inside `startTransition`; a boundary that has already shown content doesn't fall back again during a transition, so the ErrorState itself swaps to the skeleton while `isPending` is true (R11).

**Load more (R14).** `loadMore` is a Server Action taking the parsed search and the cursor string. A Server Action is a public POST endpoint, so it trusts nothing: it copies only R4's keys from the argument (never spreading it), rejects a cursor that isn't a string of at most 256 characters with the `error` outcome, calls `searchHotels({...picked, cursor})` and returns the outcome. The client wraps the call in `try/catch`, so a thrown action shows the same inline error. `ResultsList` keeps `pages` in state, a `pending` flag that makes the press handler return early, and a ref to the first new card's link, focused in an effect after the append.

**Hotel page flow.** `page.tsx` awaits `params` and `searchParams`. A bad id calls `notFound()` with no API call. Otherwise `loadHotel(id, checkIn, checkOut, guests)`:

| Outcome | Result |
| --- | --- |
| `ok` | HotelOverview, bar, RoomList (R15) |
| `not_found`, or `invalid` on `id` | `notFound()` → `not-found.tsx` (R16) |
| `invalid` on `checkIn`, `checkOut`, `guests` | the API once more, without them; its `ok` shows no-dates with the Alert (R17); its other outcomes as in this table |
| `error`, or `invalid` on another field | ErrorState (R18) |

**Wording and Art's UI rules.** The badges, prices and "Up to N guests" wording come from 005's components unchanged: "Only N left" sits right of the room name, and the price stays right-aligned next to Reserve (R21 keeps the button, so nothing moves). New copy is in the requirements, using "guests" and "stays" throughout.

**Null and missing values (P3).** The API's nullable values (`rating`, `lat`, `lng`, `availability`, `totalPrice`, `meta.nights` on detail, `nextCursor`) are handled by 005's components exactly as 005 R9 says; the generated types mark each as `| null`, so a missing check is a type error. New in 006: `details` in a 400 body may be missing (R3 gives `field: ""`); the URL's missing parameters are `undefined` in `readSearch`'s result and are left out when forwarding, never sent as `""`.

**The fake API (`e2e/mock-api.ts`).** A Node HTTP server started by Playwright's `webServer` list on port 3124, with Next started with `API_URL=http://localhost:3124` and `API_TIMEOUT_MS=4000`. It serves 005's fixtures plus `src/fixtures/e2e.ts` (pages 2 and 3 of the Bangkok search, with their own hotel ids), and 005 R10's test validates both files against the contract. Search behaviour is chosen by the **first word** of `city`, case-insensitive, so a test can make its requests its own by adding a tag word (`city=Bangkok r4-forward`); the fixtures' `city` is still "Bangkok". Dates are not checked except where shown, so tests use dates relative to today (today + 14, 2 nights, matching the fixtures' `nights: 2`) and never fixed ones.

| Request | Answer | State |
| --- | --- | --- |
| `city=Bangkok …` | `searchResults` with `nextCursor` `p2` | results |
| … `&cursor=p2`, then `&cursor=p3` | page 2 (`nextCursor` `p3`), then page 3 (`null`) from `e2e.ts` | Load more |
| `city=Lastpage …` | `searchLastPage` | last-page |
| `city=Nowhere …` | `searchEmpty` | empty |
| `city=Badtown …` | 400 on `checkIn` | invalid (dates) |
| `city=Badfilter …` | 400 on `minPrice` | invalid (filter, Clear filters) |
| `city=Errorville …` | 500 | error |
| `city=Slowtown …` | `searchResults` after 1500 ms | loading (R12) |
| `city=Hangtown …` | nothing for 6 s | timeout → error (R2, R11) |
| `city=Flaky …` | page 1 as Bangkok; the first `cursor=p2` request of each tagged city answers 500, the next one page 2 | load-more-error, and its retry (R14) |
| `/hotels/{1–99}` with both dates | `hotelAvailable`, with `id` set to the path's id | available |
| … without dates | `hotelNoDates`, same id rule | no-dates |
| … with `guests` ≥ 5 | `hotelNoFit`, same id rule | no-fit |
| … with `checkIn` before today (UTC) | 400 on `checkIn` | stale-link (R17) |
| `/hotels/800` | `hotelAvailable` after 1500 ms | hotel loading |
| `/hotels/404` | 404 | not-found |
| `/hotels/9223372036854775808` | 400 on `id` | not-found (R16) |
| `/hotels/500` | 500 | error |
| `GET /__calls?city=…` or `?path=…` | the requests received for that city (whole value) or path, never cleared | forwarding (R4) and call counts (R5, R15, R16, R17) |

Because the log is filtered and never cleared, tests that read it can run in parallel: each uses its own city tag or hotel id (1 to 99). An `invalid` outcome on a field other than those above can't be produced by the real API on these endpoints, so it is unit-tested with a fake `fetch` (R3, R18).

**The stack job (R27).** A fourth CI job, `stack`, after `api` and `web`: the Postgres service as in the API job, `DATABASE_URL` set to it, `migrate up`, `go run ./cmd/seed -hotels-per-city 50 -days 30 -reset`, `go run ./cmd/api &` with a wait on `/readyz`, `npm ci && npm run build`, `npx playwright install --with-deps chromium`, then `npx playwright test --config playwright.stack.config.ts` (`next start` with `API_URL=http://localhost:8080`). The 004 R10 check (b) compares the card's formatted "from" price with the lowest formatted room price, both from `formatTHB`.

**Test URLs for R23** (fake API; `D` is `checkIn=<today+14>&checkOut=<today+16>`):

| State | URL |
| --- | --- |
| home | `/` |
| search results, last-page, empty, invalid, error | `/search?city=Bangkok&D&guests=2`, `city=Lastpage`, `city=Nowhere`, `city=Badtown`, `city=Errorville` (same `D&guests=2`) |
| search start | `/search?city=Bangkok` |
| search loading | `/search?city=Slowtown&D&guests=2`, scanned while the skeleton shows |
| search load-more-error | `/search?city=Flaky <tag>&D&guests=2`, after pressing Load more |
| hotel available | `/hotels/1?D&guests=2` |
| hotel no-dates | `/hotels/1` |
| hotel no-fit | `/hotels/1?D&guests=5` |
| hotel stale-link | `/hotels/1?checkIn=2026-01-01&checkOut=2026-01-03&guests=2` |
| hotel loading | `/hotels/800?D&guests=2`, scanned while the skeleton shows |
| hotel not-found, error | `/hotels/404`, `/hotels/500` |

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] P1: 006 has no SQL. Its one consistency requirement, R27b, is 004 R10 seen through the UI; 004 R10 was run against seed data in spec 004, and R27 runs it again in CI on the seed.
- [x] No column is cast to text: no SQL.
- [x] P3: covered in "Null and missing values" above.

**Prototype findings (2026-12-05, a throwaway route in this repo):** `openapi-typescript` 7.13.0 generates `components["schemas"]["HotelSummary"]` with `rating: number | null` and `fromPrice: string` from the current contract. A dynamic page that calls `notFound()` returned HTTP **200** with a `noindex` meta tag in Next 15.5.29 under `next start`, both with and without a `loading.tsx` and also for a Googlebot user agent, because Next 15.5 streams metadata. That is why R16 promises `noindex` and not a 404 status.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| openapi-typescript + openapi-fetch (chosen) vs orval or @hey-api, vs hand-written types | Types only, no generated runtime code; a 6 kB client; the generated file is readable | No generated React Query hooks (not needed: data is fetched on the server) | openapi-typescript + openapi-fetch |
| Fetch on the Next server (chosen) vs from the browser | No CORS, API address private, results in the first HTML, less JS | Every request passes through the Next server, one more hop | Server. The hop is on the same network in staging (007) |
| URL as the search state (chosen) vs React state | Reload, back, share and bookmarks work; the server can render it | Every filter change is a navigation; URL parsing needs its own rules (R4) | URL |
| Server Action for Load more (chosen) vs a `/api/hotels` route handler, vs `?cursor=` in the URL | No public endpoint to design or protect; typed end to end | Actions are POST and run one at a time per client | Server Action. `?cursor=` would replace the list instead of appending, and its URL would be a page nobody can reach by the form |
| Stream with Suspense and a skeleton (chosen) vs wait for the API before sending anything | The frame and form show at once; slow API answers still feel responsive | The status is always 200, so an unknown hotel can't be a real 404 (prototype finding) | Stream, with `noindex` on not-found. A real 404 would need the API call before any byte is sent; revisit if SEO matters (017) |
| Forward URL values unchanged (chosen) vs validate them in the web too | One validation, in the API; no rules to keep in sync | A bad URL costs one API call | Forward. The form prevents bad values; only hand-edited URLs reach the API's 400 |
| A fake API serving contract-checked fixtures, plus a real-stack job (chosen) vs only the real stack, vs MSW | Every state (500, timeout, 404) is easy to force and fast; the real stack still proves the fit | Two sets of e2e tests | Both. MSW mocks the browser's or Node's fetch inside the process, but here the fetch runs inside `next start`, where a separate server is simpler |
| Keep "Reserve" with a note (chosen) vs hide it until 011 | The layout Art approved stays; the page doesn't change shape in 011 | A button that doesn't book yet | Keep it, with an honest note (R21) |
| OpenStreetMap link (chosen) vs an embedded map | No third-party script or tiles, no API key, no extra JS | Leaves the site | Link |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | CI step + unit | `gen:api` drift check in CI; `006 R1: fixture types come from the generated schema` (reads `fixtures/types.ts` and fails on any type literal that isn't an alias of `@/lib/api/schema`) |
| R2 | Unit + e2e | `006 R2: API_URL default and production without it`, `006 R2: the browser never calls the API` (records requests to port 3124 from the browser during a search, a filter, Load more and a hotel visit, and greps the built `.next/static` for the mock API's URL) |
| R3 | Unit (fake fetch) | `006 R3: maps responses to outcomes` (200, 400 with and without details, 400 with an HTML body, 404, 500, 502 HTML body, network error, timeout), `006 R3: logs status and duration, never the body` |
| R4 | Unit + e2e | `006 R4: reads search URLs` (repeated, empty, trimmed, unknown params dropped), `006 R4: writes canonical search URLs` (order, guests, default sort, stars sorted and deduplicated, round trip), `006 R4: forwards the URL's values to the API` (e2e: `/__calls` shows `stars=4,5`, `sort`, prices) |
| R5 | e2e | `006 R5: start state without city or dates makes no API call` |
| R6 | Unit + e2e | `006 R6: picker days and URL dates agree in Bangkok and Los Angeles`, `006 R6: malformed and impossible URL dates leave the picker empty`, `006 R6: a browser west of UTC shows the URL's dates` (e2e, `timezoneId: 'America/Los_Angeles'`) |
| R7 | Unit + e2e | `006 R7: form checks city then dates and focuses the first error`, `006 R7: a search keeps the current filters`, `006 R7: guests from the URL, 1 when absent or out of range` |
| R8 | e2e | `006 R8: results heading, order and card links`, `006 R8: heading shows n+ while there is a next page` |
| R9 | Unit + e2e | `006 R9: field messages for an invalid search`, `006 R9: invalid filter offers Clear filters` |
| R10 | e2e | `006 R10: empty state with and without filters` |
| R11 | e2e | `006 R11: error state and Try again shows the skeleton, then results`, `006 R11: a timeout shows the error state` (Hangtown) |
| R12 | e2e | `006 R12: skeleton shows while results load` (Slowtown) |
| R13 | e2e | `006 R13: chips, prices and sort update the URL on desktop`, `006 R13: the filters sheet applies on Show results and discards on close`, `006 R13: the filters sheet stays open on an invalid price and closes without navigating when unchanged`, `006 R13: controls start from the URL`, `006 R13: back restores controls and results` |
| R14 | Unit + e2e | `006 R14: Load more appends, moves focus and hides on the last page`, `006 R14: a double click loads one page`, `006 R14: a failed Load more keeps results and retries` (Flaky), `006 R14: loadMore forwards only search parameters` (unit: extra keys and a 300-character cursor) |
| R15 | e2e | `006 R15: hotel page renders the API's hotel with one API call`, `006 R15: title is the hotel name`, `006 R15: the bar starts from the URL` |
| R16 | e2e | `006 R16: unknown or malformed hotel id shows not found with noindex` (incl. `abc`, `007`, `+1` with no API call, and `9223372036854775808` answered 400 on `id`) |
| R17 | e2e | `006 R17: stale dates fall back to no dates with a notice` (two API calls) |
| R18 | e2e | `006 R18: hotel error state and Try again` |
| R19 | e2e | `006 R19: Update is disabled until dates or guests change`, `006 R19: Update without a check-out asks for it`, `006 R19: back restores the bar` |
| R20 | e2e | `006 R20: Back to results and View on map links`, `006 R20: Back to results after a stale link opens the start state` |
| R21 | e2e | Superseded by 011 R8: `011 R8: Reserve holds and opens checkout` |
| R22 | Unit + e2e | `006 R22: popular city links search 2 nights from today plus 14 in UTC`, `006 R22: home shows the form, cities and design link`, `006 R22: popular city dates follow the clock, not the build` (e2e: the links' dates equal the server's today + 14 at test time) |
| R23 | e2e | `006 R23: no axe violations` (a template title per state, width and theme), `006 R23: no axe violations with a modal open` |
| R24 | e2e | `006 R24: no request leaves the origin` |
| R25 | e2e | `006 R25: no horizontal scroll and targets at least 24px at 375px` |
| R26 | CI step | First Load JS check after `next build`; measured values in section 11 |
| R27 | e2e (stack job) | `006 R27: popular cities have hotels`, `006 R27: hotel page price matches the search card`, `006 R27: Load more shows each hotel once`, `006 R27: the real API's 400 is shown as a dates message` |
| R28 | Measured | `scripts/measure_pages.sh`, recorded in section 11 |

## 9. Tasks

- [x] PR 1: The foundation, with no new page yet. `gen:api` and its CI check, generated types under the fixtures (R1); the API client and outcomes (R2, R3); `search-url.ts` and the date conversion (R4, R6); `cities.ts`; components take values as props instead of reading fixtures (the mockups pass the fixtures, and every 005 test still passes); the fake API; `API_URL` in `docker-compose.yml`.
- [x] PR 2: Home and search pages (R5, R7–R14, R22), with their parts of R2, R4, R23–R26. Screenshots of every search state for Art.
- [x] PR 3: The hotel page (R15–R21), with its parts of R23–R26. Screenshots of every hotel state.
- [x] PR 4: The stack CI job (R27) and `measure_pages.sh` (R28); record R26 and R28 in section 11, then the Outcome.

## 10. Risks and open questions

- **Streaming means no 404 status** for an unknown hotel (R16). Users see the right page and search engines get `noindex`, but a link checker sees 200. Accepted for now; spec 017 can revisit.
- **The stack job adds CI time** (a Go build, a seed of 500 hotels, a Next build): estimated 3 to 4 minutes, in parallel with nothing, since it needs both other jobs. If it gets slow it can run only on `main`.
- **The fake API could drift from the real one** in behaviour the schema can't see, such as which field a 400 names. R27d checks the most important one against the real API.
- **The popular cities are a fixed list.** A cities endpoint would be better, but it is an API change; it can join a later spec if the list grows.
- **"Reserve" doesn't book yet.** R21 says so honestly; 011 replaces the note with checkout.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in #28 (typed API client, URL helpers, components on props, the fake API), #30 (home and search pages), #31 (hotel page) and #32 (the real-stack CI job and page timings). All 28 requirements have tests or a recorded measurement, and `check_spec_tests.py` finds every test named in section 8.

**Tests:** 32 Vitest tests, 179 Playwright tests against the fake API (including axe scans of every page state at phone and desktop widths in light and dark, with 0 violations), and 4 Playwright tests against the real Go API and Postgres in the `stack` CI job.

**What changed from the spec while building:**
- **No `loading.tsx` on the hotel page.** CI caught Update doing nothing about one time in ten. Reproduced locally: after the window had scrolled, `router.push` to the same hotel fetched the new page, but the transition stayed pending forever, so the URL never changed. It happened only with `loading.tsx`. The skeleton now comes from a `<Suspense>` keyed by the URL in `page.tsx`, as on the search page: 0 failures in 60 stressed runs, and the skeleton shows again on each Update.
- The hotel skeleton has no `<title>` while it streams (Next 15.5 sends the title with the hotel's name), so the axe scan of that one state skips `document-title`.
- "Hotel not found" is the page's `h1` (a `level` prop on `EmptyState`), not a hidden duplicate heading.
- Reserve opens a small popover, "Booking opens in a later release.", and makes no API call (R21).

**Measurements (2026-12-05, PR 4).**

- R26, First Load JS from `npm run build` (Node 22, Next.js 15.5.29): `/` 150 kB, `/search` 167 kB, `/hotels/[id]` 148 kB, all under the 170 kB budget. CI checks it on every PR.
- R28, `scripts/measure_pages.sh` on the default seed (500 hotels, 90 days), Go API and `next start` on one 4-core cloud container (Xeon 2.1 GHz), 10 warm-up then 100 sequential requests, dates today + 7 to + 10, 2 guests:

| Page | p50 | p95 | max |
|---|---|---|---|
| `/search?city=Bangkok&…` | 25 ms | 32 ms | 35 ms |
| `/hotels/1?…` | 10 ms | 16 ms | 26 ms |

Both p95s are about a tenth of the 300 ms limit. The numbers come from a warm machine with Postgres, the API and Next on the same host, so they leave out network time between services.

**Lessons:**
- **A fake API plus one real-stack job was the right split.** The fake API made every error state cheap to force (timeouts, 400s, flaky pages); the stack job proved the web reads the real API's prices and 400 bodies the same way.
- **Treat a rare CI failure as a bug until shown otherwise.** The one-in-ten Update failure looked like a flaky test, but repeating the test under load reproduced a real hang that users would have hit.

## 12. Interview notes

"The search page is a server component, so the browser never talks to the Go API: Next calls it on the server, with types generated from our OpenAPI file. If someone changes the contract and forgets the web, CI fails because the generated file is stale. The whole search lives in the URL, so reload, back and sharing just work, and the form and filters only change the URL. Every API call ends in one of four outcomes (ok, invalid, not found, error), and TypeScript makes each page handle all four. That's how an old link with past dates shows a friendly 'pick new dates' instead of a crash. Results stream in behind a skeleton, with the Suspense boundary keyed by the URL so each new search shows it again. The trade-off I found in a prototype is that streaming fixes the status at 200, so an unknown hotel gets `noindex` rather than a real 404. Most page tests run against a small fake API that serves fixtures validated against the contract, so I can force a timeout or a 500. One CI job then runs everything against the real Go API and Postgres, and checks the price on a search card equals the cheapest room on the hotel page."

## 13. Further reading

- [openapi-typescript and openapi-fetch](https://openapi-ts.dev/introduction)
- [Next.js: server and client components](https://nextjs.org/docs/app/getting-started/server-and-client-components)
- [Next.js: loading UI and streaming](https://nextjs.org/docs/app/api-reference/file-conventions/loading)
- [Next.js: Server Actions](https://nextjs.org/docs/app/getting-started/updating-data)
- [Next.js: error handling](https://nextjs.org/docs/app/getting-started/error-handling)
- [Martin Fowler: contract tests](https://martinfowler.com/bliki/ContractTest.html)

## Changelog

- 2026-12-05: Draft created. Prototyped first: openapi-typescript's output for the current contract, and `notFound()`'s status in Next 15.5 (200 with `noindex`, with and without `loading.tsx`).
- 2026-12-05: Independent review (12 should-fix, 15 nits, no blockers; all fixed). Dates cross to the browser only as strings (R6). The count heading lives in the client list so it follows Load more, and a persistent status region announces it (R8). Try again shows the skeleton through `isPending` (R11). `loadHotel` takes only strings, so `cache()` really shares one call (R15). The home page is dynamic, so popular-city dates follow the clock (R22). Controls follow the URL after Back and Forward (R13, R19). Missing and out-of-range `guests` show 1 (R7, R15). The fake API gained filter 400, flaky Load more, slow hotel and invalid-id rows, tagged per test so its log works in parallel, and relative dates. R23 adds the loading, Load-more-error and modal-open scans (72). Load more trusts nothing from the client (R14). Headings for every state, the mobile Sheet's edge cases, the stack job's steps, the pinned packages, and each component's new props are spelled out. The popular cities were checked against the seed.
- 2026-12-05: Done. Built in #28, #30, #31 and #32. The hotel page's skeleton moved from `loading.tsx` to a URL-keyed Suspense after a Next 15.5 navigation hang (section 11). R26 and R28 measured in section 11.
- 2026-12-18: R21 is superseded by spec 011 R8: "Reserve" now holds the room and opens checkout instead of the note. Its test, `006 R21: Reserve opens the booking note`, was removed in 011's PR 2, and R21's test-plan row points to `011 R8: Reserve holds and opens checkout`.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
