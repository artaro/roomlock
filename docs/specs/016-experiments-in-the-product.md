# 016: Experiments in the product

| | |
| --- | --- |
| Status | Done |
| Depends on | 006, 008, 011, 014, 015, 021 |
| Implementation PRs | [#202](https://github.com/artaro/roomlock/pull/202), [#206](https://github.com/artaro/roomlock/pull/206), [#207](https://github.com/artaro/roomlock/pull/207), [#209](https://github.com/artaro/roomlock/pull/209) |

## 1. Summary

**Goal:** run the first real A/B test on Roomlock, and give an admin screens that can't mislead them about its result.

**Ships:**

- Each visitor gets a random ID in a cookie, and always sees the same variant (R1, R2).
- The first experiment: does an average price per night under the total make more visitors book? (R3)
- A visitor counts only once a price has been on their screen. Bots and floods are kept out (R4 to R6).
- Admin screens to plan, start and stop an experiment (R10 to R14).
- A results page with one headline, and the numbers behind it only when there is a result (R15 to R17).

**Not in this spec:** consent for the cookie, a second experiment, and results that everyone can see (section 4).

**At a glance**

- **Key decision:** The total stays the biggest price in both variants, and the treatment only adds the average per night. The alternative, a big price per night, might change more bookings. But US rules for hotels want the total to be the most prominent price, so we couldn't keep that design if it won.
- **Result:** Ready to start; no real result yet. With the experiment running, the hotel page takes 20 ms at p95 (limit 300 ms), and both variants put every price in the same place (section 11).
- **Read first:** 6.2 From page to exposure.

## 2. Why

Spec 015 can run an experiment, but nothing on the site uses it. No visitor has an ID, no page has two versions, and an admin would need `curl`.

The page is also where an experiment goes wrong without anyone noticing:

- If the page counts visitors who never scrolled to the price, a real difference drowns.
- If one design pushes the price further down the page, fewer of its visitors are counted, and the groups can't be compared any more.
- If the screen shows a leading variant early, someone will stop the test on a lucky day.

## 3. Concepts

In [`docs/learn/016-experiments-in-the-product.md`](../learn/016-experiments-in-the-product.md): where a visitor ID comes from, why the server picks the variant, seen or only rendered, and showing a result without overselling it.

## 4. Scope

**In scope**

- Web: the visitor cookie, two versions of the price on the hotel page, the exposure, and the visitor's ID on `POST /bookings`.
- Web: `/admin/experiments` and `/admin/experiments/[key]`, and a header link for admins.
- API: `POST /admin/experiments/plan`, and a limit on exposures per address.

**Out of scope**

- **Consent, and deleting a visitor's data:** spec 017, before production (015).
- **The search page.** Its cards keep today's price in both variants.
- **Other experiments, or variants that an admin can write.** An experiment is code plus a row in the database (6.3).
- **Public results.** Spec 019 decides how to show them to readers.
- **An uplift in percent** ("+35%"). It makes a small difference look big. The page shows points.

## 5. Requirements

"Visitor ID" is 015's: a lowercase version 4 UUID. "The API" is the Go API. Texts in quotes are exact.

**The visitor and the price**

| ID | Requirement |
| --- | --- |
| R1 | WHEN `/search` or a path under `/hotels/` is requested without a valid visitor ID in the cookie `roomlock_visitor` (since 017 R21, only once the visitor has allowed it), THE web server SHALL make a random one, use it for that same response, and set it with `Path=/`, `HttpOnly`, `SameSite=Lax`, `Max-Age=15552000` (180 days), and `Secure` exactly when `X-Forwarded-Proto` is `https`. A valid ID SHALL never be replaced or renewed. WHEN the `User-Agent` is missing, matches Next.js's `isBot`, or contains `bot`, `crawl`, `spider` or `headless` in any case, IT SHALL set none. |
| R2 | THE price experiment SHALL be the first running one in 015 R3's list whose key is `price-display` or `price-display-N`, with N a whole number from 2 without a leading zero. WHEN the hotel page's dates are valid and at least 2 nights apart, THE page SHALL ask the API for the visitor's variant at the same time as the hotel, and show it in the first HTML. WHEN there is no visitor ID or no such experiment, or the call fails or takes over 300 ms, THE page SHALL be exactly as it is today and never record an exposure. |
| R3 | THE control SHALL look like today's price: the total, and "total, 3 nights" under it. THE treatment SHALL add a line under those, on every room with a price: "avg ฿4,167 a night", the total divided by the nights, rounded to whole baht with halves up, without floating point. In the control that line SHALL take its space but be invisible, to screen readers too. So at every width from 320 to 1280 px, each room's price, Reserve button and row SHALL have the same position and size in both variants. |
| R4 | WHEN the whole price of the first available room is inside the window for the first time after the page loads or shows another stay, THE browser SHALL send one `POST /exposures` with the experiment's key and the variant shown. It SHALL send none before that, and none on a page that R2 gave no variant. Reserve and leaving the page SHALL NOT wait for it, and a failure SHALL be neither shown nor retried. |
| R5 | `POST /exposures` SHALL record the exposure at the API only when the variant shown is the one that the API gives this visitor now, and answer as in 6.2. |
| R6 | WHEN the API receives `POST /experiments/{key}/exposures`, IT SHALL first take one token from the client key's exposure bucket (021 R7's key; 20 tokens, refilled at 1 per 5 minutes) and, when it is empty, answer 021's `429` with `Retry-After` and store nothing. The bucket SHALL be separate from sign-in and sign-up. The web server SHALL pass `X-Real-Ip` on with this call too. |
| R7 | `POST /bookings` SHALL carry `X-Visitor-Id` when the browser sent exactly one valid visitor ID, on the retry (011 R12) too, and no such header otherwise. Nothing else about paying SHALL change. |
| R8 | THE visitor ID SHALL NOT appear in any HTML, RSC payload, URL, log line or span of the web app. |
| R9 | Measured as in 6.6 with the experiment running, THE hotel page's p95 SHALL stay under 006 R28's 300 ms. WHEN the assignments call hangs, THE page SHALL still be complete within 1 second. |

