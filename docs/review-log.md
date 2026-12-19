# Review log

Every finding from the independent AI review, one row each, so patterns across PRs are visible. The reviewer appends its findings here at the end of every review (see [CONTRIBUTING.md](../CONTRIBUTING.md#learning-from-review-findings)). [`scripts/review_patterns.py`](../scripts/review_patterns.py) reads this table in CI: it fails the build on a malformed row (bare `other`, unknown category, severity or rule) and warns when a pattern repeats.

- **severity:** `blocker`, `should-fix` or `nit`, as the reviewer rated it.
- **category:** one from the [fixed list](../CONTRIBUTING.md#finding-categories), or `other: <suggested-name>` when none fits. Never force a finding into a category that doesn't fit.
- **rule?:** the [prevention rule](../CONTRIBUTING.md#prevention-rules) that now guards against this, such as `P1`, or `-` for none yet.
- A review with no findings gets one row with category `none`, so the log also shows which PRs were reviewed.

Backfill note: spec 002 (#10) and its code (#6) were written before independent reviews existed (#14), so they have no rows. Rows for #13 to #18 come from the review comments linked in each PR. PR #19's row was found by a test, not the reviewer; it's logged because it's the same pattern.

<!-- review-log:start -->
| PR | spec | severity | category | summary | fix | rule? |
| --- | --- | --- | --- | --- | --- | --- |
| #13 | 003 | should-fix | input-validation | Cursor `k` value never validated; a forged cursor reached Postgres and caused a 500 | R11 validates `k` format and `id >= 1` before any query | P2 |
| #13 | 003 | should-fix | spec-accuracy | Risks section wrongly said only an admin price edit can move a hotel under a price sort | Section 10 corrected | - |
| #13 | 003 | should-fix | reproducibility | R16 performance target didn't name its filter values, so it couldn't be re-measured | R16 gives exact parameters | P4 |
| #13 | 003 | nit | api-contract | Cursor fingerprint's canonical form left some cases open | Fingerprint built after defaults and normalization | - |
| #13 | 003 | nit | api-contract | OpenAPI rules for `minRating` didn't match R12 | OpenAPI pattern aligned | - |
| #13 | 003 | nit | null-handling | `stars` nil vs empty slice behaved differently | Never an empty non-nil slice (R13) | P3 |
| #13 | 003 | nit | input-validation | `cursor` parameter had no length limit | Max 256 characters | P2 |
| #15 | 003 | nit | input-validation | `stars=4&stars=5` silently used only 4 | Repeated parameter is a 400; R12 updated | P2 |
| #15 | 003 | nit | input-validation | Unknown sort value would silently sort by rating | Repository errors; SQL lists every order | P2 |
| #15 | 003 | nit | input-validation | `stars=4, 5` with a space is rejected | Kept strict on purpose, test added | P2 |
| #15 | 003 | nit | test-robustness | Tests could panic instead of failing | Fixed | - |
| #15 | 003 | nit | docs-trail | Spec didn't link the implementation PR | Linked | P5 |
| #15 | 003 | nit | missing-edge-test | R4 test had no hotel failing only `minPrice` | Case added | - |
| #15 | 003 | nit | spec-accuracy | "002 tests unchanged" overstated; the test table changed type | Wording corrected in the PR | - |
| #16 | 003 | nit | missing-edge-test | A searcher that didn't fill the sort key produced an unusable cursor, and a test passed on it | `Page` refuses; test round-trips the cursor | - |
| #16 | 003 | nit | input-validation | `Limit` 0 set by hand could crash `Page` | Falls back to the default page size | P2 |
| #16 | 003 | nit | input-validation | `limit` or `cursor` sent twice used the first value | Any repeated parameter is a 400; R12 updated | P2 |
| #16 | 003 | nit | test-robustness | A test check ran after the trimming it was meant to verify | Checks the raw rows first | - |
| #16 | 003 | nit | missing-edge-test | No handler test for an invalid `limit` | Added | - |
| #16 | 003 | nit | spec-accuracy | The spec's cursor sketch was out of date | Updated to match the code | - |
| #18 | 004 | blocker | spec-sql-mismatch | R10 (search and detail agree) was false once a price filter is used; proven with a real query | R10 limited to searches without price filters | P1 |
| #18 | 004 | blocker | spec-sql-mismatch | R9 room-type order disagreed with the design's `ORDER BY` | R9 reworded to match the SQL, test case added | P1 |
| #18 | 004 | should-fix | spec-accuracy | R7 pointed at validation messages that no longer exist | R7 lists its rules | - |
| #18 | 004 | should-fix | input-validation | Order of checks between R6 and R7 undefined | R6 sets the order | P2 |
| #18 | 004 | should-fix | input-validation | Empty values (`checkIn=`) not covered | Empty counts as not given | P2 |
| #18 | 004 | should-fix | other: design-gap | `guests` without dates had no place in the design | `parseGuests` split from the dates | - |
| #18 | 004 | should-fix | null-handling | Without dates `rooms_left` is SQL NULL and can't scan into an int; every request would 500 | `COALESCE(min_free, 0)` | P3 |
| #18 | 004 | should-fix | input-validation | R3 "whole number" too loose (`+1`, `007`) | Strict pattern plus int64 bound | P2 |
| #18 | 004 | should-fix | reproducibility | R14 performance target couldn't be reproduced exactly | Exact inputs given | P4 |
| #18 | 004 | should-fix | spec-accuracy | R12 contradicted "unknown parameters are ignored" | R12 covers only this endpoint's parameters | - |
| #18 | 004 | nit | api-contract | Trailing-slash 404 body differs from the JSON `not_found` | Documented; JSON 404s noted for 017 | - |
| #18 | 004 | nit | docs-trail | "Depends on" listed 002 only | Now 002, 003 | - |
| #18 | 004 | nit | docs-trail | Where R10 is tested was described three ways | One description | - |
| #18 | 004 | nit | api-contract | OpenAPI path `id` had no maximum | `maximum` added | - |
| #18 | 004 | nit | api-contract | OpenAPI `availability` used `oneOf` with null | Nullable object type | - |
| #18 | 004 | nit | missing-edge-test | Shared links with past dates not covered | Edge case added (400, web reloads without dates) | - |
| #18 | 004 | nit | spec-accuracy | Section 6 misdescribed what the prototype's SUM added | Corrected | - |
| #19 | 004 | blocker | spec-sql-mismatch | Spec SQL `base_price::text` kept the name, so `ORDER BY base_price` sorted text (found by `TestDetail_R9_RoomTypeOrder`, not the reviewer) | Alias `base_price_text`; spec Changelog | P1 |
| #19 | 004 | - | none | Light review: no high-confidence findings | - | - |
| #20 | - | - | none | Light review: no high-confidence findings | - | - |
| #22 | 005 | blocker | spec-accuracy | `--accent` (amber, urgency only) clashed with shadcn's hover, Select and Calendar use; `--secondary`/`--popover`/overlay tokens missing | `accent` neutral, new `urgency`, `secondary`, `popover`, `overlay` tokens with R2 pairs | - |
| #22 | 005 | should-fix | spec-accuracy | State count was 11, not 12; scans 48 and screenshots 44, not 56/48 | Counts corrected in R8, R12, CI and risks | - |
| #22 | 005 | should-fix | other: accessibility | shadcn `ring-ring/50` focus ring is 2.25:1 in light; R2b checked only the opaque token | R1 bans opacity on `ring`; design uses opaque rings | - |
| #22 | 005 | should-fix | missing-edge-test | Modal open states can't stay on `/design`; open picker, Select and Sheet never axe-scanned | Opened via triggers (R4); 6 extra scans with modals open (R12) | - |
| #22 | 005 | should-fix | other: accessibility | Disabling the focused stepper button at a limit drops focus to body | `aria-disabled` instead of `disabled`; R13b checks focus stays | - |
| #22 | 005 | should-fix | api-contract | Schema check let fixtures with contradictory fields through; section 7 overclaimed | R10 adds cross-field rules from 003/004; wording fixed | - |
| #22 | 005 | should-fix | test-robustness | Ajv2020 strict throws on the full OpenAPI doc; pointer escaping not stated | `strict: false`, `addSchema` with escaped JSON pointers | - |
| #22 | 005 | should-fix | test-robustness | R17 exact match missed template-string titles, scanned node_modules, had no self-test | Prefix match before `${`, skips build dirs, self-test script | - |
| #22 | 005 | should-fix | test-robustness | R1 hex regex false positives; contrast.ts and test files needed exemptions | Exact regexes and an exemption list in R1 | - |
| #22 | 005 | should-fix | input-validation | `?state=` repeated, case and array rules not in R8; not-found status unclear | R8 states first value, exact case, 200 for every state | P2 |
| #22 | 005 | should-fix | input-validation | R7 validation timing, exact UI strings, digit and decimal boundaries missing | Validate on blur and submit; exact copy; boundaries listed | P2 |
| #22 | 005 | should-fix | null-handling | rating 0 and lat 0 falsy, rating format, empty roomTypes copy, night plural unstated | R9 tests null explicitly and gives every string | P3 |
| #22 | 005 | nit | missing-edge-test | Exact axe tags not listed | Tags listed in R12 | - |
| #22 | 005 | nit | other: accessibility | Light primary outside sRGB gamut; test clamps, browser may map differently | Chroma 0.08; R2 gamut rule | - |
| #22 | 005 | nit | missing-edge-test | earliestCheckIn needed a timeZone parameter; calendar focus target and library not named | Parameter added; focus target and react-day-picker 9 named | - |
| #22 | 005 | nit | spec-accuracy | R14 lacked the inline-link exception; shadcn h-9 vs 40 px | Exception added; h-10 noted as a deliberate difference | - |
| #22 | 005 | nit | reproducibility | R16 units, Next 16 drops the column, Size vs First Load figures mixed | Units, Next 15.5 pin and figures clarified | P4 |
| #22 | 005 | nit | other: accessibility | `color-scheme` property not set | `color-scheme: light dark` in the theme CSS | - |
| #22 | 005 | nit | spec-accuracy | R15 data:/blob: URLs; prototype used data-theme, not the media query | Ignored in R15; Changelog says so | - |
| #22 | 005 | should-fix | spec-accuracy | Harbour revision: Assumptions said ฿ renders from Inter; neither bundled font has U+0E3F | Bundled Noto Sans Thai third in both stacks; verified in Chromium | - |
| #22 | 005 | should-fix | test-robustness | Contrast parser format excluded `--overlay` alpha and the oklch values inside elevation shadows | Regex accepts `/ A`; gamut check covers every oklch(); alpha tokens out of pairs | - |
| #22 | 005 | should-fix | reproducibility | R12 modal scans didn't name page and width for picker and Select | Search page at 1280×800 for both; Sheets at 375×812 | - |
| #22 | 005 | should-fix | missing-edge-test | Lazy calendar: focus while loading and axe/keyboard tests racing the load undefined | Focus stays on trigger until mount; tests wait for the day grid | - |
| #22 | 005 | should-fix | missing-edge-test | No stated way to prove the calendar loads only on open; R5 missing from CI e2e list | Request-recording test described; R5 added to CI step 2 | - |
| #22 | 005 | should-fix | missing-edge-test | 44 px control heights stated in R14 but untested | `005 R14: controls are 44px tall` test | - |
| #22 | 005 | nit | spec-accuracy | Dark `--destructive` in gamut only by the 0.0001 margin of the tolerance | Chroma 0.143 | - |
| #22 | 005 | nit | spec-accuracy | Tokens paragraph: "adds four" omitted elevation and radius; hue wording wrong for light ink | Reworded | - |
| #22 | 005 | nit | test-robustness | R1 shadow ban missed the bare `shadow` class | Pattern added; drop and inset shadows named | - |
| #22 | 005 | nit | other: scope-creep | Checkbox kept though star filters became ToggleChips | Kept with a reason (011 terms checkbox) | - |
| #22 | 005 | nit | reproducibility | Mobile/desktop switches had no named breakpoints | md, sm and lg named per component | - |
| #22 | 005 | nit | missing-edge-test | Picker could open on a fully disabled month (earliest check-in next month) | Opens on the earliest check-in's month; edge case added | - |
| #22 | 005 | nit | spec-accuracy | Hotel page's sticky dates-and-guests bar unnamed and unscanned | Reuses DateRangePicker and GuestsStepper; covered by the search page scan | - |
| #24 | 005 | should-fix | test-robustness | Spec-test checker let a longer plan entry match a shorter template-title prefix, so a missing test could pass | Match only the title prefix against the entry; self-test case added | - |
| #24 | 005 | should-fix | missing-edge-test | Self-test's node_modules fixture sat where the checker never looks, so the skip was untested | Fixtures moved under web/src/node_modules and web/e2e/.next | - |
| #24 | 005 | should-fix | test-robustness | R15 font check used document.fonts.check(), which passes when no face of the family exists | Asserts a loaded Noto Sans Thai face; mutation-checked by dropping the import | - |
| #25 | 005 | should-fix | test-robustness | Mockup pickers used the real clock while showing a fixed 15–17 Jan 2027 stay, so the R13a test and the mockup break after that date | Mockups pin earliest check-in to 5 Jan 2027 (no-dates keeps the real clock); R13a also runs with the clock at 1 Mar 2027 | - |
| #25 | 005 | should-fix | test-robustness | CI build step piped into tee without pipefail, so a failed next build showed green | Build step runs with shell: bash (-eo pipefail) | P7 |
| #27 | 006 | should-fix | other: timezone-handling | Date objects crossing the RSC boundary shift the URL day west of UTC (R6) | Only YYYY-MM-DD strings cross; e2e in America/Los_Angeles | P8 |
| #27 | 006 | should-fix | spec-sql-mismatch | aria-live heading inside keyed Suspense is remounted, so the count is never announced (R8) | Persistent announcer outside the boundary | - |
| #27 | 006 | should-fix | spec-accuracy | Heading n = hotels shown but rendered on the server, can't follow Load more (R8/R14) | h1 rendered by the client ResultsList | - |
| #27 | 006 | should-fix | spec-sql-mismatch | router.refresh in a transition never shows the skeleton on Try again (R11) | ErrorState swaps to the skeleton while isPending | - |
| #27 | 006 | should-fix | spec-sql-mismatch | React cache() keys objects by reference; getHotel(id, q) makes 2 calls (R15) | loadHotel takes only strings and does R17's retry | P1 |
| #27 | 006 | should-fix | spec-sql-mismatch | Home page is pre-rendered at build, so popular-city dates freeze (R22) | await connection(); test compares with server clock | - |
| #27 | 006 | should-fix | missing-edge-test | Filter and form controls don't re-sync from the URL on back/forward (R13) | Controls keyed by canonical URL; back test added | - |
| #27 | 006 | should-fix | null-handling | Missing guests: shown and linked value undefined across search and hotel pages | Absent guests = 1 everywhere (R4, R7, R15) | P3 |
| #27 | 006 | should-fix | input-validation | Out-of-range/malformed URL guests and stale dates in stepper/picker undefined | Stepper shows 1; R17 bar starts empty | P2 |
| #27 | 006 | should-fix | test-robustness | Fake API can't produce filter 400, Load-more failure+retry, page 2; only-005-fixtures claim untrue | Badfilter, Flaky rows; e2e.ts fixtures validated | - |
| #27 | 006 | should-fix | test-robustness | no-fit test URL repeats guests, so first value 2 is used and no-fit isn't reached | R23 URLs written in full | - |
| #27 | 006 | should-fix | test-robustness | /__calls read-and-clear races under fullyParallel | Log filtered by city tag or path, never cleared | - |
| #27 | 006 | nit | spec-accuracy | Component prop changes understated | Each component's new props listed in Scope | - |
| #27 | 006 | nit | input-validation | loadMore trusts the client's search object; thrown action unhandled | Picks R4 keys, caps cursor, client catches throws | P2 |
| #27 | 006 | nit | input-validation | Mobile Sheet invalid price, no-op apply, stray stars values unspecified | Stated in R13 with a test | P2 |
| #27 | 006 | nit | spec-accuracy | Back to results breaks R4's guests rule and carries stale dates | R20 follows R4, drops rejected dates | - |
| #27 | 006 | nit | naming-style | hotels vs stays mixed despite one-vocabulary claim | Real pages say hotels everywhere | - |
| #27 | 006 | nit | spec-accuracy | Headings for empty/invalid/error states and skeleton city unspecified | Each state's h1 stated | - |
| #27 | 006 | nit | spec-accuracy | No-JS search claim untrue | Assumption reworded | - |
| #27 | 006 | nit | spec-accuracy | Stack job is the fourth job; missing Playwright install and DATABASE_URL | Fixed in section 6 | - |
| #27 | 006 | nit | docs-trail | openapi-fetch and server-only not pinned | Pinned in Scope | - |
| #27 | 006 | nit | api-contract | stars forwarding shape ambiguous | Sent as a string array, serialised stars=4,5 | - |
| #27 | 006 | nit | test-robustness | Fixed 2027 dates in tests will be in the past within weeks | Relative dates; mock checks today | - |
| #27 | 006 | nit | missing-edge-test | R23 drops modal-open, loading and Load-more-error scans | Added: 72 scans | - |
| #27 | 006 | nit | missing-edge-test | No mock for invalid id / invalid other field; no-fit fixture has another id | Rows added; id rewritten; other field unit-tested | - |
| #27 | 006 | nit | input-validation | 400 with non-JSON body: invalid or error undefined | R3: error | P2 |
| #27 | 006 | nit | spec-sql-mismatch | Popular-city seed claim unverified; not-found.tsx and titles missing | Seed counts pasted; tree and titles added | P1 |
| #28 | 006 | should-fix | missing-edge-test | FiltersSide kept its first values in refs, so a new URL showed old filters or merged them back | Remounted by a key of its starting values | - |
| #28 | 006 | should-fix | missing-edge-test | SortSelect was uncontrolled, so Back/Forward didn't update the shown sort | Keyed by its value | - |
| #30 | 006 | none | none | Light review of the home and search pages: no high-confidence findings | - | - |
| #31 | 006 | none | none | Light review of the hotel page: no high-confidence findings | - | - |
| #32 | 006 | none | none | Light review of the stack CI job and measure_pages.sh: no high-confidence findings | - | - |
| #33 | - | nit | other: js-prototype-keys | `state in DETAILS` on the hotel mockup would also match inherited keys like `toString` | Not reachable: mockupState() whitelists the states; no change | - |
| #34 | 006 | none | none | Light review of the Done docs and the check_spec_tests.py apostrophe fix: no high-confidence findings | - | - |
| #35 | 007 | blocker | spec-accuracy | Deployer applied namespace and RBAC it can't create (cluster scope, escalation guard); Role missed Middlewares and pods/log | deploy/cluster/ applied by bootstrap only; Role lists Middlewares and pods/log | - |
| #35 | 007 | blocker | other: deploy-ordering | Nothing seeded a fresh database, so the first deploy's smoke test would fail and roll back | New R24: seed -if-empty Job after migrations | - |
| #35 | 007 | blocker | spec-sql-mismatch | Reseed at 20:00 UTC with 90 days from the UTC date left today+89 uncovered for 20 hours a day | Reseed generates 91 days; R20 states the UTC basis | - |
| #35 | 007 | blocker | spec-accuracy | rollout undo returns to the previous ReplicaSet, not the last good commit; no previous version on a first deploy | Rollback re-applies the live commit from an annotation; first deploy fails without rollback | - |
| #35 | 007 | blocker | other: concurrency | Workflow-level group would queue or cancel main runs; deploys could land out of order | Per-commit CI group on main; deploy skips when its commit is an ancestor of the live one | - |
| #35 | 007 | should-fix | spec-accuracy | R5 'no other tag' contradicted the fire drill's missing tag | R5 excepts the drill | - |
| #35 | 007 | should-fix | other: security | Concepts claimed the deployer can't read Secrets, but a pod it creates can mount them | Stated honestly; rotation covers the DB password | - |
| #35 | 007 | should-fix | test-robustness | Several checks (R17, R18, R20, R21) can't run or can't fail correctly with the deployer credential | verify-staging.sh modes: smoke, deployer, admin | - |
| #35 | 007 | should-fix | missing-edge-test | Stable-IDs check would reseed on every deploy | Runs in admin mode only, from a Job created from the CronJob | - |
| #35 | 007 | should-fix | spec-accuracy | Traefik redirectScheme sends 301 for GET, not 308 | R13 accepts a permanent redirect (301 or 308) | - |
| #35 | 007 | should-fix | spec-accuracy | Ingress hard-coded the production issuer while the edge case said staging issuer first | Bootstrap proves issuance with a throwaway staging certificate; Ingress uses production | - |
| #35 | 007 | should-fix | spec-accuracy | envFrom can't build DATABASE_URL; base64 passwords break URLs | Secret holds a hex password and a full database-url key | - |
| #35 | 007 | should-fix | other: deploy-ordering | Migrate Job retried 6 times by default and its name collided on re-runs | backoffLimit 0, activeDeadlineSeconds 180, run ID in the name | - |
| #35 | 007 | should-fix | missing-edge-test | R7's test deployed from a branch that has no images and would leave the schema dirty | failing-migration drill on main with a migrate goto to a missing version | - |
| #35 | 007 | should-fix | other: security | Nothing limited which branches can use the staging Environment | Environment accepts main only, checked in R16 | - |
| #35 | 007 | should-fix | spec-accuracy | GHCR packages can't be made public before their first push | publish lands in PR 2, before the first deploy | - |
| #35 | 007 | should-fix | input-validation | Path filters didn't say what happens for workflows, scripts or nested .md files | Filter table with globs; unmatched files run everything | P2 |
| #35 | 007 | should-fix | spec-accuracy | R1 omitted gitleaks from the checks that run | R1 lists it | - |
| #35 | 007 | should-fix | reproducibility | Wall time, cache state and what counts as a web PR were undefined | Defined under R4 and in R2 | P4 |
| #35 | 007 | should-fix | spec-accuracy | Splitting the web job breaks the old required check names, blocking PR 1 | Art switches to CI ok just before merging PR 1 | - |
| #35 | 007 | nit | missing-edge-test | Nothing proved secrets encryption at rest | Admin check on k3s secrets-encrypt status | - |
| #35 | 007 | nit | spec-accuracy | Second bootstrap run could change the OS via apt, contradicting 'change nothing' | R22 limited to k3s, cert-manager and Kubernetes objects | - |
| #35 | 007 | nit | spec-accuracy | Memory sentence ignored the rollout peak | Peak of about 1,664 Mi stated; R21 measured at rest | - |
| #35 | 007 | nit | other: graceful-shutdown | Web preStop and grace period unstated; Node exits on SIGTERM without draining | Stated, with why the 5 s pause covers it | - |
| #35 | 007 | nit | test-robustness | Search page returns 200 with an error state, so 200 alone proves nothing | Probe also requires a hotel link | - |
| #35 | 007 | nit | docs-trail | Status mismatch with BACKLOG, dated 90-day certificate claim, no IPv6 in R14 | Status In review, lifetime wording, IPv6 named | P5 |
| #42 | 007 | should-fix | test-robustness | Change-filter step piped into tee without pipefail, so a crashing script would skip every job and CI ok would pass | `shell: bash` (pipefail) and a check that outputs were written | P7 |
| #43 | 007 | none | none | Light review of images, manifests, bootstrap and verify scripts: no high-confidence findings | - | - |
| #45 | 007 | none | none | Light review of the deploy job, deploy.sh, probe, kubectl installer and drill workflow: no high-confidence findings | - | - |
| #48 | 007 | none | none | Light review of the API waiting for the database at startup: no high-confidence findings | - | - |
| #51 | - | - | none | No findings (/code-review low) | - | - |
| #52 | - | - | none | No findings (/code-review low) | - | - |
| #53 | - | should-fix | other: workflow-idempotency | SKILL.md Step 3.3 gates security review on code-review marker instead of checking agy-security-review independently | Step 3.3 now checks `agy-code-review` and `agy-security-review` markers independently | - |
| #53 | - | should-fix | input-validation | post_review.py forwards short commit SHAs verbatim to GitHub reviews API causing HTTP 422 | Added `resolve_commit_id()` to validate 40-char SHAs and resolve abbreviated SHAs against PR head | - |
| #54 | 007 | - | none | Light review of staging environment main-only policy check: no findings | - | - |
| #57 | 020 | blocker | spec-accuracy | PR 2 updates api/openapi.yaml without syncing web schema/fixtures, breaking main CI and blocking staging deploy | PR 2 now regenerates `schema.ts` and the fixtures with no UI change; rollout section rewritten | - |
| #57 | 020 | should-fix | spec-accuracy | HotelPhoto design uses absolute inset-0 img without adding relative overflow-hidden to the slot div | Slot div gains `relative overflow-hidden` | - |
| #57 | 020 | should-fix | spec-accuracy | HotelPhoto onError-only fallback misses pre-hydration SSR 404s and stale failed state on photo.url change (R13) | Failure keyed to the URL (`failedUrl`) and also checked on mount (`complete && naturalWidth === 0`) | - |
| #57 | 020 | nit | reproducibility | R7 omits the warm-up request count required by P4 | R7 states 5 uncounted warm-up requests | P4 |
| #57 | 020 | nit | spec-accuracy | PerkBadges design omits how sold-out room rows grey badges (R14) while preserving R16 contrast | PerkBadges takes `muted` and uses `text-muted-foreground` on `bg-secondary`, no opacity | - |
| #65 | 020 | - | none | Light code review of spec 020 PR 2 (API photos, from-room perks, OpenAPI 0.5.0, schema/fixtures): no findings | - | - |
| #66 | 020 | should-fix | missing-edge-test | Hotel fixture had no room type without perks (R17), and the R14 test never checked a row with no badges or the page without dates | Added the City Twin room with neither perk; R14 now checks it has no badges and the same right edge, and checks perks without dates (gating badges on dates fails the test) | - |
| #68 | 008 | blocker | input-validation | Go `encoding/json` silently coerces raw invalid UTF-8 bytes to U+FFFD, so `decodeJSONObject` would accept invalid UTF-8 passwords with 201 instead of 400 (R4) | Added `utf8.Valid(bodyBytes)` check in step (2) / `decodeJSONObject` before decoding; aligned R4 and Edge cases and noted lone `\uD800` surrogate replacement | P2 |
| #68 | 008 | should-fix | spec-accuracy | R10 says `RequireAuth` returns 401 on any failure, contradicting line 88, section 6.4 and OpenAPI which return 500 on DB errors | Qualified R10 to return 401 on auth/session failures and 500 `internal_error` on unexpected Postgres errors | - |
| #68 | 008 | should-fix | spec-accuracy | R7 says `POST /auth/logout` always clears cookie and returns 204, contradicting line 88 and OpenAPI which return 500 with no `Set-Cookie` on DB errors | Qualified R7 to return 500 with no `Set-Cookie` on DB delete failure, and stated logout requires no `Content-Type` or body | - |
| #68 | 008 | should-fix | input-validation | R4/6.3/6.4 leave missing/null/wrong-type JSON fields and repeated `Content-Type` unspecified, and name Go `TrimSpace` (Unicode) instead of ASCII-only trim | Specified repeated `Content-Type` rejection at step (1), wrong JSON types at step (2), missing/`null` fields at steps (3)/(4), and `strings.Trim(raw, " \t\r\n")` | P2 |
| #68 | 008 | should-fix | other: design-gap | Background cleanup goroutine waits on signal `ctx` before `run` returns, which deadlocks if `server.Serve` fails early | Derived child `cleanupCtx` cancelled in `defer` before `wg.Wait()` and `pool.Close()` in section 6.4 | - |
| #68 | 008 | should-fix | other: timezone-handling | `User.CreatedAt` scanned from `TIMESTAMPTZ` into `time.Time` without `.UTC()` emits local timezone offset instead of R5 RFC 3339 UTC | Required `.UTC()` normalization on `User.CreatedAt` in R5 and section 6.3 | - |
| #68 | 008 | nit | spec-accuracy | R5 and R6 omit "single" for existing `roomlock_session` cookie deletion, unlike R7 and section 6.4's `extractSessionCookie` | Updated R5 and R6 to say "single valid-format existing `roomlock_session` cookie" | - |
| #68 | 008 | nit | api-contract | `Cache-Control: no-store` not stated uniformly for auth/admin 500 responses and section 6.4 `RequireRole` | Specified a shared `noStore` middleware on `/auth` and `/admin` groups covering every 2xx, 4xx, and 500 response | - |
| #68 | 008 | nit | spec-accuracy | R2/6.3 do not name `base64.RawStdEncoding` for PHC hashes, and section 6.4 omits Go's `http.Cookie{MaxAge: -1}` quirk for `Max-Age=0` | Named `base64.RawStdEncoding` in R2/6.3 and documented `http.Cookie{MaxAge: -1}` in section 6.4 | - |
| #68 | 008 | nit | spec-accuracy | R4 and OpenAPI state email minimum length 3 bytes, but the required domain dot and non-empty labels make the effective minimum 5 (`a@b.c`) | Updated email minimum length to 5 bytes across R1, R4, section 6.1, 6.3, and OpenAPI 6.7 | - |
| #68 | 008 | nit | input-validation | R12 `cmd/promote` leaves `-role` default, extra positional arguments, and flag-vs-`DATABASE_URL` check order unspecified | Specified required `-email`/`-role`, rejection of positional args, check order before `DATABASE_URL`, and `kubectl exec deploy/api -- /promote` in section 6.5 | P2 |
| #68 | 008 | nit | api-contract | Proposed OpenAPI 0.6.0 introduces a Redocly `operation-4xx-response` warning on `POST /auth/logout` | Documented in section 6.7 that `POST /auth/logout` intentionally has no 4xx response and keeps the single non-blocking warning rather than weakening Redocly globally | - |
| #68 | 008 | nit | docs-trail | `Depends on` lists `001` only, though spec 008 modifies artifacts from 002, 006 and 007 | Updated `Depends on` to `001, 002, 006, 007` in spec 008 and `BACKLOG.md` | - |
| #68 | 008 | nit | missing-edge-test | Section 8 test plan for `TestAuthLogs_R14_NoSecretsLoggedOrReturned` omits asserting `Cookie`/`Set-Cookie` do not appear in `slog` logs | Updated section 8 R14 test plan to assert `Cookie`, `Set-Cookie`, and `roomlock_session` never appear in `slog` output including malformed-cookie error paths | - |
| #68 | 008 | nit | spec-accuracy | Section 6.4 sets Cache-Control: no-store only in the noStore group middleware, omitting RequireAuth and RequireRole themselves despite R10 and standalone R10/R11 tests | Updated section 6.4 so `RequireAuth` and `RequireRole` also set `Cache-Control: no-store` on entry alongside `noStore` on `/auth` and `/admin` | - |
| #73 | 008 | - | none | Light code review of spec 008 PR 1 (auth schema, Argon2id hasher, validators, token/session store, COOKIE_SECURE): no findings | - | - |
| #73 | 008 | - | none | Security and concurrency review of spec 008 PR 1 (auth schema, Argon2id hasher, validators, token/session store, COOKIE_SECURE config): no findings | - | - |
| #74 | 008 | - | none | Light code review of spec 008 PR 2 (auth/admin HTTP endpoints, middleware, cleanup loop, OpenAPI 0.6.0, contract tests): no findings | - | - |
| #74 | 008 | - | none | Security and concurrency review of spec 008 PR 2 (auth/admin HTTP endpoints, RequireAuth/RequireRole middleware, cookie handling, session cleanup lifecycle): no findings | - | - |
| #75 | 008 | should-fix | other: runbook-command | Staging runbook backgrounds `sudo k3s kubectl port-forward` then runs unprivileged `kill %1`, which fails with EPERM and leaves port 18080 bound | Runbook runs `sudo -v` first, keeps `PF_PID=$!` and stops the port-forward with `sudo kill "$PF_PID"` | - |
| #75 | 008 | should-fix | other: security | Staging runbook passes plaintext admin password in `curl -d` command-line arguments, exposing it in `/proc/<pid>/cmdline` and `ps` | The builtin `printf` pipes the JSON into `curl --data-binary @-`, so the password is never in a process's arguments | - |
| #75 | 008 | should-fix | other: security | Staging runbook backgrounds `sudo k3s kubectl port-forward` and tries to stop it with unprivileged `kill %1` (`EPERM`), leaving the internal API port-forward open on `127.0.0.1:18080` | Same fix as the light review's finding: `sudo -v`, `PF_PID=$!`, `sudo kill "$PF_PID"` | - |
| #78 | 009 | should-fix | spec-sql-mismatch | R5/6.3 advisory lock SQL uses `$1::text` (inferred as OID `text`), which fails `pgx/v5` encoding for `int64` `user_id` | Switched R5 and section 6.3 to `hashtextextended($1, 0)` with a single formatted `"%d:%s"` string | - |
| #78 | 009 | should-fix | input-validation | Section 6.3 `ValidateCreateInput` dereferences both `*checkIn` and `*checkOut` into `hotel.ParseStay`, risking R2 step (5) before (6) order when `checkIn` is malformed and `checkOut` is missing or `null` | Specified mapping `nil` date pointers to `""` before `hotel.ParseStay` so step (5) always runs before step (6) | P2 |
| #78 | 009 | should-fix | reproducibility | R14(a) runs 55 sequential `POST /holds` on one default-seed room type, but `cmd/seed` caps `inventory.total` at 20 so the target setup is not reproducible as stated | Pinned R14 fixture setup (`room_type_id = 1` set to `total = 100, held = 0, booked = 0` for `[today+7, today+10)`) and named the last created hold for part (b) | P4 |
| #78 | 009 | should-fix | spec-accuracy | R10 says `ExpireHolds` defaults `batchSize` to 100, but section 6.3 does not normalize `batchSize <= 0` or `interval <= 0` in `ExpireHolds`/`RunExpiry`, risking an infinite `0 < 0` drain loop | Normalized `batchSize <= 0` to `100` and `interval <= 0` to `15s` in R10/6.3 and suppressed shutdown error logs when `ctx.Err() != nil` | - |
| #78 | 009 | nit | api-contract | Bumping `openapi.yaml` `info.version` to `0.7.0` (R13) will fail existing `TestContract_R15_AuthAndAdminEndpoints` (hardcodes `0.6.0`) unless PR 2 updates it | Documented relaxing `TestContract_R15_AuthAndAdminEndpoints`'s hardcoded `"0.6.0"` check and asserting `"0.7.0"` in `TestContract_R13_HoldEndpoints` in R13, 6.8, 8, and 9 | - |
| #78 | 009 | nit | spec-sql-mismatch | Section 6.6 summarizes post-hold `GET /hotels/1` and `GET /hotels` cross-endpoint checks in prose instead of pasting the queries and outputs required by P1 | Pasted verbatim post-hold `GET /hotels/1`, `GET /hotels` before/after, and `CTE released` `EXPLAIN (ANALYZE)` outputs in 6.6 and qualified R11 with "fitting `guests`" | P1 |
| #78 | 009 | nit | spec-accuracy | Section 6.3 Mermaid diagram commits before branching into `409 idempotency_conflict`, whereas `pgx.BeginFunc` rolls back on `ErrIdempotencyConflict` | Moved `COMMIT` into the `Same parameters` branch, added `ROLLBACK` in `Different parameters`, and captured `now := d.Now().UTC()` once per `POST /holds` request | - |
| #78 | 009 | - | none | Full spec review (009 room holds, verification pass on 2c6994c): no findings | - | - |
| #78 | 009 | should-fix | spec-accuracy | PR 1 is assigned R3, R4, R6–R9 and R11, whose wording and tests assert HTTP statuses, headers and GET /hotels responses, but PR 1 adds no routes | Split Section 8 and 9 into distinct PR 1 repository-equivalent tests (`TestRepo*`, `TestHoldValidation_R2_Validators`) and PR 2 HTTP tests (`TestHTTP*`) so `make check-specs` requires both layers | - |
| #78 | 009 | should-fix | other: test-isolation | Concurrency tests (R6–R8, R10, R11) need committed fixtures, but the spec gives no isolation or cleanup rule while existing DB tests rely on rolled-back transactions and packages run in parallel | Added Section 8 fixture isolation and cleanup rule (unique test-only city and email domain, `t.Cleanup` deleting `holds` then `users` then `hotels`, and historical timestamps for `ExpireHolds`) | - |
| #78 | 009 | should-fix | other: security | Open sign-up plus uncapped holds per user lets one script hold all staging inventory, renewed every 10 minutes | Added R15 capping each user at 5 active, unexpired holds (`409 too_many_holds`) under a per-user advisory lock (`"hold:user:<user_id>"`), updated R6/R7/R10/R13/R14/OpenAPI, and recorded the residual multi-account staging risk decision in Section 10 | - |
| #78 | 009 | nit | input-validation | R2 step (7) past-date check runs before the idempotency lookup, so a replay after UTC midnight returns 400, contradicting R5 | Clarified in R5, Edge cases, and Section 8 that R2 validation runs before R5, so post-midnight past-`checkIn` replays or R2-invalid payloads return `400 invalid_request` | P2 |
| #78 | 009 | nit | other: scope-creep | holds_user_id_idx has no reader in 009; UNIQUE (user_id, idempotency_key) already covers the FK check | Dropped `holds_user_id_idx` from R1, Section 4, 6.1, and 10, relying on `holds_user_idempotency_key_uniq` and deferring user-history indexing to spec 010 | - |
| #78 | 009 | nit | spec-accuracy | Concepts overstate the lock hierarchy (CreateHold never locks existing holds rows) and claim strict serializability | Tightened Section 3 Concepts, Section 7, and Section 12 to state acyclic lock acquisition (`CreateHold` never waits on `holds` row locks; `ExpireHolds` goes `holds` → `inventory`) and writer serialization on contested `inventory` rows | - |
| #83 | 009 | - | none | Light code review of spec 009 PR 1 (holds schema, repository, validators, expiry): no findings | - | - |
| #83 | 009 | - | none | Security and concurrency review of spec 009 PR 1 (holds migration, validators, CreateHold locking, idempotency, hold cap, GetHold ownership, expiry sweeper): no findings | - | - |
| #84 | 009 | should-fix | test-robustness | `TestHoldLogs_R12` cancelled the context before `RunExpiry` could log, so the expiry loop's log output was never checked | The first sweep now fails while the loop runs and the test asserts "expire holds" is logged; the next tick cancels | - |
| #84 | 009 | - | none | Security and concurrency review of spec 009 PR 2 (POST /holds, GET /holds/{id}, shared decodeJSONObject, expiry loop wiring, HTTP concurrency and no-secret-leak tests): no findings | - | - |
| #86 | 010 | blocker | spec-sql-mismatch | `seed -reset` restarts `bookings.id` while keeping `fake_provider_*`, causing `booking-<id>` key collisions after reset | Added `bookings.payment_key UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE` and built provider keys as `booking-<payment_key>` / `refund-<payment_key>`; R1, 6.1 notes, edge cases and `TestSeed_R1_*` updated | - |
| #86 | 010 | should-fix | spec-sql-mismatch | `bookings_charged_fields` CHECK allows half-populated `charge_ref` or `confirmed_at` in `pending`/`failed` rows | Split the CHECK into one biconditional per column and re-ran it: half-populated `pending` rows are refused | - |
| #86 | 010 | should-fix | spec-sql-mismatch | Tx 1 SQL selects `h.total_price` without `::text AS total_price_text` for Go string scanning | Transaction 1 now selects `h.total_price::text AS total_price_text` | P1 |
| #86 | 010 | nit | spec-sql-mismatch | `refund_attempts` is `SMALLINT` even though R8 retries refunds indefinitely (~22.7d overflow) | `payment_attempts` and `refund_attempts` are now `INTEGER` | - |
| #86 | 010 | nit | spec-accuracy | Section 8 R16 test description lumps raw errors with secrets across both `slog` and response bodies | Section 8 now says cookies and session tokens are absent from logs and bodies, and raw errors and provider refs from bodies only | - |
| #86 | 010 | nit | spec-accuracy | Section 6.2 specifies `payment_key::text` without an alias while Section 6.3 returns bare `payment_key` | Fixed in the Approved PR: `payment_key::text AS payment_key_text` in 6.2, both 6.3 queries and the 6.9 checklist | P1 |
| #86 | 010 | nit | spec-accuracy | Section 12 interview notes (and lines 888, 862) still refer to booking-ID-based provider keys after switching to `payment_key` | Fixed in the Approved PR: interview notes, section 10 and the R1 test row now describe `payment_key`-based keys | - |
| #90 | 010 | - | none | Light code review of spec 010 PR 1 (bookings schema, fake payment provider, booking service, hold release): no findings | - | - |
| #90 | 010 | - | none | Security and concurrency review of spec 010 PR 1 (bookings migration, fake payment provider, Book/Cancel/Get/List/Reconcile, ReleaseHold): no findings | - | - |
| #91 | 010 | - | none | Light code review of spec 010 PR 2 (booking and hold-release HTTP endpoints, OpenAPI 0.8.0): no findings | - | - |
| #91 | 010 | - | none | Security and concurrency review of spec 010 PR 2 (booking and hold-release HTTP handlers, auth and IDOR, input validation, error and log hygiene, reconciler wiring, OpenAPI 0.8.0): no findings | - | - |
| #93 | 011 | should-fix | spec-accuracy | R8 requires showing the no_availability error next to Reserve while refreshing the row to sold out, which unmounts ReserveButton | R8 redirects back with notice=taken; the page shows the alert above the room list and the row renders sold out | - |
| #93 | 011 | should-fix | spec-accuracy | R17 aborts with a generic error when any read field fails validation, contradicting R5's fallback to `/` for invalid or missing `next` | R17 excepts `next`: a missing or failing value only makes the target `/` | - |
| #93 | 011 | should-fix | spec-accuracy | R6 requires `/hotels/[id]`'s `not-found.tsx` to include the current path and query in `next`, which a Server Component `not-found.tsx` cannot read without middleware | R6: not-found pages link to plain `/login` | - |
| #93 | 011 | should-fix | input-validation | R7 vs R9/R14 check order is unspecified for signed-out malformed IDs, and int64-overflow IDs (`400` on `id`) show generic error instead of not-found | R9 and R14 check the id (pattern and int64 bound) before R7's session check; an API 400 on id also gives not-found; R17 ids get the bound | P2 |
| #93 | 011 | should-fix | spec-accuracy | R9/R11/R13 booked-hold lookup omits `GET /bookings` error handling and Server Action non-match behaviour | R11 and R13 redirect to the checkout page; R9 alone does the lookup, and a failure shows the already-paid message | - |
| #93 | 011 | nit | input-validation | R2 `relaySetCookie` sketch accepts `Max-Age=0` and `clearSession()` does not specify reading `Secure` from the logout `Set-Cookie` | Positive Max-Age required; sign-out copies Secure from the logout answer's Set-Cookie | P2 |
| #93 | 011 | nit | spec-accuracy | R10 says to both disable Pay and replace the form with expired content at zero | R10 replaces the form; test renamed | - |
| #93 | 011 | nit | spec-accuracy | R14 says 010 section 6.8 has three `failureReason` messages when it lists four including `provider_unavailable` | R14 uses 010's four messages | - |
| #93 | 011 | nit | docs-trail | Section 9 PR 3 omits R17 (cancel action validation) and R18 (`/trips` no-store) from its requirement list | PR 3 lists R17 and R18 | - |
| #93 | 011 | - | none | Full spec review (011 checkout and account pages, verification pass on 6e5eed1): no findings | - | - |
| #97 | 011 | - | none | Light code review (PR 1: session relay and account pages): no findings | - | - |
| #97 | 011 | - | none | Security and concurrency review of spec 011 PR 1 (Next.js session cookie relay, sign-up/sign-in/sign-out Server Actions, CSRF/origin checks, safeNext redirect validation, input bounds, log/SSR secret hygiene, concurrent auth state): no findings | - | - |
| #99 | 011 | should-fix | other: idempotency-retry | CheckoutForms resets the selected paymentMethod radio to pm_card_ok after lostTouch while keeping the same idempotencyKey, causing 409 idempotency_conflict on retry | PayState carries the attempt's paymentMethod and the radios default to it; e2e `011 R12: a retry keeps the chosen card with the key` | - |
| #99 | 011 | should-fix | other: timer-lifecycle | useCountdown keeps ticking and emitting aria-live announcements after pay.expired, pay.notFound or release.notFound replaces the form | useCountdown takes a stopped flag and clears its interval; e2e `011 R10: a hold ended by the server stops the countdown` | - |
| #99 | 011 | should-fix | input-validation | payAction dereferences prev.key without guarding prev when readPayFields fails, throwing a 500 if a public Server Action call sends null/undefined prev | Guarded with `typeof prev?.key === "string"`; unit `011 R17: pay action refuses bad fields even with no previous state` | P2 |
| #99 | 011 | - | none | Light code review (Round 2, spec 011 PR 2: Reserve, checkout and trip page): no findings | - | - |
| #99 | 011 | should-fix | other: concurrency | The client countdown reaching 0 replaced an in-flight payment or a lost-touch answer with "You weren't charged", which could lead the guest to book and pay again | At 0 the page says "You weren't charged" only when no payment is in flight or unknown; a lost-touch answer keeps its message; e2e `011 R12: time running out never hides an unknown payment` and `011 R12: lost touch stays after the time is up` | - |
| #100 | 011 | - | none | Light code review of My trips, booking cancel, stack tests and page measurement script: no findings | - | - |
| #100 | 011 | - | none | Security and concurrency review of spec 011 PR 3 (/trips, cancel Server Action and dialog, cancel retry safety, UTC cutoff, no-store and secret hygiene): no findings | - | - |
| #102 | 012 | blocker | spec-accuracy | Consumer loop in 6.5 calls CommitUncommittedOffsets on partial batches and passes cancelled ctx into shutdown handle/commit, violating R10 and 6.5 graceful shutdown | Loop commits only handled records with CommitRecords under a 5 s detached context, stops the batch when ctx is done, finishes the attempt in hand, and always calls AllowRebalance; R10 and its test cover it | - |
| #102 | 012 | blocker | spec-accuracy | Relay leader step-down calls pg_advisory_unlock on a cancelled ctx and releases c to pgxpool, leaking the session advisory lock and breaking R7 failover | Unlock runs on a fresh 2 s context; a connection that may still hold the lock is closed before Release; Acquire and lock errors sleep LeaderRetry; R7 test checks pg_locks after failover | - |
| #102 | 012 | should-fix | spec-accuracy | Staging redpanda.yaml in 6.8 mixes named --kafka-addr listeners with unnamed --advertise-kafka-addr redpanda:9092 and omits allowPrivilegeEscalation: false | Staging command written out with one unnamed listener; runAsGroup, fsGroup and allowPrivilegeEscalation: false added | - |
| #102 | 012 | should-fix | spec-accuracy | Distroless /worker image cannot read api/events/booking-event.v1.schema.json from disk or go:embed it via parent paths from internal/consumer | api/events is a Go package that embeds the schema and exports the compiled schema | - |
| #102 | 012 | should-fix | input-validation | Draft 2020-12 format validation in jsonschema/v6 needs AssertFormat(), and unchecked occurredAt/refundAmount/int64 bounds can cause infinite R10 retries | Schema compiled with AssertFormat, patterns, integer bounds and an if/then for refundAmount; Decode parses dates and times; R13 lists the cases | P2 |
| #102 | 012 | should-fix | spec-accuracy | Email consumer in 6.5 retries pgx.ErrNoRows on missing users forever instead of skipping like R13 23503, stalling the partition on a missing userId | A missing user is an R13 skip with a warn line; tested | - |
| #102 | 012 | should-fix | reproducibility | R19 omits hold-creation timing (vs 009's 5-hold cap), stay/guests, and warm-up drain; CI Redpanda step omits readiness wait and parallel-test isolation | R19 names each hold created right before Book, a 2-night 1-guest stay at today + 20, the warm-up drain and the exclusive 20091 lock; the CI step waits for rpk cluster health | P4 |
| #102 | 012 | should-fix | input-validation | R16 KAFKA_BROKERS omits repeated entries, non-space whitespace, port sign/leading-zero rules, DATABASE_URL order, and count-error wording (>10 entries) | R16 rewritten as an ordered list of checks covering each case; edge cases and test updated | P2 |
| #102 | 012 | nit | spec-accuracy | Requirement cross-references: R6 (b) cites R12 instead of R14 for topic creation, and R9 cites (R10, R11) omitting R12 | Fixed: R14, and R9 cites R11 and R12 | - |
| #102 | 012 | nit | spec-sql-mismatch | Section 6.5 reuses the relay's WHERE id IN batched DELETE for processed_events, which has no id column (PRIMARY KEY (consumer, event_id)) | processed_events cleanup written out on (consumer, event_id); outbox cleanup states published_at IS NOT NULL | - |
| #102 | 012 | nit | spec-accuracy | Section 6.5 email templates leave Subject prefix, trailing newline and CRLF spacing implicit; 6.4 omits EnsureTopic timeout and Relay zero-value defaults | Subject and body storage, trailing newline and CR/LF replacement stated; Relay defaults and EnsureTopic timeout stated | - |
| #102 | 012 | nit | missing-edge-test | Section 8 omits checking cmd/api's unset-KAFKA_BROKERS warn log (R16), and R20 tests should also cover message_json and poison-message logs | Added TestAPI_R16_NoBrokersNoRelay and TestRelay_R20_MessageValueHasOnlyAllowedFields; R20 log test includes poison messages | - |
| #102 | 012 | nit | spec-accuracy | Section 6.8 and PR 4 do not state whether deploy/deploy.sh rollout() also waits for deploy/worker | rollout() waits for deploy/worker too, so a worker that fails at startup rolls the deploy back | - |
| #102 | 012 | nit | spec-accuracy | Section 6.7 P3 checklist still says missing user lookup is an error, contradicting R13 and section 6.5 | Checklist line now says zero rows rolls back and skips with a warn line (R13) | - |
| #102 | 012 | nit | docs-trail | Section 6.9 and section 9 PR 2 scope lists omit R20 (message value test added in section 8) | R20 (message value) added to PR 2 in both lists | - |
| #102 | 012 | nit | spec-accuracy | Section 6.3 property table still has unbounded IDs and amounts vs line 305, and Decode should use jsonschema.UnmarshalJSON for int64 max bounds | Table cells bounded; section 6.3 requires jsonschema.UnmarshalJSON (UseNumber) | - |
| #108 | 012 | should-fix | test-robustness | `TestMigration_R1_EventsSchemaAndConstraints` deleted a user who also owns a hold and a booking, so the 23503 could come from those tables and did not prove `sent_emails.user_id ON DELETE RESTRICT` | The check now deletes a second user who owns only an email; a mutation to `ON DELETE CASCADE` makes the test fail | - |
| #108 | 012 | should-fix | test-robustness | `TestEvents_R4_EventAndChangeCommitTogether` indexed `list[0]` inside `t.Errorf` when `len(list) != 1`, so an empty list panicked instead of failing | `t.Fatalf` on `len(list) != 1` before any index | - |
| #109 | - | - | none | Light code review of NoZeroModuleId webpack plugin (Next 15.5 client manifest fix): no findings | - | - |
| #110 | 012 | - | none | Light code review of spec 012 PR 2 (outbox relay, KafkaPublisher, KAFKA_BROKERS config, API wiring, Docker Compose Redpanda): no findings | - | - |
| #111 | 012 | should-fix | test-robustness | `internal/consumer`'s fixture took the relay test lock before the catalog test lock, the reverse of `internal/outbox`, so R19 and the relay tests could deadlock | The fixture takes the catalog lock first, then the relay lock, as `internal/outbox` does | - |
| #111 | 012 | should-fix | test-robustness | R19's cleanup closed the Kafka clients before cancelling and waiting for the consumers (`t.Cleanup` runs last-in first-out) | One cleanup cancels, waits for the consumers, then closes the clients | - |
| #111 | 012 | should-fix | test-robustness | Duplicate-delivery tests (R9, R10, R11) waited for distinct events in `processed_events`, so they could stop before the duplicate copies were handled | `waitCaughtUp` waits until each group has committed to the end of every partition before stopping or asserting | - |
| #111 | 012 | should-fix | test-robustness | R20 read the logs after waiting only for the booking's events, while poison messages on other partitions could still be in flight | The test stops the relay, waits for both groups to catch up with the topic, and stops the consumers before reading the logs | - |
| #114 | - | should-fix | other: ci-config | `.github/dependabot.yml` set no `commit-message` prefix, so Dependabot PR titles relied on a heuristic and could fail the required PR title check | Every entry sets `prefix: chore` and `include: scope`, giving `chore(deps): ...` and `chore(deps-dev): ...` titles | - |
<!-- review-log:end -->
