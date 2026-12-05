# 005: Design system and mockups

| | |
| --- | --- |
| Status | In review |
| Depends on | none (the mockups use the 003 and 004 response shapes, which are Done) |
| Implementation PRs | (filled in later) |

## 1. Summary

Roomlock gets a small design system in `web/`. It has colour, type and spacing **tokens** for light and dark themes, built on shadcn/ui and Tailwind 4. It has accessible components for everything the search and hotel pages need. Its own page, `/design`, shows every component in every state. It also includes **clickable mockups** of the two pages spec 006 will build: search results and hotel detail. The mockups are made of the real components and filled with fixture data that is checked against the API's OpenAPI contract. Spec 006 then wires those same pages to the real API instead of designing them from scratch.

## 2. Why

At work, a designer hands over Figma files and the engineer builds them. Roomlock has no designer. Without a system, every page picks its own greys, paddings and button styles. The site then looks home-made, which is the opposite of what a portfolio should signal. Accessibility also gets bolted on at the end, if at all.

The design is decided once, in code, before any page is wired to data:

- **Consistent:** every colour comes from a token, and CI rejects hard-coded ones.
- **Accessible by default:** contrast is computed in a unit test. Every component and mockup state also passes an automated accessibility scan in both themes.
- **Reviewable without Go or React knowledge:** Art reviews screenshots of each mockup state, at phone and desktop width, from CI. That's the same way a design review works at work.

Spec 006 then becomes "connect the existing page to the API", with the loading, empty and error states already designed.

## 3. Concepts