**The admin screens**

| ID | Requirement |
| --- | --- |
| R10 | Both admin pages SHALL send a visitor without a session to sign in and back (011 R7). A signed-in guest SHALL see "This page is for admins." and no experiment data. The API decides this on every request and action. The header SHALL show an "Experiments" link only when `GET /auth/me` says `admin`. Both pages SHALL be `no-store` and `noindex`. |
| R11 | `/admin/experiments` SHALL list every experiment in the API's order: its description linking to its page, its key, "Running" or "Stopped" next to the description, its start day in UTC and its planned visitors. With none, it SHALL say "No experiments yet". |
| R12 | Under the list, a form SHALL ask for a description, the share of visitors who see the treatment, the usual booking rate, and the smallest rise worth finding. "Check the plan" SHALL show how many visitors each variant needs, from `POST /admin/experiments/plan`, which checks the same body as a create (015 R7), except whether the key is used, and stores nothing. Only then SHALL "Start experiment" appear, for exactly the values that were checked, next to "It can't be changed after it starts, only stopped." |
| R13 | "Start experiment" SHALL read the list again and create the experiment under the first unused key of `price-display`, `price-display-2`, `price-display-3` and so on, then open its page. WHEN a price experiment is running, IT SHALL create nothing and say "The price experiment is already running. Stop it before you start another." |
| R14 | THE page of a running experiment SHALL have a "Stop" button that opens a dialog. Without a verdict, the dialog SHALL say "You won't get a result, now or later."; with one, "The result stays. Everyone sees the control again." Only the API's `200` SHALL show it as stopped. |
| R15 | `/admin/experiments/[key]` SHALL show one headline, taken only from the API's `verdict`, as in 6.4. WHEN the API's `test` is `null`, it SHALL show each variant's visitors and plan, and how many booked in both variants together, and no rate, difference or p-value. |
| R16 | WHEN `test` has values, THE page SHALL show each variant's visitors, bookers and rate, the difference with its 95% interval, and the p-value, as in 6.4. WHEN the interval and the verdict disagree about 0, IT SHALL show "Borderline" next to the headline and say what that means. |
| R17 | Everywhere that an experiment with `simulated` true appears, THE badge "Simulated" SHALL be next to its name. Its page SHALL also start its headline with "Simulated: " and say "These visitors are invented. This tests the method and says nothing about Roomlock's guests." |
| R18 | For the states in 6.5, 011 R20 (no accessibility violations) and R21 (no other origin, no sideways scroll at 375 px, targets of 24 px) SHALL hold. Both admin pages SHALL stay within 170 kB of First Load JS, and so SHALL every page that has that limit today. |

### Edge cases and failure modes

**The cookie**

