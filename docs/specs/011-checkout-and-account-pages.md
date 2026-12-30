# 011: Checkout and account pages

| | |
| --- | --- |
| Status | Done |
| Depends on | 006, 008, 009, 010 |
| Implementation PRs | [#97](https://github.com/artaro/roomlock/pull/97), [#99](https://github.com/artaro/roomlock/pull/99), [#100](https://github.com/artaro/roomlock/pull/100) |

## 1. Summary

The web app gets accounts and booking. A guest can sign up, sign in and sign out; press "Reserve" on a hotel page to hold a room for 10 minutes; pay on a checkout page with a visible countdown; see the booking's confirmation (or "confirming your payment" while the fake bank is slow); find it again in "My trips"; and cancel it. Every page talks to the Go API from the Next.js server, which carries the session cookie between the browser and the API. No API change is needed: specs 008 to 010 already shipped every endpoint.

**At a glance**

- **Key decision:** The Next.js server carries the `HttpOnly` session cookie to and from the internal Go API, so the token never reaches JavaScript. Nothing about money is optimistic: when a payment's outcome is unknown, the page shows "Confirming your payment" and polls until the server answers.
- **Result:** `/trips`, `/trips/[id]` and `/checkout/[holdId]` render in a p95 of 8 to 10 ms on the server (limit 300 ms). Every page is under the 170 kB First Load JS budget, and `/search` has 1 kB left.
- **Read first:** 6.3 Sequences.

## 2. Why

Specs 008, 009 and 010 built sign-in, room holds and payment, but only `curl` can use them: the hotel page's "Reserve" button still opens a note saying "Booking opens in a later release" (006 R21). Until the pages exist, a recruiter visiting staging can search but can't book, and the hardest work in the project (no double booking, a payment that may or may not have happened) is invisible.

The pages also have problems of their own that the API can't solve:

- The API is internal (007 R14), so the browser never talks to it. Something has to carry the `HttpOnly` session cookie from the API to the browser and back, without JavaScript in the page ever seeing it.
- A guest double-clicks "Pay", or the network drops after the bank charged the card. The page must never turn one click into two charges, and must never say "payment failed" when it doesn't know.
- The hold lasts 10 minutes on the server's clock. A countdown that trusts the visitor's clock shows the wrong time when that clock is wrong.

## 3. Concepts

**The backend-for-frontend (BFF) and the session cookie.** In Roomlock the browser only talks to Next.js; Next.js talks to the Go API inside the cluster. So Next.js is a "backend for the frontend": on every request it reads the browser's `roomlock_session` cookie and forwards it to the API, and when the API answers a sign-in with `Set-Cookie`, Next.js sets the same cookie on its own response to the browser. The cookie stays `HttpOnly` the whole way, so no script in the page (including one injected by an attacker) can read it. Example: the browser posts the sign-in form to Next.js; Next.js calls `POST http://api:8080/auth/login`, gets `Set-Cookie: roomlock_session=abc…; HttpOnly; SameSite=Lax; Max-Age=604800`, and replies to the browser with the same cookie. Read: [Next.js, Authentication guide](https://nextjs.org/docs/app/guides/authentication).

**Server Actions are public endpoints.** A Server Action is a function marked `"use server"` that a form can call. It looks like a local function, but Next.js turns it into a `POST` endpoint that anyone can call with any arguments, so it must validate every field like an API handler would and must never trust a hidden input. Next.js does protect it against cross-site requests (CSRF): it rejects a Server Action `POST` whose `Origin` header doesn't match the host, and the `SameSite=Lax` cookie isn't sent on a cross-site `POST` anyway. Read: [Next.js, Data security](https://nextjs.org/docs/app/guides/data-security).

**Form state: pending, error, success.** A form that calls the server has three states the user must see: waiting (button disabled, "Paying…"), failed (a message next to the field that caused it), and done (the next page). React 19's `useActionState` gives a form its last result and an `isPending` flag; the action returns field errors as data instead of throwing. Forms still work before the JavaScript loads, because a Server Action form is a real HTML `<form>` (progressive enhancement). Read: [React, useActionState](https://react.dev/reference/react/useActionState).

**Optimistic UI vs server truth.** An optimistic UI shows the result before the server confirms it (a "like" turns red at once and turns back if the request fails). That is fine when being wrong for a second costs nothing. For money and rooms it is not: showing "Booked" before the bank answers, or "Cancelled, refunded" before the API agrees, would lie to the guest. So every booking state on these pages is the API's answer, rendered by the server, and the only thing shown before it arrives is "working on it". Read: [React, useOptimistic](https://react.dev/reference/react/useOptimistic) (for when optimism *is* the right choice).

**Idempotency from the browser.** Spec 009 and 010 made `POST /holds` and `POST /bookings` idempotent: the same `Idempotency-Key` twice gives the same hold or booking, never a second one. The page's job is to choose keys well. Each Reserve button and each payment attempt gets a fresh random key when the server renders it, and a retry of the same attempt (a double-click, a timeout) reuses it. A new key is minted only when the guest makes a new attempt, for example after a declined card, because 010 R7 replays a declined key as declined. Read: [Stripe, Idempotent requests](https://docs.stripe.com/api/idempotent_requests).

**Countdowns and clock skew.** The hold ends at `expiresAt`, a time on the server's clock. A visitor's laptop clock can be minutes off, so `expiresAt - Date.now()` in the browser can be wrong. Instead the server computes the time left (`expiresAt - now` on the server) and sends that number; the browser only measures how much time has passed since the page loaded, which a wrong clock doesn't affect. Read: [MDN, performance.now()](https://developer.mozilla.org/en-US/docs/Web/API/Performance/now).

**Polling a pending result.** When the bank doesn't answer within 5 seconds, the API returns `202` and a `pending` booking, and its reconciler finishes the payment later (010 R6, R8). The page can't wait on a connection that long, so it asks again every few seconds (polling) and stops when the answer is final or after a time limit. Here the page simply re-renders itself from the server (`router.refresh()`), so the polling code is a timer and nothing else.

## 4. Scope

**In scope**

- Session plumbing in Next.js: forward the cookie to the API, relay `Set-Cookie` back, and redirect to sign-in when a page needs a session.
- `/signup`, `/login`, and signing out; the site header shows "Sign in" or "My trips" and "Sign out".
- "Reserve" on the hotel page creates a hold and opens checkout (replaces 006 R21's note).
- `/checkout/[holdId]`: the stay, the price, a 10-minute countdown, a fake payment form, "Let this room go".
- `/trips/[id]`: the booking's page (confirmed, confirming, payment failed, cancelled), with cancel.
- `/trips`: "My trips", the guest's bookings, newest first.
- Mock-API scenarios for the fake-API e2e tests, a real-stack e2e flow, accessibility, bundle size and page timing checks extended to the new pages.

**Out of scope** (and which spec covers it, if any)

- Any API change. If one turns out to be needed, it goes through a change to the spec that owns the endpoint.
- Password reset, email verification, changing email or password, deleting an account: not planned.
- Rate limiting sign-in and sign-up: 017.
- Admin pages: 016.
- Confirmation emails: 012.
- A list of the guest's active holds: the API has no such endpoint (009 only has `GET /holds/{id}`); a guest at the 5-hold cap is told that holds end by themselves after 10 minutes.
- Real card fields. The fake provider takes tokens like `pm_card_ok`, so the page offers named test cards and never asks for a card number.
- Hotel-local time zones: dates follow UTC like 002 to 010.
- New mockups in `/design`: the pages reuse 005's components and tokens.

## 5. Requirements

Every page and action below runs on the Next.js server; "the API" is the Go API at `API_URL`.

| ID | Requirement |
| --- | --- |
| R1 | THE web server SHALL forward the session to the API only through `web/src/lib/api/session.ts` (server-only): WHEN the browser's request carries **exactly one** `roomlock_session` cookie whose value matches `^[A-Za-z0-9_-]{43}$`, every authenticated API call SHALL send `Cookie: roomlock_session=<value>` and no other cookie; WHEN it carries none, several, or a malformed one, the page or action SHALL treat the visitor as signed out **without calling the API** for the session (pages that need one follow R7). |
| R2 | WHEN the API answers `POST /auth/signup` with `201` or `POST /auth/login` with `200`, THE web server SHALL set `roomlock_session` on its own response from the API's `Set-Cookie` (read with `response.headers.getSetCookie()`): the same value, `Path=/`, `HttpOnly`, `SameSite=Lax`, the API's `Max-Age`, and `Secure` exactly when the API sent `Secure` (so 008 R9's `COOKIE_SECURE` stays the one switch). WHEN that `Set-Cookie` is missing, names another cookie, has a value not matching R1's pattern, or has no positive whole-number `Max-Age`, THE action SHALL show R3/R4's generic error and set no cookie. WHEN `POST /auth/logout` answers `204`, THE web server SHALL delete `roomlock_session` (`Max-Age=0`, `Path=/`, `HttpOnly`, `SameSite=Lax`, and `Secure` exactly when the logout answer's own `Set-Cookie` has it). |
| R3 | THE page `/signup` SHALL show "Create an account" with an email field (`type="email"`, `autocomplete="email"`), a password field (`type="password"`, `autocomplete="new-password"`, hint "At least 12 characters") and a "Create account" button, plus a link to `/login` keeping `next`. Its action SHALL send both fields to `POST /auth/signup` unchanged (the API decides what is valid) and: on `201`, set the cookie (R2) and redirect to R5's target; on `400`, show the API's `details.message` under the field named by `details.field`, prefixed with the field's label ("Password must be at least 12 characters"); on `409`, show "An account with this email already exists." under the email field with a "Sign in instead" link to `/login` keeping `next`; on anything else (`500`, timeout, network error, R2's bad cookie), show "Something went wrong on our side. Please try again." above the form. After any failure the email field SHALL keep what was typed and the password field SHALL be empty. |
| R4 | THE page `/login` SHALL show "Sign in" with email (`autocomplete="email"`) and password (`autocomplete="current-password"`) fields, a "Sign in" button and a link to `/signup` keeping `next`. Its action SHALL call `POST /auth/login` and: on `200`, set the cookie (R2) and redirect to R5's target; on `401`, show "Email or password is wrong." above the form (never saying which one); on `400`, show the API's message under its field as R3; on anything else, R3's generic error. The email SHALL be kept and the password cleared after a failure. |
| R5 | THE `next` parameter of `/login` and `/signup` SHALL be used as the redirect target only when it is exactly one value, at most 512 characters, starts with `/`, and has no second character `/` or `\`, and contains no ASCII control character or whitespace; otherwise the target SHALL be `/`. Checks run in that order, and the first failure falls back to `/`. `next` is carried through the form as a hidden field and checked again by the action, never trusted from the page. |
| R6 | THE site header on `/`, `/search`, `/hotels/[id]` (including its not-found page), `/checkout/[holdId]`, `/trips` and `/trips/[id]` SHALL show, at the right: **signed out** (no usable cookie per R1, or `GET /auth/me` answers `401`) a "Sign in" link to `/login?next=<the current page's path and query>` (on a not-found page, which can't read its own URL and isn't worth returning to, plain `/login`); **signed in** (`200`) a "My trips" link, the email (hidden below 640 px wide), and a "Sign out" button. WHEN `GET /auth/me` fails with anything else, THE header SHALL show neither (no account area) and the page SHALL still render. The mockup pages under `/design` SHALL make no API call for the header. "Sign out" SHALL call `POST /auth/logout` with the session: on `204`, delete the cookie (R2) and redirect to `/`; on anything else, keep the cookie and show "We couldn't sign you out. Please try again." in the header, because deleting only the browser's copy would leave the session valid on the server. Since [016](016-experiments-in-the-product.md) R10, an admin also gets an "Experiments" link. |
| R7 | WHEN `/checkout/[holdId]`, `/trips` or `/trips/[id]` (with a well-formed id, R9, R14) is requested with no usable cookie (R1), or any of its API calls answers `401`, THE page SHALL redirect (`307`) to `/login?next=<the page's path and query>` without rendering booking data. WHEN `/login` or `/signup` is requested with a session that `GET /auth/me` accepts, THE page SHALL redirect to R5's target. |
| R8 | THE hotel page's "Reserve" button (on rows that are available for the chosen dates, as in 006) SHALL submit a form whose hidden fields are the hotel id, `roomTypeId`, `checkIn`, `checkOut`, `guests` and an `idempotencyKey` made by `crypto.randomUUID()` when the server renders the page (one per row). Its action SHALL validate them (R17), then: with no usable cookie, redirect to `/login?next=/hotels/<id>?checkIn=…&checkOut=…&guests=…`; otherwise call `POST /holds` with that key and: `201` or `200`, redirect to `/checkout/<hold id>`; `401`, the same sign-in redirect; `409 no_availability`, redirect to the same hotel URL with `notice=taken` added, where the page shows "Someone just took the last room of that type. Choose another room or other dates." as an alert at the top of the room list and the row is rendered sold out from the API's fresh answer (the hotel page shows that alert only when `notice` is exactly one value, `taken`, and ignores it otherwise; its links don't carry it on); `409 too_many_holds`, "You already have 5 rooms on hold. Pay for one or wait: holds end by themselves after 10 minutes."; `400` on `guests`, "This room fits fewer guests."; `400` on `checkIn`, "These dates have passed. Choose new dates."; anything else (`404`, other `400`s, `409 idempotency_conflict`, `500`, timeout), "We couldn't reserve this room. Please try again." The messages other than `notice=taken` show next to that row's button, whose row stays as it is. While the action runs the button SHALL be disabled and read "Reserving…". A second submit of the same row before the page re-renders SHALL send the same key, so it gets the same hold (009 R5). 006 R21 (the "Booking opens in a later release" note) is replaced by this requirement. |
| R9 | THE page `/checkout/[holdId]` SHALL return the not-found page, with no API call and before R7's session check, WHEN `holdId` doesn't match `^[1-9][0-9]{0,18}$` or is above `9223372036854775807` (compared as a `BigInt`); an API `400` on field `id` SHALL also give the not-found page; otherwise call `GET /holds/{id}` (R7 for `401`; `404` gives "We couldn't find this hold" with a link to `/`; any other failure gives an error state with a "Try again" link to the same URL) and then `GET /hotels/{hotelId}` without dates for the hotel and room names (a failure there gives the same error state). By the hold's `status`: **active** shows the hotel name (linking to the hotel page with the hold's dates and guests), room name, `PerkBadges`, check-in and check-out dates, nights, guests ("2 guests"), the total right-aligned (`formatTHB(totalPrice)`), the countdown (R10), the payment form (R11) and "Let this room go" (R13); **expired** shows "Your hold on this room ended." and "You weren't charged." with a link "Choose dates again" to the hotel page with the hold's dates and guests; **released** shows "You let this room go." with the same link; **booked** finds the booking whose `holdId` equals the hold's id in `GET /bookings` and redirects to `/trips/<id>`, or, if none of the 50 matches or `GET /bookings` fails, shows "This hold has already been paid for." with a link to `/trips`. R11 and R13 handle `409 hold_booked` by redirecting to `/checkout/<holdId>`, so this lookup lives only here. |
| R10 | THE countdown on an active hold SHALL be computed from **the server's** clock: the page sends `remainingMs = expiresAt − now` (server time, at least 0) as a number, and the browser counts down from it by elapsed time since the page loaded (`performance.now()`), so a visitor's wrong clock doesn't change it. It SHALL show `m:ss` ("9:59") with `role="timer"`, and SHALL announce through a polite live region only "5 minutes left to pay", "1 minute left to pay" and, at 0, the expired message, never every second. At 0 it SHALL replace the payment form (and its "Pay" button) with R9's expired content, without a request. WHEN `remainingMs` is 0 at render (`expiresAt <= now` on the server while the API still said `active`), THE page SHALL render the expired content. |
| R11 | THE payment form SHALL say "Roomlock is a demo. No real card is used: choose how the test bank should answer." and offer these choices as radio buttons in a `fieldset`, "Payment succeeds" checked by default: "Payment succeeds" (`pm_card_ok`), "Card declined" (`pm_card_declined`), "Not enough money" (`pm_card_insufficient_funds`), "Bank answers too late" (`pm_card_timeout`), "Payment service down" (`pm_provider_down`). Its button SHALL read "Pay ฿<total>" and, while the action runs, be disabled and read "Paying…". Its action SHALL accept only those 5 tokens (R17) and call `POST /bookings` with `{holdId, paymentMethod}` and the form's `idempotencyKey`, then: `201`, `200` or `202`, redirect to `/trips/<booking id>`; `402`, show the API's `details.message` under the choices, keep the form with the hold's countdown running, and give the form a **new** `idempotencyKey`; `409 hold_not_active`, show R9's expired content; `409 hold_booked`, redirect to `/checkout/<holdId>` (R9's booked case); `409 too_many_bookings`, "You already have 10 upcoming trips, the most one account can have."; `409 idempotency_conflict`, R12's "check My trips" message; `401`, R7's redirect; `404`, R9's not-found content; anything else, R12. |
| R12 | THE `POST /bookings` and `POST /bookings/{id}/cancel` calls SHALL use a **10-second** timeout (the API may take up to its 5-second payment or refund timeout plus SQL, 010 R6, R12), while other calls keep 006's `API_TIMEOUT_MS`. WHEN `POST /bookings` times out, fails on the network or answers `500`, THE action SHALL retry it **once, at once, with the same key and body** (a replay can't charge twice, 010 R7) and use that answer; WHEN the retry also fails, THE form SHALL keep the same key and show "We lost touch with the payment service, so we don't know yet if you paid. Check My trips before paying again." with a link to `/trips`. It SHALL never say the payment failed unless the API answered `402`. |
| R13 | "Let this room go" SHALL call `POST /holds/{id}/release` and, on `200` or `409 hold_not_active`, redirect to the hotel page with the hold's dates and guests; on `409 hold_booked`, redirect to `/checkout/<holdId>` (R9's booked case); on `401`, R7; on `404`, R9's not-found content; on anything else, show "We couldn't let the room go. Please try again." It needs no confirmation step: a released room can be reserved again while it is free. |
| R14 | THE page `/trips/[id]` SHALL return the not-found page, with no API call and before R7's session check, for an `id` failing R9's pattern or `int64` bound (an API `400` on `id` likewise); otherwise call `GET /bookings/{id}` (R7 for `401`; `404` gives "We couldn't find this trip" with a link to `/trips`; other failures an error state with "Try again"). It SHALL show the hotel name (linking to the hotel page without dates), room name, dates, nights, guests and the total right-aligned, with a status badge next to the hotel name: **confirmed** "Confirmed", heading "You're booked"; **pending** "Confirming payment", heading "Confirming your payment" and "The bank hasn't answered yet. This usually takes under a minute, and you won't be charged twice."; **failed** "Payment failed", heading "Your payment didn't go through", 010 section 6.8's message for its `failureReason` (all four, `provider_unavailable` included) and a link "Choose dates again" to the hotel page with the booking's dates and guests; **cancelled** "Cancelled", heading "Booking cancelled", and the refund line: `refund` `null` gives "No refund: this room didn't have free cancellation." (or nothing when `totalPrice` is `0.00`), `pending` gives "Your refund of ฿X is on its way.", `succeeded` gives "Refunded ฿X.". WHEN the booking is **pending**, THE page SHALL re-render itself from the server (`router.refresh()`) every **3 s** for the first 60 s after it loaded, then every **15 s**, and stop after **6 minutes** (longer than 010's 5 reconciler attempts, about 4.5 minutes) with "This is taking longer than usual. Check My trips later; you won't be charged twice." Polling SHALL stop as soon as a render shows another status. |
| R15 | A confirmed booking's page SHALL show "Cancel booking" WHEN today in UTC is before `checkIn` (string comparison of `YYYY-MM-DD`), with the line "Free cancellation until 23:59 UTC on <day before check-in>." when `freeCancellation` is true, or "This room doesn't have free cancellation." when false; otherwise it SHALL show "Check-in day has come, so this booking can't be cancelled." and no button. The button SHALL open a dialog "Cancel this booking?" saying "You'll get ฿X back." (free cancellation) or "You won't get money back for this room." (no free cancellation), with "Keep booking" (closes, focus back on the button) and "Cancel booking". The action SHALL call `POST /bookings/{id}/cancel` (R12's 10-second timeout, retried once on timeout, network error or `500`, since cancelling twice is harmless, 010 R12) and: `200`, close the dialog and re-render the page from the server (the cancelled state of R14); `409 cancellation_closed`, show R15's "Check-in day has come…" message in the dialog; `409 booking_not_cancellable`, re-render the page; `401`, R7; `404`, R14's not-found content; anything else, "We couldn't cancel this booking. Please try again." in the dialog. The page SHALL NOT show the booking as cancelled before the API's `200`. |
| R16 | THE page `/trips` ("My trips") SHALL call `GET /bookings` (R7 for `401`; other failures an error state with "Try again") and list the bookings **in the API's order** (newest first, 010 R13), each as a link to `/trips/<id>` showing the hotel name with R14's status badge next to it, room name, "24 Dec – 27 Dec 2026 · 3 nights · 2 guests" and the total right-aligned. With no bookings it SHALL show "No trips yet" and a "Find a room" link to `/`. With exactly 50 it SHALL add "Showing your 50 most recent bookings." under the list. |
| R17 | Every Server Action of this spec SHALL, before any API call, check each form field it reads: exactly one value (`formData.getAll(name).length === 1`), a string, and: ids `^[1-9][0-9]{0,18}$` and at most `9223372036854775807`; `checkIn`, `checkOut` real `YYYY-MM-DD` dates; `guests` `^([1-9]|10)$`; `idempotencyKey` `^[A-Za-z0-9._:-]{1,128}$`; `paymentMethod` one of R11's 5 tokens; `email` and `password` at most 1,024 bytes each (the API applies its own rules after that); `next` as R5. A field failing a check SHALL give the action's generic error and no API call, except `next`: a missing or failing `next` never stops the action and only makes the target `/` (R5). `next.config.ts` SHALL set `experimental.serverActions.bodySizeLimit` to `"16kb"`. WHEN a Server Action `POST` carries an `Origin` header whose host differs from the request's host, Next.js SHALL reject it, with no API call and no `Set-Cookie`. |
| R18 | THE pages `/checkout/[holdId]`, `/trips`, `/trips/[id]`, `/login` and `/signup` SHALL be rendered per request and sent with `Cache-Control` containing `no-store`. The session token SHALL NOT appear in any HTML, RSC payload, client JavaScript, URL or `console` / log line of the web server; the web's API logger SHALL keep logging only the operation, status, error name and duration (006 R3). |
| R19 | THE pages SHALL agree with the API and with each other, proven against the real stack: the checkout total equals the "Reserve" row's total on the hotel page just before Reserve; the trip page's total equals the checkout total; and each `/trips` row shows the same hotel, room, dates, guests, status and total as that booking's `/trips/<id>` page (one booking JSON feeds both, section 6.1 (j)). |
| R20 | WHEN the new pages are loaded in Chromium at 375×812 and 1280×800, in both themes, against the fake API, axe-core with 006 R23's tags SHALL report **0 violations** in each of these 16 states: `/login` (empty, wrong password), `/signup` (field errors), header signed in, checkout (active, declined message, expired, lost touch), trip (confirmed, confirming, payment failed, cancelled with refund), cancel dialog open, `/trips` (bookings, empty), Reserve error on the hotel page. |
| R21 | THE R20 states SHALL make no request to another origin (006 R24), SHALL NOT scroll horizontally at 375 px, and every interactive element SHALL be at least 24×24 CSS px except links inside a sentence (006 R25). |
| R22 | WHEN `npm run build` runs (Node 22, Next.js 15.5), THE First Load JS of `/login`, `/signup`, `/checkout/[holdId]`, `/trips` and `/trips/[id]` SHALL each be at most **170 kB**, and `/`, `/search` and `/hotels/[id]` SHALL stay within it, checked by `scripts/check_first_load_js.py` with its page list extended. |
| R23 | WHEN the stack of 006 R28 runs locally on the default seed, with one user signed up through the API who has 5 confirmed bookings and one active hold, all made by `scripts/measure_pages.sh` itself (it first sets room type 1's `inventory` for `[today+7, today+13)` to `total = 100, held = 0, booked = 0` with `psql "$DATABASE_URL"`, as 010 R18 does, then books the 1-night stays starting `today+7` to `today+11` with `pm_card_ok` and holds `today+12`), THE server time of `GET /trips`, `GET /trips/<the newest booking's id>` and `GET /checkout/<the hold's id>`, each sent with that user's `roomlock_session` cookie, measured as curl's `time_total` for the whole HTML, SHALL have a p95 under **300 ms** each over 100 sequential requests after 10 warm-up requests, with `next start`. The script prints p50, p95 and max, and the numbers go into section 11. |
| R24 | 006 R27's stack CI job SHALL also prove with real Postgres, API and seed: **(a)** sign up, open a hotel page with dates 20 to 22 days ahead in UTC, Reserve the first available room, pay with "Payment succeeds", see "You're booked", find the booking first in `/trips`, cancel it, and see "Cancelled" with a refund line (R19's totals checked on the way); **(b)** pay with "Card declined", see 010's message, then pay with "Payment succeeds" on the same checkout and see "You're booked"; **(c)** sign out, open `/trips`, land on `/login?next=%2Ftrips`, sign in and land on `/trips`. |

### Edge cases and failure modes

- **Double-click on Reserve or Pay.** The button is disabled while the action runs; if two submits still get through, both carry the same key, so the second gets the same hold or booking (R8, R11, 009 R5, 010 R7).
- **The browser's tab is left open past expiry.** The countdown reaches 0 and swaps in the expired content without a request (R10); a Pay that slips in at the boundary gets `409 hold_not_active`, shown the same way (R11).
- **Visitor's clock is wrong.** The countdown uses the server's remaining time and the browser's elapsed time only (R10).
- **Pay times out on the web side** (API slow, network blip). One retry with the same key; if that fails too, "we don't know yet" and the same key kept, so a second click can't charge twice (R12).
- **The bank is slow** (`pm_card_timeout`). The API answers `202` after 5 seconds; the trip page shows "Confirming your payment" and polls until the reconciler confirms it, about 35 seconds after paying (section 6.1 (m)) (R14).
- **The payment service is down** (`pm_provider_down`). The booking stays pending for about 4.5 minutes, then fails with `provider_unavailable`; polling covers 6 minutes, then asks the guest to check later (R14).
- **Declined, then a different card.** The 402 gives the form a new key; reusing the old one with another card would be `409 idempotency_conflict` (section 6.1 (g)) (R11).
- **Two tabs, one hold.** Paying in tab A, then in tab B: tab B gets `409 hold_booked` and goes through the checkout page to the booking (R9, R11). Opening the checkout URL after paying redirects to the booking (R9).
- **Signed out mid-checkout** (session expired or revoked). The next API call answers `401`, and the guest is sent to sign in with `next` back to the same page (R7, R11). The hold keeps running on the server.
- **Session cookie present but stale.** The header shows "Sign in" (R6); signing in replaces the cookie (008 R6).
- **Repeated or forged cookies.** Several `roomlock_session` cookies, or a malformed value, count as signed out without an API call (R1), as the API itself does (008 R10).
- **Open redirect through `next`.** `next=//evil.example`, `next=/\evil.example`, `next=https://evil.example`, `next=` and a 513-character path all fall back to `/` (R5), and never block signing in (R17).
- **Forged Server Action call** from another site: rejected by Next's `Origin` check, and the cookie isn't sent cross-site anyway (`SameSite=Lax`) (R17).
- **An id past `int64`** (`/trips/9999999999999999999`): not found, with no API call and no sign-in redirect (R9, R14).
- **Hidden fields edited by hand.** Every field is checked by the action (R17), and the API checks ownership: another user's hold or booking id is `404` (009 R9, 010 R12).
- **Cancel on check-in day.** No button; if the day turns while the dialog is open, the API's `409 cancellation_closed` is shown (R15).
- **The API is down.** Header without account area (R6), error states with "Try again" on the booking pages (R9, R14, R16), generic messages on forms (R3, R4, R8).
- **More than 50 bookings.** Only the newest 50 are listed, with a note (R16). R9's booked-hold lookup searches the same 50, so a very old hold falls back to "already paid for" with a link to My trips.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: every input says what happens when it is repeated, empty, malformed, too long or at a boundary, and the order of checks: the cookie (R1), `Set-Cookie` (R2), form fields (R3, R4, R17: exactly one value, then the pattern, then the API's own rules), `next` (R5: one value, length, leading `/`, second character, control characters and whitespace), route ids (R9, R14), the hold's and booking's states (R9, R11, R14, R15).
- [x] P4: R23 names the pages, the data (default seed, one user with 5 bookings and one hold, made by the script), the request count, the warm-up and the tool; R22 names the build.

### Assumptions

- The API stays as specs 008 to 010 left it (OpenAPI 0.8.0). Every request in section 6 was run against it on 2026-12-17.
- Next.js 15.5's Server Actions check `Origin` against the host (true since 14), and Traefik in staging passes the original `Host` through (007), so the check works behind the ingress.
- 50 bookings per guest (the list's cap) is enough for a demo; 010 caps upcoming bookings at 10.
- The staging site is HTTPS, so the API's `Secure` cookie works there; local and CI use `COOKIE_SECURE=false` over `http://localhost` (008 R9).

## 6. Design

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] Every claim of R19 (and the ones the flows rely on) was run against the seeded local stack, below in 6.1.
- [x] No column is cast to text: this spec adds no SQL.
- [x] P3: every nullable or missing value has a row in 6.4.

### 6.1 The flow against the real API (P1)

Run on 2026-12-17 with PostgreSQL 16 (the dev container's), migrations `000001` to `000005`, the default seed (`go run ./cmd/seed -reset`: 500 hotels, 1,509 room types, 135,810 inventory rows), and the API on `:8080` with `COOKIE_SECURE=false`. Each step is the exact call a page or action of this spec makes. The script is `curl` and `jq` (kept at `roomlock/spec-011-p1/run.sh` in the project files); the session token is masked.

```text
--- (a) sign up: the Set-Cookie the web must relay
Set-Cookie: roomlock_session=<43-char token>; Path=/; Max-Age=604800; HttpOnly; SameSite=Lax
--- (b) hotel page row before the hold (room type 1)        GET /hotels/1?checkIn=2026-12-24&checkOut=2026-12-27&guests=2
{"id":1,"name":"Standard Double","freeCancellation":true,"availability":{"available":true,"roomsLeft":1,"totalPrice":"6732.00"}}
--- (c) reserve: POST /holds                                Idempotency-Key: p1-hold-1
{"data":{"id":1,"hotelId":1,"roomTypeId":1,"checkIn":"2026-12-24","checkOut":"2026-12-27","nights":3,"guests":2,
 "totalPrice":"6732.00","status":"active","createdAt":"2026-12-17T21:44:16Z","expiresAt":"2026-12-17T21:54:16Z"}} 201
--- (d) checkout data: GET /holds/1, and GET /hotels/1 without dates for names
{"id":1,"hotelId":1,"roomTypeId":1,"totalPrice":"6732.00","status":"active","createdAt":"2026-12-17T21:44:16Z","expiresAt":"2026-12-17T21:54:16Z"}
{"name":"Harbour Bangkok Residence","room":{"name":"Standard Double","freeCancellation":true,"availability":null}}
--- (e) hotel page row after the hold
{"available":false,"roomsLeft":0,"totalPrice":null}
--- (f) pay with a declined card, then the hold again       Idempotency-Key: p1-pay-1
{"error":"payment_declined","details":{"field":"paymentMethod","message":"The card was declined."}} 402
{"status":"active","expiresAt":"2026-12-17T21:54:16Z"}
--- (g) same key, other card: what the checkout must avoid
{"error":"idempotency_conflict","details":{"field":"Idempotency-Key","message":"this idempotency key was already used with different request parameters"}} 409
--- (h) new key, good card                                  Idempotency-Key: p1-pay-2
{"id":2,"holdId":1,"totalPrice":"6732.00","status":"confirmed","freeCancellation":true,"refund":null}
--- (i) hold after booking; and GET /bookings finds the booking by holdId
"booked"
[2]
--- (j) list item vs detail: identical JSON?
identical: {"cancelledAt":null,"checkIn":"2026-12-24","checkOut":"2026-12-27","confirmedAt":"2026-12-17T21:44:16Z",
 "createdAt":"2026-12-17T21:44:16Z","failureReason":null,"freeCancellation":true,"guests":2,"holdId":1,"hotelId":1,
 "hotelName":"Harbour Bangkok Residence","id":2,"nights":3,"refund":null,"roomTypeId":1,"roomTypeName":"Standard Double",
 "status":"confirmed","totalPrice":"6732.00"}
--- (k) hotel page row after the booking
{"available":false,"roomsLeft":0,"totalPrice":null}
--- (l) cancel; then the row again
{"status":"cancelled","cancelledAt":"2026-12-17T21:44:16Z","refund":{"amount":"6732.00","status":"succeeded"}}
{"available":true,"roomsLeft":1,"totalPrice":"6732.00"}
--- (m) timeout card: response time, status, and when the reconciler confirms it
POST /bookings pm_card_timeout: 202 in 5.005341 s
{"id":3,"status":"pending"}
status confirmed after 35.18 s
```

And the auth answers the forms map (R3, R4, R6):

```text
POST /auth/signup {"email":"nope",...}                     400 {"error":"invalid_request","details":{"field":"email","message":"must be between 5 and 254 bytes"}}
POST /auth/signup {...,"password":"short"}                 400 {"error":"invalid_request","details":{"field":"password","message":"must be at least 12 characters"}}
POST /auth/signup (existing email)                         409 {"error":"conflict","details":{"field":"email","message":"an account with this email already exists"}}
POST /auth/login (wrong password)                          401 {"error":"invalid_credentials"}
POST /auth/logout (no cookie)                              204 Set-Cookie: roomlock_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax
```

What this shows, and where the spec uses it:

- (b), (c), (h): the hotel row's total, the hold's total and the booking's total are the same `6732.00`, so the checkout can show the hold's `totalPrice` and the trip page the booking's (R19). (e), (k), (l): the room leaves the hotel page when held, stays gone when booked and comes back when cancelled, as 009 R11 and 010 R14 promise.
- (d): the hold carries ids only, so checkout makes a second call for names; without dates that call returns `availability: null`, which checkout never reads (R9).
- (f), (g), (h): after a `402` the hold is `active` again with the same `expiresAt`, a reused key with another card is `409 idempotency_conflict`, and a new key pays. Hence R11's new key after `402`.
- (i): a `booked` hold's booking is found in `GET /bookings` by `holdId` (R9).
- (j): the list item and the detail are the same JSON, so `/trips` and `/trips/<id>` can't disagree if both render the `Booking` fields as they are (R19).
- (m): the slow-bank path took 5.0 s to answer, longer than 006's 5-second web timeout. Without R12's 10-second timeout the web would give up just before the API's `202`. Confirmation came 35 s later, inside R14's first minute of 3-second polling.
- (a): the API's `Set-Cookie` has no `Secure` locally (`COOKIE_SECURE=false`); R2 copies the attribute rather than deciding it.

### 6.2 Pages, actions and files

```text
web/src/
  lib/api/session.ts        server-only: readSession(), sessionHeaders(), relaySetCookie(res), clearSession(res)   (R1, R2)
  lib/api/account.ts        signUp, logIn, logOut, getMe                                                     (R3, R4, R6)
  lib/api/bookings.ts       createHold, getHold, releaseHold, createBooking, listBookings, getBooking, cancelBooking
  lib/safe-next.ts          safeNext(raw): string                                                            (R5)
  lib/form-fields.ts        one(formData, name, pattern): string | undefined                                 (R17)
  app/login/page.tsx, app/login/actions.ts
  app/signup/page.tsx, app/signup/actions.ts
  app/account-actions.ts    signOut                                                                          (R6)
  app/hotels/[id]/reserve-action.ts                                                                          (R8)
  app/checkout/[holdId]/page.tsx, actions.ts (pay, release), countdown.tsx, payment-form.tsx                 (R9–R13)
  app/trips/page.tsx                                                                                         (R16)
  app/trips/[id]/page.tsx, actions.ts (cancel), poll-pending.tsx, cancel-dialog.tsx                          (R14, R15)
  components/roomlock/site-header.tsx   gains an optional `account` slot; real pages pass <AccountArea next=…/> (R6)
  components/roomlock/reserve-button.tsx   becomes the R8 form (client component with useActionState)
  components/roomlock/status-badge.tsx     the four booking statuses (R14, R16)
  components/ui/dialog.tsx                  hand-written on @radix-ui/react-dialog (already a dependency)
```

The API client stays one `makeApi()` (006 R3) and gains an `authed` variant that takes the session from `readSession()` and adds `Cookie`. `Outcome<T>` grows the cases these pages need, so a page switches on the answer instead of on status numbers:

```ts
export type Outcome<T> =
  | { kind: "ok"; status: 200 | 201 | 202; data: T }
  | { kind: "invalid"; field: string; message: string }        // 400
  | { kind: "unauthorized" }                                    // 401 (and 401 invalid_credentials)
  | { kind: "declined"; message: string }                       // 402
  | { kind: "not_found" }                                       // 404
  | { kind: "conflict"; code: string; message?: string }        // 409, code = error
  | { kind: "error" };                                          // 500, timeout, network, anything else
```

Existing callers (search, hotel) keep working because they only read `ok`, `invalid`, `not_found` and `error`.

**Session relay (R1, R2).** Sketch:

```ts
const TOKEN = /^[A-Za-z0-9_-]{43}$/;

export async function readSession(): Promise<string | undefined> {
  // Not cookies().getAll(): Next parses cookies into a Map, so a repeated
  // name collapses to one entry and "several cookies" (R1) would be missed.
  const raw = (await headers()).get("cookie") ?? "";
  const values = raw.split(";").map((p) => p.trim())
    .filter((p) => p.startsWith("roomlock_session="))
    .map((p) => p.slice("roomlock_session=".length));
  return values.length === 1 && TOKEN.test(values[0]) ? values[0] : undefined;
}

/** Copies the API's roomlock_session Set-Cookie onto our response; false if it is unusable. */
export async function relaySetCookie(res: Response): Promise<boolean> {
  for (const line of res.headers.getSetCookie()) {
    const [pair, ...attrs] = line.split(";").map((s) => s.trim());
    const eq = pair.indexOf("=");
    if (pair.slice(0, eq) !== "roomlock_session") continue;
    const value = pair.slice(eq + 1);
    const maxAge = attrs.find((a) => /^max-age=[1-9]\d*$/i.test(a))?.split("=")[1];
    if (!TOKEN.test(value) || maxAge === undefined) return false;
    (await cookies()).set("roomlock_session", value, {
      path: "/", httpOnly: true, sameSite: "lax", maxAge: Number(maxAge),
      secure: attrs.some((a) => a.toLowerCase() === "secure"),
    });
    return true;
  }
  return false;
}
```

`cookies().set()` works only in Server Actions and Route Handlers, which is where sign-in, sign-up and sign-out run. Server Components only read.

**Who calls `GET /auth/me`.** The header (R6) and `/login` and `/signup` (R7). Booking pages don't need it: their own API calls answer `401` when the session is bad. A signed-out visitor (no cookie) costs no API call, so search and hotel pages are as fast as before for them; a signed-in one costs one `GET /auth/me` per page (008 R16: p95 about 1 ms).

### 6.3 Sequences

Reserve and pay, the happy path:

```mermaid
sequenceDiagram
    participant B as Browser
    participant N as Next.js
    participant A as Go API
    B->>N: POST reserve (roomTypeId, dates, guests, key K1) + cookie
    N->>A: POST /holds, Idempotency-Key K1, Cookie
    A-->>N: 201 hold 17
    N-->>B: 303 /checkout/17
    B->>N: GET /checkout/17
    N->>A: GET /holds/17, GET /hotels/1
    N-->>B: page: remainingMs = expiresAt - now, form with key K2
    B->>N: POST pay (17, pm_card_ok, K2)
    N->>A: POST /bookings, Idempotency-Key K2 (10 s timeout)
    A-->>N: 201 booking 42
    N-->>B: 303 /trips/42
```

Slow bank (R12, R14): `POST /bookings` answers `202` after 5 s, the browser goes to `/trips/42`, which shows "Confirming your payment" and calls `router.refresh()` every 3 s; the reconciler confirms the booking about 30 s later; the next refresh renders "You're booked" and the timer stops. If the Next-to-API call itself fails, the action resends K2 once; the API either finds the booking for K2 and answers from its state (`200`, `202`, `402`) or, if the first request never arrived, processes it now.

### 6.4 Values that can be missing (P3)

| Value | Where | TypeScript type | Shown as |
| --- | --- | --- | --- |
| `roomlock_session` cookie | browser request | `string \| undefined` (R1) | signed out |
| API `Set-Cookie` | sign-in, sign-up answers | `string[]` from `getSetCookie()`, maybe empty | R2's generic error when unusable |
| `next` | `/login`, `/signup` query | `string \| string[] \| undefined` | `/` unless R5 passes |
| `Booking.failureReason` | `GET /bookings/{id}` | `string \| null` | message only on `failed`; never read otherwise |
| `Booking.confirmedAt`, `cancelledAt` | booking | `string \| null` | not shown (dates only, no times, so no time zone question) |
| `Booking.refund` | booking | `{amount, status} \| null` | R14's refund line |
| `RoomType.availability` | `GET /hotels/{id}` without dates | `null` | not read by checkout |
| `RoomType.photo`, `HotelDetail.photo` | hotel | `Photo \| null` | not shown on these pages |
| `HotelDetail.rating` | hotel | `number \| null` | not shown on these pages |
| room type of a hold missing from `GET /hotels/{hotelId}` | checkout | `undefined` after `find` | R9's error state (a room type can only vanish by reseeding) |
| `details` on a `400` | any form | `{field?, message?} \| undefined` | the generic error when `field` is not one the form has |

### 6.5 Dates and times (P8)

Only strings and numbers cross from server to client components: `checkIn` and `checkOut` as `YYYY-MM-DD`, `remainingMs` as a number. "Today in UTC" for R15 is computed on the server from `new Date().toISOString().slice(0, 10)` and compared as a string. Date labels ("24 Dec – 27 Dec 2026") are formatted from the `YYYY-MM-DD` parts, never through a `Date` in the browser's zone, and are tested with `TZ=America/Los_Angeles` as 006 does.

### 6.6 Testing approach

- **Unit (Vitest):** `safeNext`, `one()`, `relaySetCookie` (fake `Response`), the countdown's maths and announcements (fake timers), the outcome mapping of each new API function, the status badge and refund line.
- **Fake-API e2e (Playwright, `e2e/mock-api.ts`):** the mock gains `/auth/*`, `/holds*` and `/bookings*` with scenarios chosen by the request (for example the email `declined@example.com` signs in a user whose payments decline, a hold id like `9001` is expired). Countdown tests use Playwright's `page.clock` to move time without waiting 10 minutes, and set the browser clock an hour wrong to prove R10. The mock records calls (`/__calls`), which proves "no API call" claims and the reused idempotency key.
- **Real-stack e2e (R24):** in `stack.spec.ts`, against the CI stack job. Each test signs up its own user and reserves on dates no other test uses, so parallel tests don't take each other's rooms.

### 6.7 Spec 006 changes

006 R21 ("Reserve opens the booking note") is replaced by R8. PR 2 of this spec removes that test and adds a Changelog line to 006 saying R21 is superseded by 011 R8, with its test-plan row pointing to `011 R8: …`, so `make check-specs` keeps passing for the Done spec 006 (README rule 5).

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Next.js relays the cookie (BFF) (chosen) vs expose the API publicly and call it from the browser | API stays internal (007 R14); token never in JS; one origin, no CORS | Next must copy `Set-Cookie` correctly (R2) | Relay |
| Server Actions for forms (chosen) vs Route Handlers + client `fetch` | Forms work without JS; typed calls; built-in `Origin` check | Each action is a public endpoint that must validate everything (R17) | Server Actions |
| Check the session in each page (chosen) vs `middleware.ts` | One place per page that already calls the API; a `401` is the API's truth | No central guard | Per page. Middleware could only check that a cookie exists, not that it's valid, so pages would still handle `401` |
| Idempotency key made on the server at render (chosen) vs in the browser | No hydration mismatch; works without JS | A reload makes a new key (a reload is a new attempt anyway) | Server |
| Countdown from server's remaining time (chosen) vs `expiresAt - Date.now()` in the browser | Right even when the visitor's clock is off | A few hundred ms of network delay are not counted | Server time (the API is the truth at the boundary anyway) |
| Poll with `router.refresh()` (chosen) vs a polling Server Action or a Route Handler returning JSON | No new endpoint; the server renders the same page for every state | Re-renders the whole page every 3 s while pending | `router.refresh()` |
| Named test cards (chosen) vs a card-number field mapped to tokens | Honest: a demo never asks for a card number; easy to try each path | Doesn't look like a real checkout | Named test cards |
| Sign-out keeps the cookie on API failure (chosen) vs always delete it | A stolen copy of the token can't outlive a sign-out that looked successful | The guest sees an error and must retry | Keep it and say so |
| No optimistic UI for booking states (chosen) vs optimistic cancel | Never shows a state the API hasn't confirmed | Cancel waits up to a few seconds (refund call) | Server truth |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Unit + e2e | `011 R1: readSession accepts exactly one well-formed cookie`, `011 R1: no session means no API call` (mock `/__calls` stays empty for `/auth/me` with no, repeated and malformed cookies; booking calls carry only `roomlock_session`) |
| R2 | Unit + e2e | `011 R2: relaySetCookie copies value, Max-Age and Secure`, `011 R2: unusable Set-Cookie sets no cookie`, `011 R2: sign-in sets an HttpOnly Lax cookie` (browser context's cookie attributes) |
| R3 | e2e | `011 R3: sign up redirects and signs in`, `011 R3: API field errors show under their field`, `011 R3: existing email offers sign in`, `011 R3: generic error keeps email and clears password` |
| R4 | e2e | `011 R4: sign in redirects to next`, `011 R4: wrong password message`, `011 R4: generic error keeps email and clears password` |
| R5 | Unit | `011 R5: safeNext accepts local paths only` (each case of the edge-case list) |
| R6 | e2e | `011 R6: header signed out links to sign in with next`, `011 R6: header signed in shows My trips and Sign out`, `011 R6: header hides the account area when the API fails`, `011 R6: sign out clears the cookie`, `011 R6: failed sign out keeps the session`, `011 R6: mockups make no API call` |
| R7 | e2e | `011 R7: booking pages redirect to sign in`, `011 R7: signed-in visitor skips the sign-in page` |
| R8 | e2e | `011 R8: Reserve holds and opens checkout`, `011 R8: Reserve signed out goes to sign in with the stay`, `011 R8: Reserve error messages`, `011 R8: taken room shows the notice and sold out`, `011 R8: double submit sends one key` |
| R9 | e2e | `011 R9: checkout shows the active hold`, `011 R9: expired, released and unknown holds`, `011 R9: booked hold redirects to its trip`, `011 R9: bad hold id is not found without a call`, `011 R9: booked hold lookup failure` |
| R10 | Unit + e2e | `011 R10: countdown maths and announcements`, `011 R10: countdown ignores a wrong browser clock`, `011 R10: at zero the form is replaced without a request` |
| R11 | e2e | `011 R11: pay redirects to the trip`, `011 R11: declined shows the message and a new key`, `011 R11: payment conflicts`, `011 R11: only the five test cards are accepted` |
| R12 | Unit + e2e | `011 R12: booking calls use a 10 second timeout`, `011 R12: pay retries once with the same key`, `011 R12: lost touch keeps the key` |
| R13 | e2e | `011 R13: let the room go returns to the hotel`, `011 R13: release conflicts` |
| R14 | e2e | `011 R14: trip states`, `011 R14: pending polls until confirmed`, `011 R14: polling stops after six minutes`, `011 R14: bad trip id is not found without a call` |
| R15 | e2e | `011 R15: cancel with refund`, `011 R15: cancel dialog keeps the booking`, `011 R15: no cancel on check-in day`, `011 R15: cancel conflicts` |
| R16 | e2e | `011 R16: My trips lists in API order`, `011 R16: empty My trips`, `011 R16: fifty bookings note` |
| R17 | Unit + e2e | `011 R17: form fields need exactly one valid value`, `011 R17: forged origin is rejected` (posts the sign-in form's action with `Origin: https://evil.example`; no `/auth/login` call, no `Set-Cookie`) |
| R18 | e2e | `011 R18: account pages are no-store`, `011 R18: token never reaches the page` (searches HTML, RSC payloads and console for the token) |
| R19 | e2e (stack job) | `011 R19: totals agree from hotel to trip`, `011 R19: My trips row matches the trip page` |
| R20 | e2e | `011 R20: no axe violations` (a template title per state, width and theme) |
| R21 | e2e | `011 R21: no request leaves the origin`, `011 R21: no horizontal scroll and targets at least 24px at 375px` |
| R22 | CI step | First Load JS check after `next build`; measured values in section 11 |
| R23 | Measured | `scripts/measure_pages.sh` extended; recorded in section 11 |
| R24 | e2e (stack job) | `011 R24: book and cancel on the real stack`, `011 R24: declined then paid on the real stack`, `011 R24: sign in returns to My trips` |

## 9. Tasks

- [x] PR 1: Session plumbing and accounts: `session.ts`, `account.ts`, the grown `Outcome`, `safeNext`, `one()`, `/login`, `/signup`, the header's account area and sign out, `bodySizeLimit`, mock-API auth routes, and their tests, axe states and First Load JS entries (R1–R7, R17, R18 for `/login` and `/signup`, R20–R22 for its states).
- [x] PR 2: Reserve, checkout and the trip page: the reserve action and button, `/checkout/[holdId]` (countdown, payment form, release), `/trips/[id]` (states, polling), the 10-second timeout and retry, mock-API hold and booking routes, 006 R21's replacement (section 6.7), and their tests, axe states and First Load JS entries (R8–R14, R17, R18, R20–R22 for its states).
- [x] PR 3: My trips and cancel: `/trips`, the cancel dialog and action, the stack tests, `measure_pages.sh` extended, and the R22 and R23 numbers for section 11 (R15, R16, R17 for the cancel action, R18 for `/trips`, R19, R23, R24, and R20–R22 for its states).

Each web PR attaches screenshots of its new states, both themes, 375 and 1280 px.

## 10. Risks and open questions

- **Origin check behind the ingress.** If Traefik ever rewrites `Host`, Next's Server Action check would reject real users' forms on staging. The stack job can't see this (no ingress); PR 1 checks a sign-in on staging after deploy.
- **A guest at the 5-hold cap can't see their holds.** The API has no list of holds. If this matters in practice, a later spec adds `GET /holds`; R8's message explains that holds end by themselves.
- **Polling cost.** A pending booking re-renders its page about 20 times in its first minute, then 4 times a minute. That is tiny for a demo; a real site might use server-sent events instead.
- **UTC cancel deadline.** "23:59 UTC" is 06:59 the next morning in Bangkok. It is honest but awkward; hotel-local time zones are out of scope for every spec so far.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in three implementation PRs: [#97](https://github.com/artaro/roomlock/pull/97) (the session relay between browser and API, `/login`, `/signup`, the header's account area and sign out), [#99](https://github.com/artaro/roomlock/pull/99) (Reserve on the hotel page, `/checkout/[holdId]` with the countdown, payment form and release, `/trips/[id]` with its states and polling, the 10-second timeout with one same-key retry, and 006 R21 superseded by R8) and [#100](https://github.com/artaro/roomlock/pull/100) (`/trips`, the cancel dialog and action, the real-stack tests and `scripts/measure_pages.sh` extended). All 24 requirements (R1–R24) have passing named tests, CI checks or recorded measurements, verified by `make check-specs` (0 errors, 0 warnings). No API change was needed.

**Reviews:** every PR had a light review and a security review by Antigravity. #97 and #100: no findings. #99: three should-fix findings in the light review (the chosen card was lost after a retry, the countdown kept running after the hold ended, and the pay action read `prev.key` without guarding `prev`) and one in the security review (the countdown reaching 0 could replace an in-flight or unknown payment with "You weren't charged", inviting a second payment). All four were fixed in #99 with named tests; round 2 was clean. All findings are in `docs/review-log.md`.

**Measurements:**

- **R22 (First Load JS):** `npm run build` (Node 22, Next.js 15.5) on the PR 3 head, checked by `scripts/check_first_load_js.py` in CI. Limit 170 kB each.

| Page | First Load JS |
| --- | --- |
| `/login` | 121 kB |
| `/signup` | 121 kB |
| `/checkout/[holdId]` | 123 kB |
| `/trips` | 120 kB |
| `/trips/[id]` | 135 kB |
| `/` | 151 kB |
| `/search` | 169 kB |
| `/hotels/[id]` | 150 kB |

  All within budget. `/search` is 1 kB under the limit, so the next spec that adds client code to it has to pay for it first.
- **R23 (server time):** measured on 2026-12-18 with `scripts/measure_pages.sh` against a local Go API, PostgreSQL 16 in the dev container and `next start`, on the default seed, with the user, 5 confirmed bookings and 1 active hold the script makes itself. curl's `time_total` for the whole HTML, 10 warm-up then 100 sequential requests, nearest-rank percentiles. Limit: p95 under 300 ms.

| Page | p50 | p95 | max |
| --- | --- | --- | --- |
| `GET /trips` | 6 ms | 8 ms | 8 ms |
| `GET /trips/<newest booking>` | 6 ms | 8 ms | 9 ms |
| `GET /checkout/<hold>` | 7 ms | 10 ms | 11 ms |

  All met with a wide margin: each page is one or two API calls of about 1 ms plus rendering.

**What surprised us and lessons:**

- **The payment timeout had to be longer than the web's own.** The spec's P1 run showed `pm_card_timeout` makes `POST /bookings` take 5.0 seconds, exactly the web's default API timeout, so the web would give up just as the API answered. Booking and cancel calls now get 10 seconds and one retry with the same key (R12). Lesson: measure the slow path end to end before picking a timeout.
- **A client clock must never overrule an unknown payment.** The security review of #99 found that the countdown reaching 0 replaced "We lost touch with the payment service" with "You weren't charged". The page now says that only when no payment is in flight or unknown. Lesson: in money flows, a local timer is a hint, and only the server's answer is a fact.
- **Next.js collapses repeated cookie names.** `cookies().getAll()` keeps one value per name, so a forged second `roomlock_session` could hide the real one. `readSession()` reads the raw `Cookie` header and refuses anything but exactly one valid value.
- **Playwright reused stale servers.** Its web server runs `next start` on the existing build, and `reuseExistingServer` picks up a leftover server, so tests sometimes ran old code. Rebuild after every change and stop old servers by process id.
- **The risky-spec list lived in two places.** CONTRIBUTING.md defined risky specs by subject while Antigravity's precheck script had a hard-coded list without 011, so Antigravity at first declined to run a security review on #99. #98 and #99 added 011 to both, and CONTRIBUTING.md now names the numbers. Lesson: a rule that a script enforces must name the same thing in the doc and in the script.

## 12. Interview notes

"The API was internal, so Next.js acts as a backend for the frontend: it forwards the `HttpOnly` session cookie to the Go API and copies the API's `Set-Cookie` back, so the token never touches JavaScript. The hardest part was the payment button. A bank can answer late, so a click can end in 'yes', 'no' or 'don't know'. The page only says 'failed' when the API says declined; when the web server itself loses the answer, it retries once with the same idempotency key, which can't charge twice, and otherwise tells the guest to check their trips instead of paying again. A declined card gets a new key, because the old one would replay the decline. And nothing about money is optimistic: the booking page shows 'Confirming your payment' and polls until the server's reconciler gives a real answer."

## 13. Further reading

- [Next.js, Authentication guide](https://nextjs.org/docs/app/guides/authentication)
- [Next.js, Data security (Server Actions)](https://nextjs.org/docs/app/guides/data-security)
- [React, useActionState](https://react.dev/reference/react/useActionState)
- [Stripe, Idempotent requests](https://docs.stripe.com/api/idempotent_requests)
- [OWASP, Unvalidated redirects and forwards cheat sheet](https://cheatsheetseries.owasp.org/cheatsheets/Unvalidated_Redirects_and_Forwards_Cheat_Sheet.html)

## Changelog

- 2026-12-17: Draft created and opened for review (Claude).
- 2026-12-17: Review round 1 (5 should-fix, 4 nits) fixed: the taken-room notice is a URL notice that survives the refresh (R8); `next` never blocks an action (R17); not-found pages link to plain `/login` (R6); id checks run before the session check and cover the `int64` bound (R7, R9, R14); the booked-hold lookup lives only on the checkout page and has a failure path (R9, R11, R13); positive `Max-Age` and `Secure` on sign-out (R2); the expired form is replaced, not disabled (R10); 010's four failure messages (R14); PR 3's requirement list.
- 2026-12-17: Review round 2 on `6e5eed1`: no findings. Status set to Approved in the spec PR's last commit (CONTRIBUTING.md, Handoff signals).
- 2026-12-17: PR 1 (session plumbing and accounts) opened; Status Implementing.
- 2026-12-18: PRs 2 and 3 merged (#99, #100); Status Done, section 11 filled in.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
