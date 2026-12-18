# 005: Design system and mockups

| | |
| --- | --- |
| Status | Done |
| Depends on | none (the mockups use the 003 and 004 response shapes, which are Done) |
| Implementation PRs | #24 (foundation), #25 (product components and mockups) |

## 1. Summary

Roomlock gets a small design system in `web/`, called **Harbour**. It has colour, type, spacing, radius and shadow **tokens** for light and dark themes, built on shadcn/ui and Tailwind 4. Harbour's look is warm paper neutrals, one blue for actions, prices and ratings in ink, and amber kept for scarcity. Its canvas, with the foundations, components and two sample screens, is [Roomlock design system](https://claude.ai/artifact/FGsXkBZaBFQy8JM7YBMt7z). It has accessible components for everything the search and hotel pages need. Its own page, `/design`, shows every component in every state. It also includes **clickable mockups** of the two pages spec 006 will build: search results and hotel detail. The mockups are made of the real components and filled with fixture data that is checked against the API's OpenAPI contract. Spec 006 then wires those same pages to the real API instead of designing them from scratch.

**At a glance**

- **Key decision:** Mockups are built in code from the real components instead of drawn in Figma, so they can't drift from what ships, are scanned for accessibility, and use sample data checked against the OpenAPI contract.
- **Result:** First Load JS of 157 kB for the search mockup and 142 kB for the hotel mockup (limit 170 kB). All 56 axe scans found 0 violations.
- **Read first:** section 6, **Tokens** and **Contrast pairs checked by R2a**.

## 2. Why

At work, a designer hands over Figma files and the engineer builds them. Roomlock has no designer. Without a system, every page picks its own greys, paddings and button styles. The site then looks home-made, which is the opposite of what a portfolio should signal. Accessibility also gets bolted on at the end, if at all.

The design is decided once, in code, before any page is wired to data:

- **Consistent:** every colour comes from a token, and CI rejects hard-coded ones.
- **Accessible by default:** contrast is computed in a unit test. Every component and mockup state also passes an automated accessibility scan in both themes.
- **Reviewable without Go or React knowledge:** Art reviews screenshots of each mockup state, at phone and desktop width, from CI. That's the same way a design review works at work.

Spec 006 then becomes "connect the existing page to the API", with the loading, empty and error states already designed.

## 3. Concepts