- **Empty, malformed, uppercase or too long:** replaced (R1).
- **Repeated:** left alone when one of them is valid, else replaced. The page and `POST /exposures` read the whole header and take several values as no visitor. Only someone who edits their own cookies gets here.
- **Several hotels opened at once on a first visit:** each response makes its own ID, and the browser keeps the last. In the prototype, 5 of 8 such visits had a tab showing the other variant. R5 refuses those tabs. The visitor may then have seen both variants, which hides a little of a real difference and never invents one. `/search` sets the cookie too, so this needs a visit that starts on hotel pages.
- **Deleted, or expired after 180 days:** a new visitor (015).

**The price**

- **One night:** the average would repeat the total, so both variants would look the same. Nothing is asked or recorded (R2).
- **No dates, dates the API refuses, or no available room:** no price, so no exposure.
- **The experiment starts or stops while a page is open:** the page keeps its variant until it loads again. After a stop, the exposure is refused (015 R4).
- **No JavaScript:** the rooms never replace the loading state, because the page streams them in (006). Nobody sees a price or is counted.
- **The price is under the sticky date bar** when the browser restores a scroll position: counted. The bar is the same in both variants.
- **The API fails between R5's two calls:** nothing is recorded, or it is and the answer is lost. The next hotel page reports again, and a repeat changes nothing (015 R4).
- **Many people behind one address:** after 20 exposures in a burst, some visitors aren't counted. The bucket doesn't know the variant, so this can't favour one.

**The admin screens**

- **Order of checks:** a malformed key gives the not-found page without an API call. Then the session, the role, and whether the experiment exists. A form's fields are checked before any call.
- **Form fields:** each exactly once, else "Something went wrong on our side. Please try again." The share is a whole number. The two rates are percentages such as `2.5` (`^[0-9]{1,2}(\.[0-9]{1,2})?$` after trimming), sent as whole basis points. 6.3 has the ranges and the texts.
- **Two presses of "Start experiment", or two admins:** the second finds it running, or gets `409` for the key and "Someone just started this experiment. Reload the page."
- **Start gets no answer:** "We don't know if it started. Reload the page before you try again." It isn't retried. A second press is safe, because R13 looks first.
- **Stop gets no answer:** retried once, since stopping twice is harmless (015 R9), then "We couldn't stop it. Please try again."
- **The verdict arrives while the dialog is open:** the stop keeps it (015 R12), and the page then shows it.
- **The API fails:** the page's error state with "Try again", never old numbers.

### Assumptions

- Spec 015 is Done before PR 1, and its endpoints answer as it says.
- Traefik sets `X-Forwarded-Proto` and `X-Real-Ip` itself (021).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the cookie, the exposure's body (6.2), the form's fields and the key, with the order of checks.
- [x] P4: 6.6 names the requests, data, counts and warm-up.

## 6. Design

```mermaid
sequenceDiagram
    participant B as Browser
    participant W as Next.js
    participant A as Go API
    B->>W: GET /hotels/1 (first visit: no cookie)
    W->>W: make a visitor ID
    par
        W->>A: GET /hotels/1
    and at most 300 ms
        W->>A: GET /experiments/assignments
    end
    W->>B: the page in one variant, Set-Cookie
    Note over B: the first price scrolls into view
    B->>W: POST /exposures (key, variant shown)
    W->>A: GET /experiments/assignments
    W->>A: POST /experiments/{key}/exposures
    B->>W: Pay
    W->>A: POST /bookings + X-Visitor-Id
```

### 6.1 The visitor's ID (R1, R7, R8)

A page can't set a cookie while it renders, and the variant must be in the first HTML, or the price would change in front of the visitor. So Next.js middleware makes the ID before the page runs, sets it on the response, and puts it in the request's `Cookie` header for the page to read.

`web/src/middleware.ts` is one middleware for this spec and [017](017-production-release.md) (its 6.5), so it runs for every page and looks at the path and the cookie itself. It makes an ID only when the cookie holds no valid one, and leaves the other cookies as they are.

**Traces.** The middleware adds no trace of its own (017 R20). The page's trace holds all its API calls, so 014 R7 holds. No span has the ID, the cookie or the address.

`readVisitor()` sits beside `readSession()` and works like it: it reads the raw `Cookie` header and returns the ID only when there is exactly one valid value. The page, `POST /exposures` and the pay action use it. The ID is never a prop, so it can't reach the HTML.

### 6.2 From page to exposure (R2, R4 to R6)

**On the server.** The page starts both calls together, so the assignment (under 10 ms at p95, 015 R19) adds no wait of its own. The 300 ms limit is for a sick API. It doesn't depend on the variant, so it can't unbalance the groups.

