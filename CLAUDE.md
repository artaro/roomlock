# Roomlock: rules for AI authors

Read [CONTRIBUTING.md](CONTRIBUTING.md) for the full process (specs first, PR flow, review, the review log). This file keeps only the repository invariants that past reviews paid for, so a new session gets them without reading [docs/review-log.md](docs/review-log.md). Each rule names its ID in CONTRIBUTING.md's [prevention rules](CONTRIBUTING.md#prevention-rules); change one only through a PR that Art approves.

These rules apply to every Claude thread, whatever its role. Since 2026-12-19 Claude is the only AI on Roomlock, in three roles ([ADR 0005](docs/adr/0005-claude-only-roles.md)): the **director** (Opus 5.5, high effort) writes specs, docs, milestones and close-outs but no code; the **reviewer** (Opus 5.5, medium effort) reviews PRs from a separate thread; the **developer** (Sonnet 5.5, medium effort) writes the code. What each role owns is in CONTRIBUTING.md, [Who does what](CONTRIBUTING.md#who-does-what).

## Before you start

- No code without an Approved spec in [docs/specs/](docs/specs/README.md), in [BACKLOG.md](docs/specs/BACKLOG.md) order. Tests name their requirement: `TestX_R3_...` in Go, `'NNN R3: ...'` in web tests.
- Run `make check-specs` and `make review-patterns` before pushing. CI fails on what they fail on.

## Writing a spec (P1 to P4, P9 to P11; the template has the checklist)

- **P1:** run every ordering, equality or cross-endpoint consistency claim against seed data and paste the query and its result into the spec. A column cast to text for output gets a new name.
- **P2:** for every input, state what happens when it is repeated, empty, malformed, too long or at a boundary, and the order of checks when several fail.
- **P3:** for every value that can be NULL or missing, say what Go scans it into and what the JSON shows (`null`, `[]`, or absent).
- **P4:** every performance requirement names the exact request, data, request count and warm-up.
- **P9:** from spec 013 on, sections 1 to 10 stay under 4,000 words outside code blocks; CI fails above 6,000. Concepts, interview notes and further reading go in `docs/learn/NNN-slug.md`. Write each fact once and link to it from other sections.
- **P10:** from spec 013 on, every test plan row fills in "Fails when": the wrong behaviour its test catches. Break the code once and watch each new test fail before review.
- **P11:** from spec 021 on, where tests share state (a database, a rate-limit bucket, a topic, a server they deploy to), the test plan says how each test is isolated, or the order they must run in and what enforces it.

## Enforced by CI (P5, P6)

- **P5:** a spec's Status matches its BACKLOG.md row in the same PR; no `[BLOCKING]` question once Approved; a Done spec lists its Implementation PRs and fills in "11. Outcome"; from In review on, section 1 ends with "At a glance" (its Key decision, and its Result once Done).
- **P6:** change `api/openapi.yaml` first, then the handler. `contract_test.go` fails on any response field, status or null the contract doesn't describe, and on a documented status with no test case.

## Code rules (P7, P8)

- **P7:** a GitHub Actions step that pipes (`cmd | tee file`) sets `shell: bash`. The default shell has no `pipefail`, so a failed `cmd` shows green.
- **P8:** only `YYYY-MM-DD` strings cross the Next.js server-to-client boundary, never `Date` objects: a `Date` serialised on the server shifts the day for users west of UTC. Test date logic with a timezone like `America/Los_Angeles`.

## Working style (ponytail, caveman)

These are style defaults, not prevention rules. Both skills live in [.claude/skills/](.claude/skills/README.md).

- **ponytail** applies to code: take the smallest change that fully meets the Approved spec. Where it differs from this file, this file wins: every requirement still gets its named test (`make check-specs`), not just "one small test", and the Approved spec fixes the scope, so push back on scope in the spec PR, not in a code PR.
- **caveman** applies to chat replies only. Everything that stays in the repository or on GitHub is written in full, plain English: specs, code, comments, commits, PR bodies, reviews, review-log rows and docs. Recruiters read them. Questions to Art, security warnings and steps that can't be undone are also full sentences (caveman's own "When to break the rules").

## Review log

After a review, append one row per finding to docs/review-log.md. The category must be on the list in CONTRIBUTING.md, or `other: <kebab-case-name>`; a bare `other` fails CI. A repeating pattern also fails CI until the same PR adds a prevention rule, a category, or a row to CONTRIBUTING.md's [triage table](CONTRIBUTING.md#triaged-patterns), for Art to approve by merging.