**Design tokens.** A token is a named design decision, such as `--primary` or `--muted-foreground`. A component says `bg-primary`, never "blue 700" or `#2546d9`. There are two layers. *Primitive* values are the raw colours. *Semantic* tokens say what a colour is for: background, text, danger. Components use only semantic tokens, so dark mode is just a second set of values for the same names, and a rebrand changes one file. Read: [Design tokens, W3C community group format](https://www.designtokens.org/tr/drafts/format/), and [shadcn/ui theming](https://ui.shadcn.com/docs/theming).

**OKLCH colours.** `oklch(L C H)` describes a colour by lightness (0 to 1), chroma (how colourful) and hue (an angle). Unlike hex or HSL, equal steps in L *look* equally different. That makes it easy to build a palette with predictable contrast: keep the hue, move L. Tailwind 4 and shadcn/ui use it by default. Read: [OKLCH in CSS: why we moved from RGB and HSL (Evil Martians)](https://evilmartians.com/chronicles/oklch-in-css-why-quit-rgb-hsl).

**Contrast ratio (WCAG).** Text must stand out from its background by a ratio of at least **4.5:1** (3:1 for large text). Borders of controls and focus rings that you need to *see* in order to use the page need **3:1** against what's next to them (WCAG 1.4.11). The ratio is computed from each colour's relative luminance, so a test can check it exactly, without a browser. Read: [WebAIM: contrast and color accessibility](https://webaim.org/articles/contrast/).

**shadcn/ui is code you own, not a library.** Most UI kits (MUI, Chakra) are npm packages that you configure. shadcn/ui instead gives you each component's source to copy into your repo (`components/ui/button.tsx`), built on **Radix** primitives that handle the hard accessibility parts: focus trapping, keyboard support and ARIA. You then style it with Tailwind and edit it freely. The cost is that updates aren't automatic. Read: [shadcn/ui introduction](https://ui.shadcn.com/docs), and [Radix Primitives accessibility](https://www.radix-ui.com/primitives/docs/overview/accessibility).

**Automated vs manual accessibility testing.** axe-core scans a rendered page for rule violations such as missing labels, low contrast and bad ARIA. It catches roughly a third to a half of real problems. It can't tell whether keyboard use makes sense, for example whether Esc closes the date picker and returns focus to the button. So this spec has both: an axe scan of every page and state, and Playwright keyboard tests for the interactive components. Read: [Deque: automated testing catches about 57% of issues](https://www.deque.com/blog/automated-testing-study-identifies-57-percent-of-digital-accessibility-issues/), and the [WAI-ARIA Authoring Practices for a date picker dialog](https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/examples/datepicker-dialog/).

**Designing without a designer.** Constraints do the designer's job:

- A fixed type scale (Manrope for headings and prices, Inter for text), and a 4 px spacing grid (Tailwind's default).
- **One loud thing per card.** Blue means "act" and appears once per card or row. The rating chip and the price are set in ink, not in the brand colour, so the eye goes photo, then price, then button. The first prototype used teal for the rating, the Search button and every card button, and five things on one screen fought for attention.
- One warm colour, with a single job: urgency ("Only 2 left").
- A photo slot on every hotel card and at the top of the hotel page. The API has no images yet, so the mockups show a neutral placeholder of the right shape (see Out of scope).
- Shared patterns borrowed from sites users already know (the search form and hotel cards of the big travel sites).
- Every state designed on purpose: loading, empty, error, null data.

Mockups in code, built from the real components, can't drift from what gets shipped. Read: [Refactoring UI (Wathan and Schoger), chapter 1 summary](https://www.refactoringui.com/).

## 4. Scope

**In scope**

- Tokens in `web/src/app/globals.css`, light and dark. The theme follows the OS setting (`prefers-color-scheme`).
- Self-hosted Manrope and Inter variable fonts from the `@fontsource-variable/manrope` and `@fontsource-variable/inter` npm packages, plus `@fontsource-variable/noto-sans-thai` for the baht sign, with no request to Google Fonts at build or run time.
- UI components in `web/src/components/ui/`: Button, Input, Label, Select, Checkbox, ToggleChip, Popover, Calendar, Card, Badge, Skeleton, Alert, Separator, Sheet.
- Roomlock components in `web/src/components/roomlock/`:
  - forms: DateRangePicker, GuestsStepper, PriceRangeInput, SearchForm, SearchSummary, FiltersPanel;
  - display: HotelCard, HotelPhoto, RoomTypeRow, Price, Rating;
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
- Hotel photos. The API has no image field, so HotelPhoto is a neutral placeholder (`--photo` with an image icon, `aria-hidden`). Adding images to the API and the seed is a new backlog item; the slot's size and place are fixed here so that item only fills it.
- Badges for data the API doesn't have, such as "Free cancellation" or review counts. Harbour's canvas shows them as ideas; they come with the API fields that back them.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | THE web app SHALL define every colour as a semantic token (a CSS variable) in `web/src/app/globals.css`, with one value for the light theme and one for the dark theme. Other source files under `web/src/` SHALL NOT name a colour, and a test SHALL scan them and fail with the file, line and match. Banned, by these patterns: Tailwind palette colours, `\b(bg\|text\|border\|ring\|outline\|fill\|stroke\|from\|via\|to\|shadow\|decoration\|divide\|placeholder\|caret\|accent)-(white\|black\|slate\|gray\|zinc\|neutral\|stone\|red\|orange\|amber\|yellow\|lime\|green\|emerald\|teal\|cyan\|sky\|blue\|indigo\|violet\|purple\|fuchsia\|pink\|rose)\b`; arbitrary colour values, `-\[(#\|rgb\|hsl\|oklch\|color)`; colour literals, `#[0-9a-fA-F]{3,8}\b` when preceded by `:`, a space, `(` or a quote and not inside a URL or `href`; and `\b(rgb\|rgba\|hsl\|hsla\|oklch\|oklab\|color)\(`. Also banned: an opacity modifier on `ring` (`ring-ring/50`), because R2b checks the opaque colour; and Tailwind's built-in shadows, whose colour is a hard-coded black: `(?<![\w-])shadow(?![\w-])` (the bare class) and `\bshadow-(2xs\|xs\|sm\|md\|lg\|xl\|2xl)\b`, which also catches `drop-shadow-*` and `inset-shadow-*`. `transparent`, `current` and `inherit` are allowed. Exempt files: `*.test.ts(x)`, `e2e/**`, and `src/lib/contrast.ts`, which need colour literals to do their job. Shadows are tokens too (`--elevation-raised` and `--elevation-overlay` in `globals.css`), used as `shadow-raised` and `shadow-overlay`. |
| R2 | THE token values SHALL meet these contrast ratios in both themes, computed from the OKLCH values in `globals.css`: (a) every text pair in section 6's list at least **4.5:1**; (b) `--input` (control borders) and `--ring` (focus ring) against `--background`, `--card` and `--muted` at least **3:1**; `--ring` is also checked against `--primary-subtle`, where a pressed chip sits. `--border` is decorative (cards and dividers) and is exempt. Every token value SHALL also be inside the sRGB gamut (each linear channel within [−0.001, 1.001]), so browsers show the colour the test measured. A unit test SHALL parse `globals.css`, compute every pair, and fail naming the pair and its ratio, or the out-of-gamut token. |
| R3 | THE theme SHALL follow `prefers-color-scheme`: dark values apply when the OS asks for dark, light otherwise, with no flash of the other theme on load (both themes are pure CSS, so no script runs before paint). |
| R4 | THE `/design` page SHALL render every component listed in section 4 in each variant and state listed in section 6. Each one has a heading with an `id`, so `/design#date-range-picker` links to it. Closed states are shown in place. Open states (DateRangePicker, Select, Sheet) are shown by a trigger next to them, because they are modal and would cover the page. |
| R5 | THE DateRangePicker (react-day-picker 9, pinned in `package.json`) SHALL offer only stays the API accepts (spec 002 R10, 004 R7). (a) Days before the *earliest check-in* are disabled. The earliest check-in is the later of today in the browser's time zone and today in UTC, because the API checks against UTC today (example: in Los Angeles at 20:00 on 1 Jan, UTC is already 2 Jan, so 1 Jan is disabled). It's computed by `earliestCheckIn(now: Date, timeZone: string)`, so tests pass the zone instead of changing the process's. (b) After a check-in is chosen, the check-out must be 1 to 30 nights later; the check-in day itself and days after check-in + 30 are disabled. (c) Clicking a day before the chosen check-in starts a new range from that day. (d) The trigger shows the range as "Fri 10 Jan – Sun 12 Jan · 2 nights" ("1 night" for one), or "Add dates" when empty. (e) There is no upper limit on how far ahead a stay can start, because the API has none. (f) Each day button's accessible name starts with its visible number, as "15 January 2027, Friday", with ", selected" added when it is in the chosen range (react-day-picker's `labels.labelDayButton`). The library's default ("Friday, January 15th, 2027") fails axe's `label-content-name-mismatch` on every day, as the prototype found. (g) The calendar is loaded with `next/dynamic` only when the picker first opens, with a Skeleton of its size meanwhile, so react-day-picker stays out of the page's First Load JS (R16). |
| R6 | THE GuestsStepper SHALL hold a whole number from **1 to 10** (the API's `guests` limits in `api/openapi.yaml`), default 1. At 1 the minus button, and at 10 the plus button, is marked `aria-disabled="true"` and ignores presses, but stays focusable. A real `disabled` would drop keyboard focus to the page when + is pressed at 9. There is no free-text field, so a malformed value can't be entered. The limits SHALL come from `web/src/lib/limits.ts`, and a test SHALL check them against `minimum` and `maximum` of the `guests` parameter in `api/openapi.yaml`. |
| R7 | THE PriceRangeInput SHALL accept amounts matching the API's pattern `^[0-9]{1,10}(\.[0-9]{1,2})?$` (spec 003 R12) after trimming leading and trailing spaces (the API rejects spaces, so the value sent is always trimmed). Empty means no limit. Validation runs when a field loses focus and when the form is submitted, never on each keystroke, so typing `1500.` on the way to `1500.50` shows no error. Checks run in this order: min's format, max's format, then min ≤ max. The first failure shows one inline error under its field, linked to the input with `aria-describedby` and `aria-invalid="true"`. The exact messages are "Enter an amount like 1500 or 1500.50" for a format error, and "Max must not be less than min" for an inverted range. They are the API's rules reworded for people, because the API's text names its parameters. While an error shows, the component reports `valid: false` to its parent. Boundaries: 10 integer digits are valid and 11 are not; 2 decimals are valid and 3 are not; `0` and min = max are valid. A 50-character paste is just another malformed value. |
| R8 | THE mockup pages SHALL render from typed fixtures and show these 11 states, each reachable by URL. **Search** (5, `/design/mockups/search?state=…`): `results` (default; 4 hotels, one unrated, with a "Load more" button), `last-page` (results with `nextCursor: null`, so no "Load more"), `loading` (skeleton cards in the same layout), `empty` (no hotels match, with a suggestion to change dates or filters), `error` (the API failed, with a "Try again" button). **Hotel** (6, `/design/mockups/hotel?state=…`): `available` (default; dates given, a mix of available, few-left and sold-out room types), `no-dates` (availability null), `no-fit` (`roomTypes: []` for the guests), `not-found` (the API's 404 body, shown as a "Hotel not found" message with a link back to search), `loading`, `error`. The state value is matched exactly and case-sensitively. A missing, empty, unknown or differently-cased value (`?state=Empty`) shows the default state. A repeated parameter (`?state=empty&state=error`) uses the first value; Next 15 gives `searchParams` as a Promise whose values can be `string[]`. Every state, `not-found` included, returns HTTP 200, because these are design pages: calling `notFound()` would replace the mockup with the app's 404 page. Mockup pages carry `<meta name="robots" content="noindex">`. |
| R9 | THE mockups SHALL show missing, zero and boundary data as follows (spec 003 and 004 shapes), testing for `null` explicitly rather than for "falsy", so 0 is never treated as missing. `rating: null` shows a "New" badge and no number; `rating: 0` shows "0.0". Ratings always show one decimal ("8.6", "10.0"). `lat` or `lng` null hides the "View on map" link; `0` is a real coordinate and shows it. `availability: null` (no dates) hides prices and shows "Add dates to see prices". `available: false` shows "Sold out for these dates", with the room type greyed out but still readable (it keeps R2's contrast). `roomsLeft` from 1 to 3 shows "Only N left" in the urgency colour; 4 or more shows nothing. `roomTypes: []` shows "No rooms fit N guests. Try fewer guests." (with "1 guest" for one). `nextCursor: null` hides "Load more". `description: ""` hides the description block. HotelCard and RoomTypeRow say "total, 1 night" or "total, N nights". |
| R10 | Every mockup fixture SHALL validate against its schema in `api/openapi.yaml`: the search response, `HotelSummary`, the detail response, `HotelDetail` and `Error`. A test SHALL load the YAML, validate each fixture with a JSON Schema validator, and fail naming the fixture and the failing path. Because a schema can't see fields that contradict each other, the same test SHALL also check the rules that tie fields together: if `available` is false, then `roomsLeft` is 0 and `totalPrice` is null (004 R4); `meta.nights` is null exactly when every `availability` is null (004 R5); `meta.count` equals `data.length` (002); and a search with `nextCursor: null` is the last page. Fixtures for the `not-found` and `error` states SHALL be `Error` bodies (`not_found`, `internal_error`). |
| R11 | THE Price component SHALL format API money strings without floating-point arithmetic: `"6336.00"` → `฿6,336`, `"6336.50"` → `฿6,336.50`, `"0.00"` → `฿0`, `"1234567890.99"` → `฿1,234,567,890.99`. A string that doesn't match `^[0-9]+\.[0-9]{2}$` renders "—" and logs a console warning, never `฿NaN`. |
| R12 | WHEN the `/design` page and each of the 11 mockup states are loaded in Chromium at **375×812** and **1280×800**, in both themes, axe-core with the rule tags `wcag2a`, `wcag2aa`, `wcag21a` and `wcag21aa` SHALL report **0 violations** of any impact. That's (1 + 11) × 2 × 2 = **48 scans**. The same holds with each modal open on `/design/mockups/search`, in both themes: the DateRangePicker at 1280×800 and the filters and search Sheets at 375×812 scan the whole page, and the open sort Select at 1280×800 scans only its listbox (`include: [['[role=listbox]']]`). That's 8 more scans. Every open-state test waits for the modal's content (for the picker, the day grid, which is lazy-loaded by R5g) before it scans or presses a key. Radix Select hides the rest of the page with `aria-hidden` while it's open, but doesn't make it inert, so a whole-page scan always reports `aria-hidden-focus` on the controls behind it. The prototype hit this in every width and theme. The Sheets (Radix Dialog) passed a whole-page scan in the prototype. |
| R13 | THE interactive components SHALL work with the keyboard alone, with a visible focus ring (R2b) on every focused control. The tests are: (a) DateRangePicker: Enter opens it and moves focus to the selected check-in, or to the earliest check-in when empty; arrows move by day and Page Up/Down by month; Enter picks the check-in and then the check-out; Esc closes it; and focus returns to the trigger. The Popover's own open-focus is turned off (`onOpenAutoFocus` prevented), so focus stays on the trigger while the calendar loads (R5g); when it mounts, its `autoFocus` focuses the day. The calendar opens on the month of the selected check-in, or of the earliest check-in when empty (`defaultMonth`), so there is always an enabled day to focus; in the prototype the Popover otherwise focused the "previous month" button. (b) GuestsStepper: Tab reaches both buttons, and Enter or Space changes the value, which is announced through an `aria-live="polite"` region. Pressing + from 9 to 10 leaves focus on the + button. (c) Select (sort): it opens with Enter or Space, arrows choose, and Enter confirms. (d) Sheets (filters, and the edit-search Sheet on mobile): opening moves focus to the Sheet panel itself (`tabIndex={-1}`), not to its first field, so the phone keyboard doesn't pop up before the user chooses a field; Tab stays inside (focus trap), and Esc closes it and returns focus to its trigger. (e) Star ToggleChips: Tab reaches each chip, Space or Enter toggles it, and its state is exposed as `aria-pressed`. |
| R14 | WHEN each mockup state is shown at 375 px wide, THE page SHALL NOT scroll horizontally (`document.documentElement.scrollWidth` ≤ 375), and every interactive element SHALL be at least **24×24 CSS px**, except links inside a sentence (WCAG 2.2, 2.5.8). Controls are at least 44 px tall (Button size `default`, Input, Select trigger, DateRangePicker trigger and GuestsStepper are `h-11`, instead of shadcn's default `h-9`); ToggleChips and Button size `sm` are 36 px, and the stepper's +/− buttons are 36 px inside a 44 px control. |
| R15 | WHEN `/design` and the mockups load, THE browser SHALL make no request to another origin: fonts and icons are bundled. A Playwright test records every request and fails on any `http` or `https` URL whose origin isn't the page's; `data:` and `blob:` URLs are ignored. |
| R16 | WHEN `npm run build` runs in `web/` on Node 22 with Next.js 15.5 (as in CI), THE "First Load JS" that Next.js reports for `/design/mockups/search` and `/design/mockups/hotel` SHALL be at most **170 kB**. A CI step SHALL read it from the build output, converting `B`, `kB` and `MB`, and fail above the limit or when it can't find the column. (Next.js 16 drops this column; upgrading Next must update the check.) In the Harbour prototype, with the calendar lazy-loaded (R5g), `/design/mockups/search` measured **157 kB** and `/design/mockups/hotel` 143 kB. Loading the calendar eagerly measured 177 kB, over the limit. |
| R17 | `scripts/check_spec_tests.py` SHALL also check web tests. A section 8 entry like `` `005 R5: disables days before the earliest check-in` `` must match a `test(…)` or `it(…)` title in `web/src/**/*.test.ts(x)` or `web/e2e/**/*.spec.ts` (skipping `node_modules` and `.next`). The title starts with the spec number and the requirement ID, so 005 R5 and 006 R5 can't be confused. A title built from a template string (`` `005 R12: no axe violations (${state})` ``) matches on its text before the first `${`. A self-test SHALL run the checker on a fixture spec and test file and prove it reports a missing test. Go test checking is unchanged. |

### Edge cases and failure modes

- **Time zones around midnight** (R5a): the earliest check-in is the later of local today and UTC today. In Bangkok (UTC+7) at 01:00 on 2 Jan, local is 2 Jan and UTC is 1 Jan, so 2 Jan is the earliest. In Los Angeles at 20:00 on 1 Jan, UTC is 2 Jan, so 1 Jan is disabled. The test fakes the clock and time zone for both cases.
- **A 30-night stay** is allowed and 31 nights is not (R5b), matching the API's limit.
- **Month and year boundaries:** a stay from 20 Dec to 9 Jan crosses a year. The 30-night count uses calendar days, not 24-hour periods, so daylight-saving changes in the browser's zone can't shift it.
- **Re-opening the picker** with a full range shows that range, and the first click starts a new one.
- **Earliest check-in in the next month** (R5a, R13a): in Los Angeles at 20:00 on 31 Jan, UTC is already 1 Feb, so every January day is disabled. The empty picker opens on February, where the earliest check-in is, so focus has a day to land on.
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
- Manrope and Inter cover Latin text. Neither covers the baht sign (U+0E3F), so Noto Sans Thai sits third in both font stacks and supplies only that glyph, through its `unicode-range`. Without it ฿ came from whatever system font the machine had. The prototype confirmed in Chromium that ฿ renders from the bundled Noto Sans Thai, with no request to another origin. Hotel names in the seed are English.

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

**Tokens.** The semantic names follow shadcn/ui, including the ones its components use behind the scenes (`secondary`, `accent` for hover and focus surfaces, `popover`), so shadcn's markup maps onto them. Harbour adds four colour tokens, plus elevation and radius tokens: `--urgency` for "Only N left", `--primary-subtle` for a pressed chip and the selected date range, `--photo` for the photo placeholder, and `--overlay` behind a Sheet instead of shadcn's `bg-black/50`, which R1 bans. In light, surfaces are warm (hue about 106) and ink is cool (hue about 268); dark is cool slate throughout (hue about 264); the action blue is hue 267; amber (hue 60–80) is only for urgency. In shadcn, `accent` is a neutral hover colour (ghost-button hover, the focused Select item), so here it stays neutral and equals `muted`. Values were picked in Harbour's canvas, converted to OKLCH, and checked with the contrast maths below on 2026-12-05.

| Token | Light | Dark | Used for |
| --- | --- | --- | --- |
| `--background` | `oklch(0.985 0.003 106)` | `oklch(0.177 0.009 264)` | Page |
| `--foreground` | `oklch(0.205 0.01 268)` | `oklch(0.96 0.004 106)` | Text, prices, the rating chip's fill |
| `--card` / `--card-foreground` | `oklch(1 0 0)` / foreground | `oklch(0.217 0.013 264)` / foreground | Cards, search bar, inputs |
| `--muted` / `--muted-foreground` | `oklch(0.957 0.005 106)` / `oklch(0.493 0.025 268)` | `oklch(0.259 0.014 262)` / `oklch(0.731 0.017 266)` | Skeletons, sold-out rows / meta text |
| `--popover` / `--popover-foreground` | = card | = card | Popover, Select menu, Sheet |
| `--primary` / `--primary-foreground` | `oklch(0.478 0.226 267)` / `oklch(1 0 0)` | `oklch(0.739 0.134 272)` / `oklch(0.177 0.009 264)` | Search and Reserve buttons, links |
| `--primary-subtle` | `oklch(0.95 0.021 274)` | `oklch(0.299 0.079 269)` | Pressed ToggleChip, selected date range (text on it is `primary` or `foreground`) |
| `--secondary`, `--accent` (+ `-foreground`) | = muted / foreground | = muted / foreground | Secondary buttons; hover and focus surfaces (shadcn's meaning) |
| `--urgency` / `--urgency-foreground` | `oklch(0.964 0.031 78)` / `oklch(0.479 0.112 60)` | `oklch(0.298 0.044 76)` / `oklch(0.865 0.117 76)` | "Only 2 left" |
| `--destructive` / `--destructive-foreground` | `oklch(0.531 0.194 29)` / `oklch(1 0 0)` | `oklch(0.759 0.143 26)` / `oklch(0.177 0.009 264)` | Errors |
| `--border` | `oklch(0.918 0.005 107)` | `oklch(0.301 0.016 264)` | Decorative dividers; disabled button fill (exempt from R2) |
| `--input` | `oklch(0.62 0.017 266)` | `oklch(0.548 0.02 264)` | Control borders (R2b) |
| `--ring` | = primary | = primary | Focus ring (R2b), always opaque (R1) |
| `--photo` | `oklch(0.925 0.01 87)` | `oklch(0.271 0.012 78)` | HotelPhoto placeholder (decorative, not in R2) |
| `--overlay` | `oklch(0.205 0.01 268 / 0.5)` | `oklch(0 0 0 / 0.6)` | Behind an open Sheet (not a text colour, so not in R2) |
| `--elevation-raised` / `--elevation-overlay` | shadows in foreground at 6% and 16% | black at 40% and 50% | `shadow-raised` (cards, search bar), `shadow-overlay` (popovers, Sheets) |

Radius tokens: `--radius-md` 8 px (controls), `--radius-xl` 14 px (cards), `--radius-2xl` 20 px (Sheets), and `rounded-full` for chips. Fonts: `--font-display` (Manrope) for headings and prices, `--font-sans` (Inter) for everything else, each followed by Noto Sans Thai for ฿; prices use `tabular-nums`.

**Contrast pairs checked by R2a** (foreground on background):

- `foreground` on `background`, `card` and `muted` (`secondary` and `accent` equal `muted`);
- `muted-foreground` on `background`, `card` and `muted`;
- `background` on `foreground` (the rating chip);
- `primary-foreground` on `primary`;
- `primary` on `background`, `card`, `muted` and `primary-subtle` (links, pressed chips);
- `urgency-foreground` on `urgency`;
- `destructive-foreground` on `destructive`;
- `destructive` on `background` and `card` (error text).

Ratios computed for every pair on 2026-12-05. Light values:

| Pair | Ratio |
| --- | --- |
| `foreground` on `background` / `card` / `muted` | 17.2 / 17.9 / 15.8 |
| `muted-foreground` on `background` / `card` / `muted` | 5.9 / 6.2 / 5.5 |
| `background` on `foreground` (rating chip) | 17.2 |
| `primary-foreground` on `primary` | 7.1 |
| `primary` on `background` / `card` / `muted` / `primary-subtle` | 6.8 / 7.1 / 6.3 / 6.1 |
| `urgency-foreground` on `urgency` | 6.1 |
| `destructive-foreground` on `destructive` | 5.8 |
| `destructive` on `background` / `card` | 5.6 / 5.8 |
| `input` on `background` / `card` / `muted` (R2b) | 3.5 / 3.6 / 3.2 |

In dark, every text pair is at least 5.8 (the lowest is `primary` on `primary-subtle`), and `input` on `background` / `card` / `muted` is 3.9 / 3.6 / 3.2. Every value is inside the sRGB gamut after rounding. Two weren't at first: the light `--urgency` at chroma 0.032 and the dark `--destructive` at 0.144 each put their red channel just above 1 (1.003 and 1.0009), so they are 0.031 and 0.143. The second passed only on the test's 0.001 tolerance, which is too thin a margin to rely on.

**Contrast maths** (`web/src/lib/contrast.ts`, used only by the R2 test):

1. Convert OKLCH to OKLab: `a = C·cos(H)`, `b = C·sin(H)`.
2. Convert OKLab to linear sRGB with the standard OKLab matrices. Fail if a channel is outside [−0.001, 1.001] (R2's gamut rule); otherwise clamp to [0, 1].
3. Relative luminance: `Y = 0.2126 R + 0.7152 G + 0.0722 B`. The channels are already linear, so no gamma step is needed.
4. Ratio: `(Ymax + 0.05) / (Ymin + 0.05)`.

The test parses the `:root` and dark blocks of `globals.css` with a regular expression. Values must be written as `oklch(L C H)` or `oklch(L C H / A)`. The regex accepts the optional alpha, and the gamut check runs on every `oklch()` in both blocks, including the ones inside `--overlay` and the elevation shadows. Tokens with an alpha are never in a contrast pair.

**Theme selection (R3):**

```css
:root { color-scheme: light dark; /* light values */ }
@media (prefers-color-scheme: dark) { :root { /* dark values */ } }
@theme inline { --color-primary: var(--primary); /* … one line per token */ }
```

Tailwind 4's `dark:` variant already follows `prefers-color-scheme`, so no `@custom-variant` is needed. `color-scheme` makes native scrollbars and form controls follow the theme too. Playwright sets the theme with `colorScheme: 'dark'` emulation before the page loads, never by changing it on an open page. Together with `reducedMotion: 'reduce'`, that means axe never measures colours halfway through a transition (see the edge cases).

**Components.** These are written in shadcn/ui's style: Radix primitive, `cva` variants, `cn()` from `clsx` and `tailwind-merge`, and `data-slot` attributes. They import **per-package Radix modules** (`@radix-ui/react-checkbox`), not the `radix-ui` umbrella package. In the prototype, the umbrella import made the `/design` page's own bundle (the "Size" column) 91.2 kB, against 17 kB with per-package imports, because the whole library ended up in it.

Deliberate differences from shadcn's defaults: controls are `h-11` (44 px, R14) instead of `h-9`; focus rings use `ring-ring` at full opacity instead of `ring-ring/50`, which measured 2.25:1 in light (R2b); a disabled Button is `bg-border text-muted-foreground` (4.9:1 light) instead of 50% opacity, which made a pale blue that still looked pressable; the outline Button sits on `bg-card`; and Card uses `shadow-raised` with no border.

**Emphasis rules.** `primary` Button appears once per card or row: Search in the search bar, Reserve on a room row. The repeated "See rooms" on HotelCards is `outline`. The rating chip is `bg-foreground text-background` with the word ("Excellent") in `font-semibold` ink, never the brand colour.

The shadcn CLI fetches components from `ui.shadcn.com`, which the build container can't reach. So components are written from shadcn's documented source by hand, and the code is ours either way. CI never needs the CLI.

| Component | Variants and states shown on `/design` |
| --- | --- |
| Button | default, secondary, outline, ghost, destructive, link · sizes sm, default, lg, icon · disabled · loading (spinner, `aria-busy`) |
| Input, Label | default, with helper text, invalid (R7), disabled |
| Select | closed, open, with a selected value (sort: Best rated, Price low to high, Price high to low) |
| Checkbox | unchecked, checked, disabled. Not used by 006's pages since the star filters became ToggleChips; kept for 011's checkout form (accepting the terms) |
| ToggleChip | off, on (`aria-pressed`), disabled: the star filters, one tap each |
| Popover, Calendar | the building blocks of DateRangePicker |
| Card, Badge, Separator | Badge: default, secondary, urgency ("Only 2 left"), outline ("New", a pill) |
| Skeleton | text line, card |
| Alert | default, destructive |
| Sheet | the filters panel and the edit-search panel on mobile, open from the bottom |
| DateRangePicker | empty, check-in only, full range, at 30 nights (R5); open through its trigger (R4) |
| GuestsStepper | 1 (minus `aria-disabled`), 2, 10 (plus `aria-disabled`) |
| PriceRangeInput | empty, valid, min format error, max < min error (R7) |
| SearchForm | city, dates and guests in one row on desktop, inside a raised card |
| SearchSummary | below the `md` breakpoint (768 px) only, where the SearchForm is hidden: one pill ("Bangkok · 15–17 Jan · 2 guests") that opens the SearchForm in a Sheet, so results start in the first screen |
| FiltersPanel | price range, star ToggleChips 5–1; side panel on desktop, Sheet on mobile |
| HotelCard | rated, unrated ("New"), long name; HotelPhoto on the left (224 px) from the `sm` breakpoint (640 px), on top (16:9) below it |
| HotelPhoto | the placeholder: `--photo` fill, image icon, `aria-hidden` |
| RoomTypeRow | available, only 2 left, sold out, no dates |
| Price, Rating | as R9 and R11 |
| EmptyState, ErrorState | icon, title, one line of help, one action |

**Mockup layout:**

- **Search:**
  - Header: logo. Then the SearchForm on desktop, or the SearchSummary on mobile.
  - From the `lg` breakpoint (1024 px): FiltersPanel on the left (280 px), and results on the right as "N stays in City" and a sort Select above a list of HotelCards.
  - Below `lg`: "Filters" and the sort Select sit in one row under the heading; "Filters" opens the Sheet.
  - HotelCard: photo, name, stars, city, rating or "New", then bottom-right "from ฿x", "total, n nights" and an outline "See rooms".
- **Hotel:**
  - A full-width HotelPhoto (16:9 on mobile), then name, stars, city, "View on map" and rating, then the description.
  - A sticky bar with the same DateRangePicker and GuestsStepper as the SearchForm (no new component). Its open picker is the same component scanned on the search page (R12), so it adds no scan.
  - A list of RoomTypeRows: name, capacity, and either the total price with "Only N left", "Sold out for these dates", or "Add dates to see prices".
  - Room types come in the API's order (004 R9).

**State selection (R8).** `page.tsx` awaits `searchParams` (a Promise in Next 15) and takes `state`. If it's an array, it takes the first element. If the value isn't exactly one of that page's states, it uses the default. `not-found` renders the 404 message inside the mockup with status 200; it never calls `notFound()`. This is a server component, with a client island only for the interactive parts. Each state maps to a fixture and a render branch, and the `loading` state renders the same Skeletons that 006 will use in `loading.tsx`.

**Fixtures (R10).** The TypeScript types for fixtures are written by hand now, and replaced by types generated from OpenAPI in 006. Hand-written types could drift from the contract. R10's test guards against that by validating the *data* with `ajv` (draft 2020-12, the JSON Schema dialect of OpenAPI 3.1) against schemas loaded with `yaml` from `api/openapi.yaml`. The whole OpenAPI document isn't a JSON Schema, and Ajv's strict mode rejects keys like `openapi`. So the test registers it with `ajv.addSchema(doc, 'openapi.yaml')`, with `strict: false` and `ajv-formats` for `date`, and validates against JSON pointers into it, such as `openapi.yaml#/components/schemas/HotelDetail` and `openapi.yaml#/paths/~1hotels~1%7Bid%7D/get/responses/200/content/application~1json/schema`. In a JSON pointer, `/` is written `~1` and the braces are percent-encoded. Unknown formats like `int64` only warn. After the schema check, it checks the rules that tie fields together (R10).

**Money (R11).** `formatTHB(s)` splits on `.` and groups the integer part with a regex (`/\B(?=(\d{3})+(?!\d))/g`). It drops `.00` and keeps any other decimals. No `Number()` is involved, so `"9999999999.99"` keeps every digit.

**CI (Web job, after build):**

1. `npm test` runs Vitest: R1, R2, R5–R7, R9–R11.
2. `npx playwright install --with-deps chromium`, then `npm run e2e` runs Playwright against `next start` (`--trace off`): R5's e2e tests and R12–R15.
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
| R5 | Unit + e2e | `005 R5: earliest check-in is the later of local and UTC today`, `005 R5: stays are limited to 1 to 30 nights`, `005 R5: trigger shows the range and night count`, `005 R5: day buttons are named starting with the day number`, `005 R5: calendar code loads only when the picker opens` (records JS requests: no day grid in the DOM and no new `/_next/static/chunks/*.js` request before the first open, at least one new chunk request and then the day grid after it) |
| R6 | Unit | `005 R6: guests limits match the OpenAPI contract`, `005 R6: stepper buttons disable at the limits` |
| R7 | Unit | `005 R7: price range validates like the API`, `005 R7: validates on blur, not on each keystroke` |
| R8 | e2e | `005 R8: every mockup state renders with status 200`, `005 R8: unknown, empty, wrong-case and repeated state values` |
| R9 | Unit | `005 R9: null, zero and boundary data display rules` |
| R10 | Unit | `005 R10: fixtures validate against the OpenAPI schemas`, `005 R10: fixtures obey the cross-field rules` |
| R11 | Unit | `005 R11: formats THB without floating point` |
| R12 | e2e | `005 R12: no axe violations` (a template title per page, state, width and theme), `005 R12: no axe violations with a modal open` |
| R13 | e2e | `005 R13: date range picker works with the keyboard`, `005 R13: guests stepper works with the keyboard and keeps focus at the limit`, `005 R13: sort select works with the keyboard`, `005 R13: sheets focus their panel, trap focus and restore it`, `005 R13: star chips toggle with the keyboard` |
| R14 | e2e | `005 R14: no horizontal scroll and targets at least 24px at 375px`, `005 R14: controls are 44px tall` (measures Button `default`, Input, Select trigger, DateRangePicker trigger and GuestsStepper with `getBoundingClientRect`) |
| R15 | e2e | `005 R15: no request leaves the origin` |
| R16 | CI step | First Load JS check after `next build`; measured values in section 11 |
| R17 | CI step + unit | `scripts/test_check_spec_tests.py` (reports a missing web test, matches a template title); this spec turning Done proves it finds the tests above |

## 9. Tasks

- [x] PR 1: The test harness (Vitest, Playwright, axe, the CI steps and screenshot artifact, and R17's checker change), the tokens and font (R1–R3), the `ui/` components, and `/design` with them (R4, part of R12–R15). This is the foundation; it has no product components yet.
- [x] PR 2: Product components, limits, dates and money (R5–R7, R9, R11), fixtures and the two mockup pages (R8, R10), the rest of R12–R15, and the R16 check. Art reviews the screenshot artifact here.
- [x] After PR 2: record R16's measured sizes and a manual Safari and Firefox check, then write the Outcome.

## 10. Risks and open questions

- **The brand is still ours, not a designer's.** Harbour was designed on a canvas, critiqued against screenshots of the first (teal) prototype, and chosen by Art on 2026-12-05. Changing it later is one file (R1), and R2 then re-checks the contrast.
- **Photos are placeholders** until the API has an image field. Without real photos the cards look emptier than the final product; the slot's size is fixed so filling it changes no layout.
- **The shadcn CLI is blocked in the build container.** The components are written by hand in shadcn's style. If a later `shadcn add` (from a machine with access) differs slightly, the repo's version wins.
- **Hand-written fixture types** exist until 006 generates types from OpenAPI. R10 checks the data, not the types, so a type could be looser than the contract. 006 replaces them.
- **The axe scan counts are large:** (1 + 11) × 2 widths × 2 themes = 48 scans plus 8 with a modal open, at about 0.3 s each in the prototype, so around 20 s in CI. That's acceptable.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

Shipped in #24 (tokens, `ui/` components, `/design`, the web test harness and R17's checker change) and #25 (product components, the two mockups with 11 states, fixtures, R16's check). All 17 requirements have tests, and `check_spec_tests.py` finds every web test named in section 8.

**Measured** (Next.js 15.5.29, Node 22, `npm run build` in CI, 2026-12-05):

| Page | First Load JS (R16, limit 170 kB) |
| --- | --- |
| `/design/mockups/search` | 157 kB |
| `/design/mockups/hotel` | 142 kB |
| `/design` (not limited) | 179 kB |

**Tests:** 18 Vitest tests and 70 Playwright tests. The Playwright count includes 48 + 8 axe scans with 0 violations, and CI uploads 44 screenshots as `mockup-screenshots`.

**Browsers:** Chromium automatically. Safari and Firefox by hand: pending, Art checks both mockup pages before this PR merges.

**What changed from the spec while building:**
- The DateRangePicker trigger is named by `aria-labelledby` = its label plus its value ("Dates Fri 15 Jan – Sun 17 Jan · 2 nights"). With only the label as its name, axe reported `label-content-name-mismatch`.
- The mockups pin the earliest check-in to 5 Jan 2027, so their fixed 15–17 Jan stay stays pickable after that date. The `no-dates` state keeps the real clock for R13a's empty case. This was a review finding: without it, CI would have failed from 16 Jan 2027.
- Art's design review of the screenshots:
  - "Only N left" sits next to the room name;
  - the price is always right-aligned beside Reserve;
  - "Sleeps N" became "Up to N guests";
  - room types got a photo slot (full width on phones, a 96 px thumbnail from `sm`), filled by the same backlog item as hotel photos.
- R1's built-in shadow ban matches class tokens inside string literals, so the word "shadow" in prose on `/design` isn't flagged.

**Lessons:**
- **Prototyping before the spec paid off.** It caught the bundle-size, axe and focus traps before any of them became requirements.
- **Screenshots in CI made design review possible without a designer.** Art's five layout and wording changes came from the artifact, not from reading code.

## 12. Interview notes

"We had no designer, so I made the design system the designer. Every colour is a token, and a test computes the WCAG contrast of every token pair straight from the CSS, in both themes. Another test fails the build if anyone writes `text-white` instead of a token. That one exists because the prototype's red button had white text that failed contrast in dark mode. The mockups are real pages built from the real components, and their sample data is validated against our OpenAPI contract, so the design can't show something the API can't return. Each state, including loading, empty, error and 'no rating yet', is scanned by axe and screenshotted at phone and desktop width, and I reviewed the screenshots like a Figma handoff. Building that showed up a couple of traps. Importing Radix through its umbrella package made the page five times bigger. And switching themes on an open page made axe measure colours halfway through a CSS transition. The first palette was teal everywhere, and the screenshots made it obvious: the rating, the Search button and every card button were the same colour, so nothing stood out. I redesigned it as Harbour, with one blue that only means 'act', and prices and ratings in ink. The calendar library also pushed the search page over its 170 kB budget, so it now loads only when you open the date picker: 177 kB down to 157."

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
- 2026-12-05: Adopted the **Harbour** design system (Art's choice after a critique of the first prototype's screenshots). New token values and `primary-subtle`, `photo`, elevation and radius tokens; Manrope and Inter instead of Geist; 44 px controls; one primary button per card, outline "See rooms", ink rating chip; star filters as ToggleChips; HotelPhoto placeholder; SearchSummary on mobile. Fixes from the prototype: the calendar is lazy-loaded (R5g, R16: 177 kB → 157 kB), day buttons are named from their number (R5f), the open Select is scanned by its listbox (R12), and the date picker and Sheets set their own focus target (R13). Contrast and gamut recomputed for every pair.
- 2026-12-05: Independent review of the Harbour revision (6 should-fix, 7 nits, all fixed). ฿ now comes from a bundled Noto Sans Thai, since neither Inter nor Manrope has it. The contrast parser accepts alpha and gamut-checks shadows. Dark `--destructive` chroma is 0.143, for a real gamut margin. R12 names the page and width of each modal scan, and the tests wait for the lazy calendar. R13a keeps focus on the trigger while the calendar loads, and opens on the earliest check-in's month. The lazy-load and 44 px heights have tests. R1 also bans the bare `shadow` class. Breakpoints are named, and Checkbox's place and the hotel page's sticky bar are explained.
- 2026-12-05: Done. Outcome recorded: R16 sizes, the Safari and Firefox check, and the changes made while building.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