**In the browser.** A small client component wraps the first available room's price. An `IntersectionObserver` with `threshold: 1` fires once and sends:

```ts
fetch("/exposures", {
  method: "POST",
  keepalive: true, // survives a press on Reserve
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ experimentKey, variant }),
});
```

It is a route handler and not a Server Action, because Next.js sends a page's Server Actions one after another. Reserve would wait behind a slow exposure.

**`POST /exposures`,** checked in this order. The answers have no body:

| Check | Answer |
| --- | --- |
| `Content-Length` is missing or over 1,024, or the body isn't a JSON object with a key in R2's form and a `variant` of `control` or `treatment`. Other fields are ignored | `400` |
| There isn't exactly one valid visitor ID | `400` |
| The assignments call fails | `502` |
| The key isn't R2's experiment now, or the variant isn't this visitor's | `409` |
| The API refuses the exposure: `429`, or `404` or `409` | `429`, or `409` |
| The exposure call fails in any other way | `502` |
| Recorded, now or before | `204` |

Another site can't send exposures for a visitor, because a `SameSite=Lax` cookie isn't sent with a cross-site `POST`.

**Same place in both variants.** If the treatment moved the price, its visitors would be counted more or less often, and the test would compare two layouts instead of two texts. So both variants hold the same three lines, and in the control the third is invisible (R3). Their sizes can't differ, whatever the width or the price.

This was checked on the real API and the default seed: 83 rooms in 40 hotels, stays of 2, 3, 7 and 30 nights, at 16 widths from 320 to 1280 px. The position and size of the price, Reserve and the row were the same in both variants in all 1,328 comparisons. An earlier version put the average into the existing line. It matched at 375 and 1280 px, but review 1 found that it moved the price in 37 of 124 hotels at 820 px.

The extra line makes a row at most 36 px taller than today. From 640 to about 800 px, Reserve already sits under the price for some rooms. That gets more common at two of the measured widths, in both variants: 68 rooms and not 51 at 640 px, and 22 and not 8 at 800 px. A page without the experiment keeps today's layout.

**Bots and floods.** A visitor is counted only with a cookie, JavaScript and a price scrolled into view, which already excludes simple bots. R1 excludes the ones that say what they are. R6 is for the rest. One address can add at most 20 visitors at once and 288 a day, against 7,682 in the default plan. That slows an attacker down and doesn't stop one with many addresses. A person who opens 30 hotels loses nothing, because their first exposure is the one that counts.

R6 uses 021's `limit` middleware and a third `ratelimit.Limiter`. 015's measurement (b) sends 100 exposures, so from then on each needs its own `X-Real-Ip`.

### 6.3 Starting an experiment (R12, R13)

**Code plus a row.** The two price designs are code. A row in `experiments` says that they are being compared. So the form doesn't ask for a key: a key that no code reads would run forever with 0 visitors. A key is used only once (015), so running the idea again needs a new one, and the number at the end gives it one without a deploy. The web matches keys with `^price-display(-([2-9]|[1-9][0-9]+))?$`, and sends `price-display` when it only asks for the plan.

`api/openapi.yaml` 0.11.0:

| Endpoint | Change |
| --- | --- |
| `POST /admin/experiments/plan` | New. Body and `400`s of `POST /admin/experiments`, `401`, `403`, and `500` when the session can't be looked up. `200 {"data":{"plannedVisitors":{"control":3841,"treatment":3841}}}` |
| `POST /experiments/{key}/exposures` | Gains `429`, before every other check |

The form starts with a share of 50%, a usual rate of 10% and a rise of 2 points. It works in two steps, without JavaScript too: "Check the plan" shows the plan with the values as text and hidden fields, and "Change" goes back. The action checks every field again.

| Field | Allowed | Text under the field |
| --- | --- | --- |
| Description | 1 to 200 characters after trimming, no control characters | "Write 1 to 200 characters, without line breaks." |
| Visitors who see the treatment (%) | 10 to 90 | "Enter a whole number from 10 to 90." |
| Usual booking rate (%) | 0.1 to 90 | "Enter a rate from 0.1 to 90, with at most two decimals." |
| Smallest rise worth finding (points) | 0.1 to 50 | "Enter 0.1 to 50 points, with at most two decimals." |
| The same, when it and the usual rate are both allowed | Together at most 99 | "The usual rate and the rise can't add up to more than 99%." |

Every wrong field shows its text at once. These are the limits of 015's 6.3, checked in the web before any call. If the API still answers `400`, the field it names shows its first text, because the API's own text counts in basis points.

