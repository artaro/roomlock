# Review log

Every finding from the independent AI review, one row each, so patterns across PRs are visible. The reviewer appends its findings here at the end of every review (see [CONTRIBUTING.md](../CONTRIBUTING.md#learning-from-review-findings)). [`scripts/review_patterns.py`](../scripts/review_patterns.py) reads this table in CI and warns when a pattern repeats.

- **severity:** `blocker`, `should-fix` or `nit`, as the reviewer rated it.
- **category:** one from the [fixed list](../CONTRIBUTING.md#finding-categories), or `other: <suggested-name>` when none fits. Never force a finding into a category that doesn't fit.
- **rule?:** the [prevention rule](../CONTRIBUTING.md#prevention-rules) that now guards against this, such as `P1`, or `-` for none yet.
- A review with no findings gets one row with category `none`, so the log also shows which PRs were reviewed.

Backfill note: spec 002 (#10) and its code (#6) were written before independent reviews existed (#14), so they have no rows. Rows for #13 to #18 come from the review comments linked in each PR. PR #19's row was found by a test, not the reviewer; it's logged because it's the same pattern.

<!-- review-log:start -->
| PR | spec | severity | category | summary | fix | rule? |
| --- | --- | --- | --- | --- | --- | --- |
| #13 | 003 | should-fix | input-validation | Cursor `k` value never validated; a forged cursor reached Postgres and caused a 500 | R11 validates `k` format and `id >= 1` before any query | - |
| #13 | 003 | should-fix | other: spec-accuracy | Risks section wrongly said only an admin price edit can move a hotel under a price sort | Section 10 corrected | - |
| #13 | 003 | should-fix | other: reproducibility | R16 performance target didn't name its filter values, so it couldn't be re-measured | R16 gives exact parameters | - |
| #13 | 003 | nit | api-contract | Cursor fingerprint's canonical form left some cases open | Fingerprint built after defaults and normalization | - |
| #13 | 003 | nit | api-contract | OpenAPI rules for `minRating` didn't match R12 | OpenAPI pattern aligned | - |
| #13 | 003 | nit | null-handling | `stars` nil vs empty slice behaved differently | Never an empty non-nil slice (R13) | - |
| #13 | 003 | nit | input-validation | `cursor` parameter had no length limit | Max 256 characters | - |
| #15 | 003 | nit | input-validation | `stars=4&stars=5` silently used only 4 | Repeated parameter is a 400; R12 updated | - |
| #15 | 003 | nit | input-validation | Unknown sort value would silently sort by rating | Repository errors; SQL lists every order | - |
| #15 | 003 | nit | input-validation | `stars=4, 5` with a space is rejected | Kept strict on purpose, test added | - |
| #15 | 003 | nit | other: test-robustness | Tests could panic instead of failing | Fixed | - |
| #15 | 003 | nit | other: docs-trail | Spec didn't link the implementation PR | Linked | - |
| #15 | 003 | nit | missing-edge-test | R4 test had no hotel failing only `minPrice` | Case added | - |
| #15 | 003 | nit | other: spec-accuracy | "002 tests unchanged" overstated; the test table changed type | Wording corrected in the PR | - |
| #16 | 003 | nit | missing-edge-test | A searcher that didn't fill the sort key produced an unusable cursor, and a test passed on it | `Page` refuses; test round-trips the cursor | - |
| #16 | 003 | nit | input-validation | `Limit` 0 set by hand could crash `Page` | Falls back to the default page size | - |
| #16 | 003 | nit | input-validation | `limit` or `cursor` sent twice used the first value | Any repeated parameter is a 400; R12 updated | - |
| #16 | 003 | nit | other: test-robustness | A test check ran after the trimming it was meant to verify | Checks the raw rows first | - |
| #16 | 003 | nit | missing-edge-test | No handler test for an invalid `limit` | Added | - |
| #16 | 003 | nit | other: spec-accuracy | The spec's cursor sketch was out of date | Updated to match the code | - |
| #18 | 004 | blocker | spec-sql-mismatch | R10 (search and detail agree) was false once a price filter is used; proven with a real query | R10 limited to searches without price filters | P1 |
| #18 | 004 | blocker | spec-sql-mismatch | R9 room-type order disagreed with the design's `ORDER BY` | R9 reworded to match the SQL, test case added | P1 |
| #18 | 004 | should-fix | other: spec-accuracy | R7 pointed at validation messages that no longer exist | R7 lists its rules | - |
| #18 | 004 | should-fix | input-validation | Order of checks between R6 and R7 undefined | R6 sets the order | - |
| #18 | 004 | should-fix | input-validation | Empty values (`checkIn=`) not covered | Empty counts as not given | - |
| #18 | 004 | should-fix | other: design-gap | `guests` without dates had no place in the design | `parseGuests` split from the dates | - |
| #18 | 004 | should-fix | null-handling | Without dates `rooms_left` is SQL NULL and can't scan into an int; every request would 500 | `COALESCE(min_free, 0)` | - |
| #18 | 004 | should-fix | input-validation | R3 "whole number" too loose (`+1`, `007`) | Strict pattern plus int64 bound | - |
| #18 | 004 | should-fix | other: reproducibility | R14 performance target couldn't be reproduced exactly | Exact inputs given | - |
| #18 | 004 | should-fix | other: spec-accuracy | R12 contradicted "unknown parameters are ignored" | R12 covers only this endpoint's parameters | - |
| #18 | 004 | nit | api-contract | Trailing-slash 404 body differs from the JSON `not_found` | Documented; JSON 404s noted for 017 | - |
| #18 | 004 | nit | other: docs-trail | "Depends on" listed 002 only | Now 002, 003 | - |
| #18 | 004 | nit | other: docs-trail | Where R10 is tested was described three ways | One description | - |
| #18 | 004 | nit | api-contract | OpenAPI path `id` had no maximum | `maximum` added | - |
| #18 | 004 | nit | api-contract | OpenAPI `availability` used `oneOf` with null | Nullable object type | - |
| #18 | 004 | nit | missing-edge-test | Shared links with past dates not covered | Edge case added (400, web reloads without dates) | - |
| #18 | 004 | nit | other: spec-accuracy | Section 6 misdescribed what the prototype's SUM added | Corrected | - |
| #19 | 004 | blocker | spec-sql-mismatch | Spec SQL `base_price::text` kept the name, so `ORDER BY base_price` sorted text (found by `TestDetail_R9_RoomTypeOrder`, not the reviewer) | Alias `base_price_text`; spec Changelog | P1 |
| #19 | 004 | - | none | Light review: no high-confidence findings | - | - |
| #20 | - | - | none | Light review: no high-confidence findings | - | - |
<!-- review-log:end -->