**Design tokens.** A token is a named design decision, such as `--primary` or `--muted-foreground`. A component says `bg-primary`, never "teal 600" or `#0f766e`. There are two layers. *Primitive* values are the raw colours. *Semantic* tokens say what a colour is for: background, text, danger. Components use only semantic tokens, so dark mode is just a second set of values for the same names, and a rebrand changes one file. Read: [Design tokens, W3C community group format](https://www.designtokens.org/tr/drafts/format/), and [shadcn/ui theming](https://ui.shadcn.com/docs/theming).

**OKLCH colours.** `oklch(L C H)` describes a colour by lightness (0 to 1), chroma (how colourful) and hue (an angle). Unlike hex or HSL, equal steps in L *look* equally different. That makes it easy to build a palette with predictable contrast: keep the hue, move L. Tailwind 4 and shadcn/ui use it by default. Read: [OKLCH in CSS: why we moved from RGB and HSL (Evil Martians)](https://evilmartians.com/chronicles/oklch-in-css-why-quit-rgb-hsl).

**Contrast ratio (WCAG).** Text must stand out from its background by a ratio of at least **4.5:1** (3:1 for large text). Borders of controls and focus rings that you need to *see* in order to use the page need **3:1** against what's next to them (WCAG 1.4.11). The ratio is computed from each colour's relative luminance, so a test can check it exactly, without a browser. Read: [WebAIM: contrast and color accessibility](https://webaim.org/articles/contrast/).

**shadcn/ui is code you own, not a library.** Most UI kits (MUI, Chakra) are npm packages that you configure. shadcn/ui instead gives you each component's source to copy into your repo (`components/ui/button.tsx`), built on **Radix** primitives that handle the hard accessibility parts: focus trapping, keyboard support and ARIA. You then style it with Tailwind and edit it freely. The cost is that updates aren't automatic. Read: [shadcn/ui introduction](https://ui.shadcn.com/docs), and [Radix Primitives accessibility](https://www.radix-ui.com/primitives/docs/overview/accessibility).

**Automated vs manual accessibility testing.** axe-core scans a rendered page for rule violations such as missing labels, low contrast and bad ARIA. It catches roughly a third to a half of real problems. It can't tell whether keyboard use makes sense, for example whether Esc closes the date picker and returns focus to the button. So this spec has both: an axe scan of every page and state, and Playwright keyboard tests for the interactive components. Read: [Deque: automated testing catches about 57% of issues](https://www.deque.com/blog/automated-testing-study-identifies-57-percent-of-digital-accessibility-issues/), and the [WAI-ARIA Authoring Practices for a date picker dialog](https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/examples/datepicker-dialog/).

**Designing without a designer.** Constraints do the designer's job:

- A fixed type scale, and a 4 px spacing grid (Tailwind's default).
- One warm colour, with a single job: urgency ("Only 2 left").
- Shared patterns borrowed from sites users already know (the search form and hotel cards of the big travel sites).
- Every state designed on purpose: loading, empty, error, null data.

Mockups in code, built from the real components, can't drift from what gets shipped. Read: [Refactoring UI (Wathan and Schoger), chapter 1 summary](https://www.refactoringui.com/).

## 4. Scope

**In scope**

- Tokens in `web/src/app/globals.css`, light and dark. The theme follows the OS setting (`prefers-color-scheme`).
- Self-hosted Geist font from the `geist` npm package, with no request to Google Fonts at build or run time.
- UI components in `web/src/components/ui/`: Button, Input, Label, Select, Checkbox, Popover, Calendar, Card, Badge, Skeleton, Alert, Separator, Sheet.
- Roomlock components in `web/src/components/roomlock/`:
  - forms: DateRangePicker, GuestsStepper, PriceRangeInput, SearchForm, FiltersPanel;
  - display: HotelCard, RoomTypeRow, Price, Rating;
  - states: EmptyState, ErrorState.
- `/design`: every component in every variant and state.
- Mockups: `/design/mockups/search` and `/design/mockups/hotel`, with every state reachable by a `?state=` link. The data comes from typed fixtures that are checked against `api/openapi.yaml`.
- Web tests: Vitest for unit tests, and Playwright with axe for accessibility and keyboard tests. Both run in CI. CI also uploads screenshots of every mockup state.
- `scripts/check_spec_tests.py` learns to find web tests, so rule 6 covers them.

**Out of scope**

- Calling the API, URL search parameters, server components and data fetching: spec 006. The mockups' search form and filters change local state only; the "Search" and "Load more" buttons do nothing.
- Checkout, sign-in, confirmation and My trips screens: spec 011 will design them with these tokens and components.
- A manual light/dark toggle: the OS setting is enough. It could be a later small spec.
- Thai language and RTL: the site is English-only, with prices in THB.
- Visual regression testing (failing CI when a screenshot changes): screenshots differ between machines' font rendering, so they are review artifacts here, not assertions.
- Admin and experiment screens: spec 016.
- A map on the hotel page: spec 006 decides it. The mockup shows a "View on map" link (R9).

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE web app SHALL define every colour as a semantic token (a CSS variable) in `web/src/app/globals.css`, with one value for the light theme and one for the dark theme. Other source files under `web/src/` SHALL NOT name a colour, and a test SHALL scan them and fail with the file, line and match. Banned, by these patterns: Tailwind palette colours, `\b(bg\|text\|border\|ring\|outline\|fill\|stroke\|from\|via\|to\|shadow\|decoration\|divide\|placeholder\|caret\|accent)-(white\|black\|slate\|gray\|zinc\|neutral\|stone\|red\|orange\|amber\|yellow\|lime\|green\|emerald\|teal\|cyan\|sky\|blue\|indigo\|violet\|purple\|fuchsia\|pink\|rose)\b`; arbitrary colour values, `-\[(#\|rgb\|hsl\|oklch\|color)`; colour literals, `#[0-9a-fA-F]{3,8}\b` when preceded by `:`, a space, `(` or a quote and not inside a URL or `href`; and `\b(rgb\|rgba\|hsl\|hsla\|oklch\|oklab\|color)\(`. Also banned: an opacity modifier on `ring` (`ring-ring/50`), because R2b checks the opaque colour. `transparent`, `current` and `inherit` are allowed. Exempt files: `*.test.ts(x)`, `e2e/**`, and `src/lib/contrast.ts`, which need colour literals to do their job. |
| R2 | THE token values SHALL meet these contrast ratios in both themes, computed from the OKLCH values in `globals.css`: (a) every text pair in section 6's list at least **4.5:1**; (b) `--input` (control borders) and `--ring` (focus ring) against `--background`, `--card` and `--muted` at least **3:1**. `--border` is decorative (cards and dividers) and is exempt. Every token value SHALL also be inside the sRGB gamut (each linear channel within [−0.001, 1.001]), so browsers show the colour the test measured. A unit test SHALL parse `globals.css`, compute every pair, and fail naming the pair and its ratio, or the out-of-gamut token. |
| R3 | THE theme SHALL follow `prefers-color-scheme`: dark values apply when the OS asks for dark, light otherwise, with no flash of the other theme on load (both themes are pure CSS, so no script runs before paint). |
| R4 | THE `/design` page SHALL render every component listed in section 4 in each variant and state listed in section 6. Each one has a heading with an `id`, so `/design#date-range-picker` links to it. Closed states are shown in place. Open states (DateRangePicker, Select, Sheet) are shown by a trigger next to them, because they are modal and would cover the page. |
| R5 | THE DateRangePicker (react-day-picker 9, pinned in `package.json`) SHALL offer only stays the API accepts (spec 002 R10, 004 R7). (a) Days before the *earliest check-in* are disabled. The earliest check-in is the later of today in the browser's time zone and today in UTC, because the API checks against UTC today (example: in Los Angeles at 20:00 on 1 Jan, UTC is already 2 Jan, so 1 Jan is disabled). It's computed by `earliestCheckIn(now: Date, timeZone: string)`, so tests pass the zone instead of changing the process's. (b) After a check-in is chosen, the check-out must be 1 to 30 nights later; the check-in day itself and days after check-in + 30 are disabled. (c) Clicking a day before the chosen check-in starts a new range from that day. (d) The trigger shows the range as "Fri 10 Jan – Sun 12 Jan · 2 nights" ("1 night" for one), or "Add dates" when empty. (e) There is no upper limit on how far ahead a stay can start, because the API has none. |
| R6 | THE GuestsStepper SHALL hold a whole number from **1 to 10** (the API's `guests` limits in `api/openapi.yaml`), default 1. At 1 the minus button, and at 10 the plus button, is marked `aria-disabled="true"` and ignores presses, but stays focusable. A real `disabled` would drop keyboard focus to the page when + is pressed at 9. There is no free-text field, so a malformed value can't be entered. The limits SHALL come from `web/src/lib/limits.ts`, and a test SHALL check them against `minimum` and `maximum` of the `guests` parameter in `api/openapi.yaml`. |
| R7 | THE PriceRangeInput SHALL accept amounts matching the API's pattern `^[0-9]{1,10}(\.[0-9]{1,2})?$` (spec 003 R12) after trimming leading and trailing spaces (the API rejects spaces, so the value sent is always trimmed). Empty means no limit. Validation runs when a field loses focus and when the form is submitted, never on each keystroke, so typing `1500.` on the way to `1500.50` shows no error. Checks run in this order: min's format, max's format, then min ≤ max. The first failure shows one inline error under its field, linked to the input with `aria-describedby` and `aria-invalid="true"`. The exact messages are "Enter an amount like 1500 or 1500.50" for a format error, and "Max must not be less than min" for an inverted range. They are the API's rules reworded for people, because the API's text names its parameters. While an error shows, the component reports `valid: false` to its parent. Boundaries: 10 integer digits are valid and 11 are not; 2 decimals are valid and 3 are not; `0` and min = max are valid. A 50-character paste is just another malformed value. |
| R8 | THE mockup pages SHALL render from typed fixtures and show these 11 states, each reachable by URL. **Search** (5, `/design/mockups/search?state=…`): `results` (default; 4 hotels, one unrated, with a "Load more" button), `last-page` (results with `nextCursor: null`, so no "Load more"), `loading` (skeleton cards in the same layout), `empty` (no hotels match, with a suggestion to change dates or filters), `error` (the API failed, with a "Try again" button). **Hotel** (6, `/design/mockups/hotel?state=…`): `available` (default; dates given, a mix of available, few-left and sold-out room types), `no-dates` (availability null), `no-fit` (`roomTypes: []` for the guests), `not-found` (the API's 404 body, shown as a "Hotel not found" message with a link back to search), `loading`, `error`. The state value is matched exactly and case-sensitively. A missing, empty, unknown or differently-cased value (`?state=Empty`) shows the default state. A repeated parameter (`?state=empty&state=error`) uses the first value; Next 15 gives `searchParams` as a Promise whose values can be `string[]`. Every state, `not-found` included, returns HTTP 200, because these are design pages: calling `notFound()` would replace the mockup with the app's 404 page. Mockup pages carry `<meta name="robots" content="noindex">`. |
| R9 | THE mockups SHALL show missing, zero and boundary data as follows (spec 003 and 004 shapes), testing for `null` explicitly rather than for "falsy", so 0 is never treated as missing. `rating: null` shows a "New" badge and no number; `rating: 0` shows "0.0". Ratings always show one decimal ("8.6", "10.0"). `lat` or `lng` null hides the "View on map" link; `0` is a real coordinate and shows it. `availability: null` (no dates) hides prices and shows "Add dates to see prices". `available: false` shows "Sold out for these dates", with the room type greyed out but still readable (it keeps R2's contrast). `roomsLeft` from 1 to 3 shows "Only N left" in the urgency colour; 4 or more shows nothing. `roomTypes: []` shows "No rooms fit N guests. Try fewer guests." (with "1 guest" for one). `nextCursor: null` hides "Load more". `description: ""` hides the description block. HotelCard says "for 1 night" or "for N nights". |
| R10 | Every mockup fixture SHALL validate against its schema in `api/openapi.yaml`: the search response, `HotelSummary`, the detail response, `HotelDetail` and `Error`. A test SHALL load the YAML, validate each fixture with a JSON Schema validator, and fail naming the fixture and the failing path. Because a schema can't see fields that contradict each other, the same test SHALL also check the rules that tie fields together: if `available` is false, then `roomsLeft` is 0 and `totalPrice` is null (004 R4); `meta.nights` is null exactly when every `availability` is null (004 R5); `meta.count` equals `data.length` (002); and a search with `nextCursor: null` is the last page. Fixtures for the `not-found` and `error` states SHALL be `Error` bodies (`not_found`, `internal_error`). |
| R11 | THE Price component SHALL format API money strings without floating-point arithmetic: `"6336.00"` → `฿6,336`, `"6336.50"` → `฿6,336.50`, `"0.00"` → `฿0`, `"1234567890.99"` → `฿1,234,567,890.99`. A string that doesn't match `^[0-9]+\.[0-9]{2}$` renders "—" and logs a console warning, never `฿NaN`. |
| R12 | WHEN the `/design` page and each of the 11 mockup states are loaded in Chromium at **375×812** and **1280×800**, in both themes, axe-core with the rule tags `wcag2a`, `wcag2aa`, `wcag21a` and `wcag21aa` SHALL report **0 violations** of any impact. That's (1 + 11) × 2 × 2 = **48 scans**. The same holds with each modal open: DateRangePicker, sort Select, and the filters Sheet (at 375 px), in both themes, for 6 more scans. |
| R13 | THE interactive components SHALL work with the keyboard alone, with a visible focus ring (R2b) on every focused control. The tests are: (a) DateRangePicker: Enter opens it and moves focus to the selected check-in, or to the earliest check-in when empty; arrows move by day and Page Up/Down by month; Enter picks the check-in and then the check-out; Esc closes it; and focus returns to the trigger. (b) GuestsStepper: Tab reaches both buttons, and Enter or Space changes the value, which is announced through an `aria-live="polite"` region. Pressing + from 9 to 10 leaves focus on the + button. (c) Select (sort): it opens with Enter or Space, arrows choose, and Enter confirms. (d) Sheet (filters on mobile): opening moves focus inside, Tab stays inside (focus trap), and Esc closes it and returns focus to the "Filters" button. |
| R14 | WHEN each mockup state is shown at 375 px wide, THE page SHALL NOT scroll horizontally (`document.documentElement.scrollWidth` ≤ 375), and every interactive element SHALL be at least **24×24 CSS px**, except links inside a sentence (WCAG 2.2, 2.5.8). Primary controls (Button size `default`, Input, Select trigger) are at least 40 px tall, so they are `h-10` instead of shadcn's default `h-9`. |
| R15 | WHEN `/design` and the mockups load, THE browser SHALL make no request to another origin: fonts and icons are bundled. A Playwright test records every request and fails on any `http` or `https` URL whose origin isn't the page's; `data:` and `blob:` URLs are ignored. |
| R16 | WHEN `npm run build` runs in `web/` on Node 22 with Next.js 15.5 (as in CI), THE "First Load JS" that Next.js reports for `/design/mockups/search` and `/design/mockups/hotel` SHALL be at most **170 kB**. A CI step SHALL read it from the build output, converting `B`, `kB` and `MB`, and fail above the limit or when it can't find the column. (Next.js 16 drops this column; upgrading Next must update the check.) In the prototype, `/design` with Button and Checkbox had a First Load JS of 120 kB. |
| R17 | `scripts/check_spec_tests.py` SHALL also check web tests. A section 8 entry like `` `005 R5: disables days before the earliest check-in` `` must match a `test(…)` or `it(…)` title in `web/src/**/*.test.ts(x)` or `web/e2e/**/*.spec.ts` (skipping `node_modules` and `.next`). The title starts with the spec number and the requirement ID, so 005 R5 and 006 R5 can't be confused. A title built from a template string (`` `005 R12: no axe violations (${state})` ``) matches on its text before the first `${`. A self-test SHALL run the checker on a fixture spec and test file and prove it reports a missing test. Go test checking is unchanged. |

### Edge cases and failure modes

- **Time zones around midnight** (R5a): the earliest check-in is the later of local today and UTC today. In Bangkok (UTC+7) at 01:00 on 2 Jan, local is 2 Jan and UTC is 1 Jan, so 2 Jan is the earliest. In Los Angeles at 20:00 on 1 Jan, UTC is 2 Jan, so 1 Jan is disabled. The test fakes the clock and time zone for both cases.
- **A 30-night stay** is allowed and 31 nights is not (R5b), matching the API's limit.
- **Month and year boundaries:** a stay from 20 Dec to 9 Jan crosses a year. The 30-night count uses calendar days, not 24-hour periods, so daylight-saving changes in the browser's zone can't shift it.
- **Re-opening the picker** with a full range shows that range, and the first click starts a new one.
- **Guests at the limits:** the button is `aria-disabled`, so a press does nothing and focus stays put (R6, R13b).
- **Price inputs:** `" 1500 "` is trimmed and valid, `"1500."` and `"1,500"` are invalid, and `"0"` is valid (a free room is allowed). Both empty means no filter. Min equal to max is valid (R7).
- **Long hotel names** (up to 80 characters in the fixtures) wrap to two lines and are then truncated with an ellipsis, with the full name in `title`. The 375 px width check (R14) covers this.
- **An unrated hotel, an empty description and missing coordinates** each appear in the fixtures (R9).
- **An unknown `?state=` value** shows the default state (R8), not an error.
- **Reduced motion:** with `prefers-reduced-motion: reduce`, the Sheet and Popover open without animation. Tests run with reduced motion, so axe never measures colours mid-transition. The prototype hit exactly this: a theme switch during a colour transition made axe report a 3.01 contrast that wasn't real.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: inputs here are dates (R5, edge cases), guests (R6), prices (R7), and the `state` URL parameter (R8). Each one's empty, malformed, too-long, boundary and repeated cases are stated. A repeated `state` uses the first value, because these are design pages and not the API.
- [x] P4: R16 names the exact command, Node version and pages. R12 to R15 name the browser, viewport sizes, themes and pages. There is no latency requirement, because these pages don't call the API.

### Assumptions

- The pages in 006 and 011 need only the components listed in section 4. 011 may add a few more, such as a form field with an error and a countdown, under these tokens.
- Chromium is enough for automated checks. Safari and Firefox are checked by hand once, recorded in the Outcome.
- The Geist font covers Latin text. Hotel names in the seed are English.

## 6. Design

**Where things live:**

```
web/
  src/app/globals.css             tokens (R1–R3)
  src/app/design/page.tsx         the component gallery (R4)
  src/app/design/mockups/search/page.tsx
  src/app/design/mockups/hotel/page.tsx
  src/components/ui/              shadcn-style primitives
  src/components/roomlock/        product components
  src/lib/limits.ts               guests 1–10, nights 1–30 (R5, R6)
  src/lib/dates.ts                earliestCheckIn(now), isAllowedStay(in, out)
  src/lib/money.ts                formatTHB(s) (R11)
  src/fixtures/                   search.ts, hotel.ts: typed, validated (R10)
  src/**/*.test.ts(x)             Vitest
  e2e/*.spec.ts                   Playwright + axe (R12–R15)
```

**Tokens.** The semantic names follow shadcn/ui, including the ones its components use behind the scenes (`secondary`, `accent` for hover and focus surfaces, `popover`). So shadcn's markup maps onto them, with two changes: `--urgency` is added for "Only N left", and the overlay behind a Sheet uses `--overlay` instead of shadcn's `bg-black/50`, which R1 bans. Hue 250 (a cool slate) is used for neutrals, hue 195 (teal) for the brand, and hue 85 (amber) only for urgency. In shadcn, `accent` is a neutral hover colour, used for ghost-button hover, the focused Select item and the calendar's range days, so here it stays neutral. Values were chosen with the contrast maths below and prototyped on 2026-12-05.

| Token | Light | Dark | Used for |
| --- | --- | --- | --- |
| `--background` | `oklch(1 0 0)` | `oklch(0.17 0.015 250)` | Page |
| `--foreground` | `oklch(0.21 0.02 250)` | `oklch(0.97 0.005 250)` | Body text |
| `--card` / `--card-foreground` | `oklch(1 0 0)` / foreground | `oklch(0.21 0.015 250)` / foreground | Hotel cards |
| `--muted` / `--muted-foreground` | `oklch(0.97 0.005 250)` / `oklch(0.50 0.02 250)` | `oklch(0.25 0.015 250)` / `oklch(0.72 0.015 250)` | Secondary text, sold-out rows |
| `--popover` / `--popover-foreground` | = card | = card | Popover, Select menu, Sheet |
| `--primary` / `--primary-foreground` | `oklch(0.48 0.08 195)` / `oklch(0.99 0 0)` | `oklch(0.75 0.11 195)` / `oklch(0.17 0.015 250)` | Main buttons, links |
| `--secondary` / `--secondary-foreground` | `oklch(0.96 0.01 250)` / foreground | `oklch(0.27 0.015 250)` / foreground | Secondary buttons |
| `--accent` / `--accent-foreground` | `oklch(0.96 0.01 250)` / foreground | `oklch(0.27 0.015 250)` / foreground | Hover and focus surfaces (shadcn's meaning) |
| `--urgency` / `--urgency-foreground` | `oklch(0.95 0.04 85)` / `oklch(0.40 0.09 60)` | `oklch(0.32 0.05 70)` / `oklch(0.88 0.10 85)` | "Only 2 left" |
| `--destructive` / `--destructive-foreground` | `oklch(0.55 0.20 27)` / `oklch(0.99 0 0)` | `oklch(0.70 0.17 25)` / `oklch(0.17 0.015 250)` | Errors |
| `--border` | `oklch(0.90 0.01 250)` | `oklch(0.32 0.015 250)` | Decorative dividers (exempt from R2) |
| `--input` | `oklch(0.62 0.015 250)` | `oklch(0.55 0.015 250)` | Control borders (R2b) |
| `--ring` | = primary | = primary | Focus ring (R2b), always opaque (R1) |
| `--overlay` | `oklch(0.17 0.015 250 / 0.5)` | `oklch(0 0 0 / 0.6)` | Behind an open Sheet (not a text colour, so not in R2) |

**Contrast pairs checked by R2a** (foreground on background):

- `foreground` on `background`, `card`, `muted`, `secondary` and `accent`;
- `muted-foreground` on `background`, `card`, `muted` and `accent`;
- `primary-foreground` on `primary`;
- `primary` on `background`, `card` and `muted` (links);
- `urgency-foreground` on `urgency`;
- `destructive` on `card`;
- `destructive-foreground` on `destructive`;
- `destructive` on `background` (error text).

Ratios computed for every pair on 2026-12-05. Light values:

| Pair | Ratio |
| --- | --- |
| `foreground` on `background` | 17.7 |
| `muted-foreground` on `background` | 6.0 |
| `foreground` on `secondary` / `accent` | 15.8 |
| `muted-foreground` on `accent` | 5.3 |
| `primary-foreground` on `primary` | 6.3 |
| `primary` on `background` / `muted` | 6.3 / 5.7 |
| `urgency-foreground` on `urgency` | 8.2 |
| `destructive-foreground` on `destructive` | 5.2 |
| `destructive` on `background` | 5.4 |
| `input` on `background` / `card` / `muted` (R2b) | 3.6 / 3.6 / 3.3 |

In dark, every text pair is at least 6.0, and `input` on `background` / `card` / `muted` is 3.9 / 3.6 / 3.3. The light `--primary` chroma is 0.08, not 0.10: at 0.10 its red channel is slightly below 0, outside sRGB, and browsers may show a different colour from the one the test measured.

**Contrast maths** (`web/src/lib/contrast.ts`, used only by the R2 test):

1. Convert OKLCH to OKLab: `a = C·cos(H)`, `b = C·sin(H)`.
2. Convert OKLab to linear sRGB with the standard OKLab matrices. Fail if a channel is outside [−0.001, 1.001] (R2's gamut rule); otherwise clamp to [0, 1].
3. Relative luminance: `Y = 0.2126 R + 0.7152 G + 0.0722 B`. The channels are already linear, so no gamma step is needed.
4. Ratio: `(Ymax + 0.05) / (Ymin + 0.05)`.

The test parses the `:root` and dark blocks of `globals.css` with a regular expression. Values must be written as `oklch(L C H)`, which R1's file rules already require.

**Theme selection (R3):**

```css
:root { color-scheme: light dark; /* light values */ }
@media (prefers-color-scheme: dark) { :root { /* dark values */ } }
@theme inline { --color-primary: var(--primary); /* … one line per token */ }
```

Tailwind 4's `dark:` variant already follows `prefers-color-scheme`, so no `@custom-variant` is needed. `color-scheme` makes native scrollbars and form controls follow the theme too. Playwright sets the theme with `colorScheme: 'dark'` emulation before the page loads, never by changing it on an open page. Together with `reducedMotion: 'reduce'`, that means axe never measures colours halfway through a transition (see the edge cases).

**Components.** These are written in shadcn/ui's style: Radix primitive, `cva` variants, `cn()` from `clsx` and `tailwind-merge`, and `data-slot` attributes. They import **per-package Radix modules** (`@radix-ui/react-checkbox`), not the `radix-ui` umbrella package. In the prototype, the umbrella import made the `/design` page's own bundle (the "Size" column) 91.2 kB, against 17 kB with per-package imports, because the whole library ended up in it.

Two deliberate differences from shadcn's defaults: Button `default`, Input and the Select trigger are `h-10` (40 px, R14) instead of `h-9`, and focus rings use `ring-ring` at full opacity instead of `ring-ring/50`, which measured 2.25:1 in light (R2b).

The shadcn CLI fetches components from `ui.shadcn.com`, which the build container can't reach. So components are written from shadcn's documented source by hand, and the code is ours either way. CI never needs the CLI.

| Component | Variants and states shown on `/design` |
| --- | --- |
| Button | default, secondary, outline, ghost, destructive, link · sizes sm, default, lg, icon · disabled · loading (spinner, `aria-busy`) |
| Input, Label | default, with helper text, invalid (R7), disabled |
| Select | closed, open, with a selected value (sort: Best rated, Price low to high, Price high to low) |
| Checkbox | unchecked, checked, disabled (star filters) |
| Popover, Calendar | the building blocks of DateRangePicker |
| Card, Badge, Separator | Badge: default, secondary, urgency ("Only 2 left"), outline ("New") |
| Skeleton | text line, card |
| Alert | default, destructive |
| Sheet | the filters panel on mobile, open from the bottom |
| DateRangePicker | empty, check-in only, full range, at 30 nights (R5); open through its trigger (R4) |
| GuestsStepper | 1 (minus `aria-disabled`), 2, 10 (plus `aria-disabled`) |
| PriceRangeInput | empty, valid, min format error, max < min error (R7) |
| SearchForm | city, dates and guests in one row on desktop, stacked on mobile |
| FiltersPanel | price range, stars 1–5, sort; side panel on desktop, Sheet on mobile |
| HotelCard | rated, unrated ("New"), long name |
| RoomTypeRow | available, only 2 left, sold out, no dates |
| Price, Rating | as R9 and R11 |
| EmptyState, ErrorState | icon, title, one line of help, one action |

**Mockup layout:**

- **Search:**
  - Header: logo, then the SearchForm.
  - Desktop: FiltersPanel on the left (280 px), and results on the right as a sort Select above a list of HotelCards.
  - Mobile: a "Filters" button opens the Sheet.
  - HotelCard: name, city, stars, rating or "New", and "from ฿x for n nights".
- **Hotel:**
  - Name, stars, rating and city, then the description and "View on map".
  - A sticky summary of dates and guests that opens the picker.
  - A list of RoomTypeRows: name, capacity, and either the total price with "Only N left", "Sold out for these dates", or "Add dates to see prices".
  - Room types come in the API's order (004 R9).

**State selection (R8).** `page.tsx` awaits `searchParams` (a Promise in Next 15) and takes `state`. If it's an array, it takes the first element. If the value isn't exactly one of that page's states, it uses the default. `not-found` renders the 404 message inside the mockup with status 200; it never calls `notFound()`. This is a server component, with a client island only for the interactive parts. Each state maps to a fixture and a render branch, and the `loading` state renders the same Skeletons that 006 will use in `loading.tsx`.

**Fixtures (R10).** The TypeScript types for fixtures are written by hand now, and replaced by types generated from OpenAPI in 006. Hand-written types could drift from the contract. R10's test guards against that by validating the *data* with `ajv` (draft 2020-12, the JSON Schema dialect of OpenAPI 3.1) against schemas loaded with `yaml` from `api/openapi.yaml`. The whole OpenAPI document isn't a JSON Schema, and Ajv's strict mode rejects keys like `openapi`. So the test registers it with `ajv.addSchema(doc, 'openapi.yaml')`, with `strict: false` and `ajv-formats` for `date`, and validates against JSON pointers into it, such as `openapi.yaml#/components/schemas/HotelDetail` and `openapi.yaml#/paths/~1hotels~1%7Bid%7D/get/responses/200/content/application~1json/schema`. In a JSON pointer, `/` is written `~1` and the braces are percent-encoded. Unknown formats like `int64` only warn. After the schema check, it checks the rules that tie fields together (R10).

**Money (R11).** `formatTHB(s)` splits on `.` and groups the integer part with a regex (`/\B(?=(\d{3})+(?!\d))/g`). It drops `.00` and keeps any other decimals. No `Number()` is involved, so `"9999999999.99"` keeps every digit.

**CI (Web job, after build):**

1. `npm test` runs Vitest: R1, R2, R5–R7, R9–R11.
2. `npx playwright install --with-deps chromium`, then `npm run e2e` runs Playwright against `next start` (`--trace off`): R12–R15.
3. A First Load JS check reads the `next build` output (R16).
4. Upload `e2e/screenshots/` as an artifact named `mockup-screenshots`: one PNG per state, width and theme, so 11 × 2 × 2 = 44 images.

**`check_spec_tests.py` (R17).** It also collects test titles from `web/**/*.test.ts(x)` and `web/e2e/**/*.spec.ts` with the pattern `(test|it)\(\s*['"\`](\d{3} R\d+:[^'"\`$]*)`, skipping `node_modules` and `.next`. A section 8 entry that starts with `NNN R\d+:` matches a title when they are equal, or when the title came from a template string and the entry starts with the title's text before `${`. `scripts/test_check_spec_tests.py` runs the checker on a fixture spec with one missing test and asserts it is reported.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| shadcn/ui on Radix (chosen) vs MUI or Chakra | We own the code, it's styled with Tailwind, Radix does the accessibility, and it's what Art uses at work | Updates are manual; more files in the repo | shadcn/ui, as decided in the design doc |
| Gallery page `/design` (chosen) vs Storybook | No extra build or tooling, and it's deployed with the app, so recruiters can open it | No per-component isolation or controls | `/design`. Storybook is worth it with many contributors; here there's one |
| Mockups in code (chosen) vs Figma | Can't drift from what ships, are tested for accessibility, and their data is checked against the API | Slower to sketch than drawing | Code. Art reviews screenshots, which is the Figma-review experience without a designer |
| Theme from the OS only (chosen) vs a toggle | Pure CSS, no flash on load, no stored setting | A user can't choose a different theme than their OS | OS only; a toggle can come later |
| Per-package Radix imports (chosen) vs the `radix-ui` umbrella | 17 kB vs 91.2 kB in the prototype | One dependency per primitive | Per-package |
| Fixtures validated against OpenAPI (chosen) vs hand-written fixtures only | Mockups can't show data the contract forbids, or the field combinations that 003 and 004 rule out | A YAML and JSON Schema dependency for tests | Validate |
| Screenshots as artifacts (chosen) vs visual regression tests | No false failures from font rendering differences | A visual change isn't caught automatically | Artifacts now; revisit when the UI is stable (spec 019) |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Unit (scans `web/src`) | `005 R1: no colour is named outside globals.css` |
| R2 | Unit | `005 R2: token pairs meet contrast in both themes`, `005 R2: every token is inside the sRGB gamut` |
| R3 | e2e | `005 R3: theme follows prefers-color-scheme` |
| R4 | e2e | `005 R4: design page shows every component section` |
| R5 | Unit + e2e | `005 R5: earliest check-in is the later of local and UTC today`, `005 R5: stays are limited to 1 to 30 nights`, `005 R5: trigger shows the range and night count` |
| R6 | Unit | `005 R6: guests limits match the OpenAPI contract`, `005 R6: stepper buttons disable at the limits` |
| R7 | Unit | `005 R7: price range validates like the API`, `005 R7: validates on blur, not on each keystroke` |
| R8 | e2e | `005 R8: every mockup state renders with status 200`, `005 R8: unknown, empty, wrong-case and repeated state values` |
| R9 | Unit | `005 R9: null, zero and boundary data display rules` |
| R10 | Unit | `005 R10: fixtures validate against the OpenAPI schemas`, `005 R10: fixtures obey the cross-field rules` |
| R11 | Unit | `005 R11: formats THB without floating point` |
| R12 | e2e | `005 R12: no axe violations` (a template title per page, state, width and theme), `005 R12: no axe violations with a modal open` |
| R13 | e2e | `005 R13: date range picker works with the keyboard`, `005 R13: guests stepper works with the keyboard and keeps focus at the limit`, `005 R13: sort select works with the keyboard`, `005 R13: filters sheet traps focus and restores it` |
| R14 | e2e | `005 R14: no horizontal scroll and targets at least 24px at 375px` |
| R15 | e2e | `005 R15: no request leaves the origin` |
| R16 | CI step | First Load JS check after `next build`; measured values in section 11 |
| R17 | CI step + unit | `scripts/test_check_spec_tests.py` (reports a missing web test, matches a template title); this spec turning Done proves it finds the tests above |

## 9. Tasks

- [ ] PR 1: The test harness (Vitest, Playwright, axe, the CI steps and screenshot artifact, and R17's checker change), the tokens and font (R1–R3), the `ui/` components, and `/design` with them (R4, part of R12–R15). This is the foundation; it has no product components yet.
- [ ] PR 2: Product components, limits, dates and money (R5–R7, R9, R11), fixtures and the two mockup pages (R8, R10), the rest of R12–R15, and the R16 check. Art reviews the screenshot artifact here.
- [ ] After PR 2: record R16's measured sizes and a manual Safari and Firefox check, then write the Outcome.

## 10. Risks and open questions

- **The brand is a guess.** Teal and amber on slate are a reasonable, calm "travel" palette, but nobody designed them. Changing them later is one file (R1), and R2 then re-checks the contrast.
- **The shadcn CLI is blocked in the build container.** The components are written by hand in shadcn's style. If a later `shadcn add` (from a machine with access) differs slightly, the repo's version wins.
- **Hand-written fixture types** exist until 006 generates types from OpenAPI. R10 checks the data, not the types, so a type could be looser than the contract. 006 replaces them.
- **The axe scan counts are large:** (1 + 11) × 2 widths × 2 themes = 48 scans plus 6 with a modal open, at about 0.3 s each in the prototype, so around 20 s in CI. That's acceptable.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

## 12. Interview notes

"We had no designer, so I made the design system the designer. Every colour is a token, and a test computes the WCAG contrast of every token pair straight from the CSS, in both themes. Another test fails the build if anyone writes `text-white` instead of a token. That one exists because the prototype's red button had white text that failed contrast in dark mode. The mockups are real pages built from the real components, and their sample data is validated against our OpenAPI contract, so the design can't show something the API can't return. Each state, including loading, empty, error and 'no rating yet', is scanned by axe and screenshotted at phone and desktop width, and I reviewed the screenshots like a Figma handoff. Building that showed up a couple of traps. Importing Radix through its umbrella package made the page five times bigger. And switching themes on an open page made axe measure colours halfway through a CSS transition."

## 13. Further reading

- [shadcn/ui: theming](https://ui.shadcn.com/docs/theming)
- [Radix Primitives: accessibility](https://www.radix-ui.com/primitives/docs/overview/accessibility)
- [WebAIM: contrast and color accessibility](https://webaim.org/articles/contrast/)
- [WCAG 2.2: target size (minimum)](https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum.html)
- [WAI-ARIA APG: date picker dialog example](https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/examples/datepicker-dialog/)
- [OKLCH in CSS (Evil Martians)](https://evilmartians.com/chronicles/oklch-in-css-why-quit-rgb-hsl)
- [Refactoring UI](https://www.refactoringui.com/)

## Changelog

- 2026-12-05: Draft created. Tokens, contrast maths, components and the axe scan were prototyped in a copy of `web/` before writing. The prototype switched themes with a `data-theme` attribute; the spec uses `prefers-color-scheme` instead, which is pure CSS. The prototype found three traps, now in the design: a hard-coded `text-white` that failed contrast in dark mode (R1), the Radix umbrella import making the page 5× bigger, and axe measuring mid-transition colours.
- 2026-12-05: Independent review (19 findings: 1 blocker, 11 should-fix, 7 nits, all fixed). `accent` now keeps shadcn's meaning as a neutral hover colour, with a new `urgency` token, plus `secondary`, `popover` and `overlay`. State counts corrected to 11 (48 scans, 44 screenshots), and open modals are scanned too. Focus rings are opaque and every token is in the sRGB gamut. The stepper stays focusable at its limits. The fixture test also checks the rules that tie fields together. Ajv setup and the checker's template-string matching are spelled out. R7, R8 and R9 state timing, exact copy, case and zero values. R14 has the inline-link exception and R16 the units and Next version.