### 6.4 The results page (R15 to R17)

| `verdict` | Headline | Under it |
| --- | --- | --- |
| `collecting`, `resultAt` is `null` | "No result yet" | "We don't show which variant is ahead: stopping on a lucky day is how A/B tests go wrong." |
| `collecting`, `resultAt` is set | "Result on 14 Dec 2026, 04:27 UTC" | "Enough visitors have come. The last ones still have time to book." |
| `stopped_early` | "Stopped before there was a result" | "This experiment can't give one any more. Start another to get an answer." |
| `invalid_split` | "No result: the split is broken" | "One variant lost visitors, so its rate would mislead. Find the bug, then start again." |
| `treatment_better` | "The treatment did better" | The numbers (R16) |
| `treatment_worse` | "The treatment did worse" | The numbers |
| `no_clear_difference` | "No clear difference" | The numbers. "This doesn't show that both are equal. This experiment can't tell them apart." |

- **Visitors and plan** are always the API's own numbers, such as "4,459 visitors, 3,841 planned".
- **A split warning.** While `collecting`, a `splitPValue` under 0.001 adds "The split looks wrong. Check for a bug that loses visitors."
- **Borderline** (015, 6.4) means `low` ≤ 0 ≤ `high` with "better" or "worse", or an interval that leaves 0 out with "no clear difference". It is computed from the API's numbers, not the rounded ones. The text: "The p-value and the interval disagree, so this is a hint and not proof."
- **Numbers:** rates with 2 decimals ("6.82%"), the difference in points with its sign ("+2.37 points, 95% interval +1.16 to +3.58"), and the p-value with 4 decimals, or "under 0.0001".
- **A small chart** draws the interval against a line at 0. Screen readers skip it, because the text has the same numbers.
- **A verdict** is any value but `collecting` and `stopped_early`. A broken split counts, because a stop keeps it too (015 R12).
- **A verdict on a running experiment** adds "Visitors still see both variants. Stop it when you have decided."
- Dates are formatted on the server, so only text reaches the browser (P8).

**P3.** What the pages do with 015's `null`s:

| Field | When `null` |
| --- | --- |
| `stoppedAt` | "Running" |
| `resultAt` | The first or third row above |
| `splitPValue` | No warning |
| `test` | No numbers |
| `low`, `high` | "No interval: nobody booked, or everybody did.", no chart, never borderline |

**P1.** R3 calls the price per night an average, and gives a rounded one. Both were checked on the default seed, for every room and every start day of the next 61:

```sql
WITH stays AS (
  SELECT room_type_id, d.start, n.nights, sum(i.price) AS total,
         min(i.price) AS cheapest, max(i.price) AS dearest
  FROM (VALUES (2),(3),(7)) n(nights)
  CROSS JOIN (SELECT current_date + g AS start FROM generate_series(0, 60) g) d
  JOIN inventory i ON i.night >= d.start AND i.night < d.start + n.nights
  GROUP BY 1, 2, 3)
SELECT nights, count(*) AS stays,
  round(100.0 * avg((cheapest <> dearest)::int), 1) AS pct_nights_differ,
  round(100.0 * avg((mod(total, nights) <> 0)::int), 1) AS pct_not_whole_baht,
  max(abs(round(total / nights) * nights - total)) AS max_rounding_gap
FROM stays GROUP BY nights ORDER BY nights;

 nights | stays | pct_nights_differ | pct_not_whole_baht | max_rounding_gap
--------+-------+-------------------+--------------------+------------------
      2 | 92049 |              29.5 |               31.0 |             1.00
      3 | 92049 |              59.0 |               44.5 |             1.50
      7 | 92049 |             100.0 |               91.3 |             3.40
```

So nights of one stay often have different prices, and "avg" has to be there. The average times the nights can be a few baht off the total, which is why the total stays the main number.

### 6.5 Checked states (R18)

At 375 × 812 and 1280 × 800, in both themes: the hotel page in each variant; the list empty and full; the form empty, with an error, and with a plan; the stop dialog; the guest's message; the error state; and the results page for each row of 6.4's table, borderline, without an interval, with a split warning, and simulated.

### 6.6 Measurements (R9)

- **The page:** `scripts/measure_pages.sh`'s hotel request (3 nights, 10 warm-up requests, then 100) on the local stack, with the experiment running and one valid visitor cookie. The script gains that cookie. In the prototype, with a fake API, the page took 26 ms at p95 with the experiment and 18 ms without the call.
- **A hanging API:** the hotel page against the fake API, whose assignments never answer, 3 requests. The prototype took 326 to 454 ms.

### 6.7 Going live

PR 2 can go out with nothing running: everyone sees today's price. After PR 4, Art starts the experiment on staging from the new page. With few visitors, it will honestly say "No result yet" for a long time (015, section 2). The finished states can be seen there with 015's `simulate`.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Add the average under the total (chosen) vs a big price per night | A big price per night is common, and might change more | [US rules for hotels](https://www.ftc.gov/business-guidance/resources/rule-unfair-or-deceptive-fees-frequently-asked-questions) want the total "more prominently than other pricing information" | Add the average. Only test what we could keep |
| Hotel page only (chosen) vs search cards too | Both would reach more visitors | `/search` has 1 kB of its JavaScript budget left, and seeing a card is far from booking | Hotel page |
| Middleware (chosen) vs a variant picked in the browser | The browser needs no middleware | The price changes in front of the visitor, or appears late | Middleware |
| The exposure compares the variant shown (chosen) vs trusting the cookie | Trusting saves a call | Records variants the visitor didn't see (first tabs) | Compare |
| Plan from the API (chosen) vs the formula again in TypeScript | TypeScript could update while typing | Two copies of a formula can disagree | API |
| No key field (chosen) vs a free one | A free one allows any name | A typo starts an experiment that nobody can see | No key field |

## 8. Test plan

"Fake API" is `web/e2e/mock-api.ts`. It picks its answer from the visitor ID, and has no running experiment for an ID it doesn't know, so the other tests always see today's page.

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | Playwright: none, valid, each malformed kind, `https`, bot and missing `User-Agent`; the exposure after a first visit has the cookie's ID | `'016 R1: a visitor gets one lasting ID'`, `'016 R1: bots get no ID'` | A valid ID is replaced, the first page uses another ID than the cookie, or a bot gets one |
| R2 | Fake API: both variants, no experiment, another key, two running, `500`, no answer, one night, stale dates | `'016 R2: the variant is in the first HTML'`, `'016 R2: unchanged page when in doubt'` | The variant arrives late, or a failure shows the treatment |
| R3 | Vitest: exact, half and `.99` totals, 2 to 30 nights. Playwright: R3's positions and sizes of every room, in both variants, at 320, 375, 640, 700, 820, 1024 and 1280 px, with 2 and 30 nights and a room with every perk; the control's third line is invisible | `'016 R3: average per night'`, `'016 R3: both variants take the same space'` | Rounding uses floating point, the variants differ in size at any of the widths, or the control shows the average |
| R4 | Playwright: before scrolling, after, scrolling twice, another stay; Reserve pressed while the exposure hangs; an exposure that answers `502`, and one that never arrives | `'016 R4: counted once the price is seen'`, `'016 R4: Reserve does not wait'`, `'016 R4: a failed exposure stays silent'` | It fires on load or twice, Reserve waits, or a failure is shown or sent again |
| R5 | Each row of 6.2's table, with the fake API's calls | `'016 R5: exposure answers'` | A variant that wasn't shown is recorded, or a bad request reaches the API |
| R6 | HTTP with a fixed clock: 20, the 21st, 5 minutes later, another address, sign-in after; then `X-Real-Ip` through the web | `TestExposure_R6_LimitedPerAddress`, `TestAPI_R6_LimitsExposures`, `'016 R6: the address reaches the API'` | A bucket is shared, a refused exposure is stored, the real API has no limit, or all visitors share one address |
| R7 | Fake API: one valid ID, none, two; the retried payment | `'016 R7: a booking carries the visitor'` | A booking can't be matched, or a bad cookie stops a payment |
| R8 | 014 R12's stack test with a visitor, and the pages' HTML and RSC payloads. Vitest: the log lines of every call that carries the ID, when it fails | `'016 R8: the visitor ID stays private'`, `'016 R8: log lines leave the visitor out'` | The ID becomes a prop, or reaches a log line or span |
| R9 | 6.6 | PR 4's body and section 11 | A p95 is over 300 ms |
| R9 | Fake API that never answers | `'016 R9: a hanging assignment does not hold the page'` | The page waits for `API_TIMEOUT_MS` |
| R10 | Both pages and each action, signed out and as a guest; the header for each role; the `Cache-Control` header and robots tag of both pages | `'016 R10: admins only'`, `'016 R10: no-store and noindex'` | A guest sees data, an action trusts the page, or a page can be cached or indexed |
| R11 | Fake API: none, and one each of running, stopped and simulated | `'016 R11: list of experiments'` | The order changes, or a state is missing |
| R12 | HTTP: 015 R7's table against the new endpoint, a used key, no new row | `TestPlan_R12_SameChecksAsCreate` | A plan is shown for a body that a create refuses, or something is stored |
| R12 | Playwright: each row of 6.3's table, each field repeated, two wrong at once; with and without JavaScript. Vitest: the ranges against `api/openapi.yaml` | `'016 R12: plan before start'`, `'016 R12: field texts'`, `'016 R12: limits match the contract'` | "Start" appears without a plan or for other values, or a text is under the wrong field |
| R13 | Fake API: no key used, two used, one running, `409`, `500` on each of the two calls, no answer | `'016 R13: start under the next key'` | A second one starts, or a used key is tried |
| R14 | Fake API: both dialogs, cancel, `200`, no answer once and twice | `'016 R14: stop asks first'` | It shows stopped without the API's answer, or the dialog promises a result |
| R15 | Fake API: each row of 6.4's table, and the page searched for rates and p-values without a verdict | `'016 R15: one headline per verdict'`, `'016 R15: nothing to peek at'` | A headline doesn't match its verdict, or early numbers show |
| R16 | Vitest: formatting; borderline in both directions, at exactly 0, and with `null` | `'016 R16: borderline'`, `'016 R16: numbers'` | A borderline result looks certain, or a tiny p-value reads 0 |
| R17 | A simulated experiment on both pages, for every verdict | `'016 R17: simulated is labelled'` | A screenshot of the headline could pass for a real result |
| R18 | 6.5's states | `'016 R18: no axe violations'`, `'016 R18: layout and origins'`, `check_first_load_js.py` | A state isn't accessible, or a page is over budget |
| R5 | On the real stack, with R2, R13 and R14 on the way: an admin starts it, a visitor sees a price, the page counts 1 visitor, the admin stops it, and the page is today's again | `'016 R5: one visitor on the real stack'` | The web and the API disagree about keys, variants or the header |

**Isolation (P11).**

- **Real stack:** a running experiment changes the hotel page for every test. So this test is a Playwright project of its own that `depends` on the other stack tests, and starts when they are done. It stops the experiment at the end, also when it fails, and R13's next key lets it run again on the same database. CI makes its admin with `/promote` before the tests.
- **Fake API:** each test uses its own visitor ID, admin and experiment key.
- **Go:** as in 015. R6 gives each test its own limiter and clock.
- 014 R12's stack test visits as a visitor with an ID. No experiment runs there, so it sends the exposure itself.

## 9. Tasks

- [x] PR 1: the API: the plan endpoint and the exposure limit, OpenAPI first (R6, and R12 for the API). 015 R4 gets a pointer to R6, and 015's measurement (b) an address per request.
- [x] PR 2: the visitor, the two prices, the exposure and the booking header (R1 to R5, R7 to R9, and R6 and R18 for these pages). 021 R7 gets a pointer to R6.
- [x] PR 3: the list, the form, the header link, and the experiment's page without its result (R10 to R13, R17 and R18 for these pages). 011 R6 gets a pointer to R10.
- [x] PR 4: the results page, Stop, the real-stack test and the measurements (R9, R10 and R14 to R18). A runbook section says how to start, read and stop an experiment.

## 10. Risks and open questions

- **The cookie comes before the consent.** Staging is public, and 015 leaves consent to 017. Until then the ID is random, unreadable for scripts and used for nothing else, but `bookings` links it to an account once its visitor pays.
- **The effect may be too small to find.** One line of small text may well end in "No clear difference". That is a real answer.
- **Next.js 16 renames middleware to proxy.** That upgrade will move the file.
- **This is a risky spec:** it adds admin pages and changes the pay action. The list in CONTRIBUTING.md has it from this PR on.

No [BLOCKING] questions.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P9, P10, P11):

- [x] P9: each fact is written once, and CI's limits hold. Sections 1 to 10 are over the 4,000-word target: a visitor's path through three programs and two admin pages with exact texts each need their rows.
- [x] P10: every row says when its test fails. The implementation PRs break the code once per new test.
- [x] P11: see "Isolation" in section 8.

## 11. Outcome

Shipped in four PRs, merged on 2026-12-30 and 31: [#202](https://github.com/artaro/roomlock/pull/202) (the plan endpoint and the exposure limit), [#207](https://github.com/artaro/roomlock/pull/207) (the visitor, the two prices and the exposure), [#206](https://github.com/artaro/roomlock/pull/206) (the list and the form) and [#209](https://github.com/artaro/roomlock/pull/209) (the results page, Stop, the real-stack test and the measurements). No requirement changed after approval.

**The first experiment hasn't started.** 6.7 leaves that to Art, from the new page; the runbook's section 12 has the steps. So this spec has no booking result to report, and staging's few visitors may not give one for a long time.

**Speed (R9),** as in 6.6, local, Postgres 16, #209:

| Hotel page, 3 nights | p50 | p95 | Limit for p95 |
| --- | --- | --- | --- |
| No experiment | 18 ms | 22 ms | 300 ms |
| The experiment running, one visitor | 17 ms | 20 ms | 300 ms |
| Assignments never answer (3 requests) | | 324 to 331 ms, all three | 1 second |

The second row isn't faster in any real sense: the difference is noise. The point is that the extra call costs nothing that this measurement can see.

**Same place in both variants (R3):** in #207, 756 comparisons on the real API (40 hotels, 9 widths, stays of 2 to 30 nights) found the same position and size for every price, Reserve button and row.

**Page weight (R18):** `/admin/experiments` has 122 kB of First Load JS, `/admin/experiments/[key]` 136 kB, `/hotels/[id]` 151 kB and `/search` 169 kB, all under 170 kB.

**The whole path (R5):** one test on the real stack starts the experiment, sees a price as a visitor, finds exactly 1 visitor on the results page, stops the experiment, and gets today's page back. In #209's review it passed 14 times in a row, with 10 visitors in the treatment and 4 in the control.

**What surprised us**

- **Two screen widths weren't enough.** The first design looked the same at 375 and 1280 px, and moved the price in 37 of 124 hotels at 820 px. Spec review found it, and both variants now hold the same three lines (6.2).
- **Tests can pass without meeting the page.** A default headless browser looks like a bot, so it gets no visitor and no variant. And on a normal window the first price is below the fold, so "no exposure was sent" was true for the wrong reason. Review 1 of #207 found the second one.
- **"Try again" could do nothing.** A Next.js `Link` to the page's own address sent no request right after signing in. The admin pages use a plain link. My trips (011) still has the bug.

**Reviews ([ADR 0008](../adr/0008-two-reviews-at-most.md))**

| | PRs | Reviews per PR | Blockers | Should-fix | Third reviews |
| --- | --- | --- | --- | --- | --- |
| 015's code PRs | 4 | 2, 2, 2, 1 | 0 | 3 | none |
| 016's code PRs | 4 | 1, 1, 1, 1 | 0 | 0 | none |

#207 had one more, of its merge with `main`, which doesn't count towards the two. The spec PR (#183) took two reviews.

**What we would do differently:** compare layouts at many widths from the first draft, because the widths between the usual ones are where they break. Still open: consent for the cookie comes with 017. When the browser loses its connection during a form action, any page on the site becomes Next.js's "Application error", Stop included; an `error.tsx` would fix them all.

## 12. Interview notes

In [`docs/learn/016-experiments-in-the-product.md`](../learn/016-experiments-in-the-product.md).

## 13. Further reading

In [`docs/learn/016-experiments-in-the-product.md`](../learn/016-experiments-in-the-product.md).

## Changelog

- 2026-12-30: Draft created and opened for review.
- 2026-12-30: Review 1's finding and 4 nits fixed ([PR #183](https://github.com/artaro/roomlock/pull/183)): both variants now take the same space at every width (R3, 6.2), the form's ranges and texts (6.3), tests for a silent failure, log lines and caching (section 8), what happens without JavaScript (section 5), and 015's measurement (6.2).
- 2026-12-30: Review 2 was clean; its 2 wording nits are fixed. Status set to Approved; merging approves it.
- 2026-12-30: Implementing (PR 1, #202). No requirement changed. The plan endpoint's `500` is written down (6.3), and R6 gains a test on the real API (section 8).
- 2026-12-30: PR 3 (#206). No requirement changed. The experiment's page comes in PR 3 without its result (section 9), because the list links to it and a start opens it.
- 2026-12-30: PR 2 (#207). No requirement changed. 017's middleware came first and runs for every page, so 6.1's matcher became a check in it, and a repeated cookie has one rule (section 5).
- 2026-12-30: PR 4 (#209). No requirement changed. 6.4 says that a broken split counts as a verdict, for the dialog and for the line on a running experiment.
- 2026-12-31: Done. Section 11 has the results. No requirement changed.
