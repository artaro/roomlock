# Roomlock: rules for AI authors

Read [CONTRIBUTING.md](CONTRIBUTING.md) for the full process (specs first, PR flow, review, the review log). This file keeps only the repository invariants that past reviews paid for, so a new session gets them without reading [docs/review-log.md](docs/review-log.md). Each rule names its ID in CONTRIBUTING.md's [prevention rules](CONTRIBUTING.md#prevention-rules); change one only through a PR that Art approves.

These rules apply to every AI author. [AGENTS.md](AGENTS.md) points other agents (Antigravity) here, so keep rules in this file only. Who owns what (Claude: specs, docs, close-out; Antigravity: implementation and independent review) is in CONTRIBUTING.md, [Who does what](CONTRIBUTING.md#who-does-what).

## Before you start

- No code without an Approved spec in [docs/specs/](docs/specs/README.md), in [BACKLOG.md](docs/specs/BACKLOG.md) order. Tests name their requirement: `TestX_R3_...` in Go, `'NNN R3: ...'` in web tests.
- Run `make check-specs` and `make review-patterns` before pushing. CI fails on what they fail on.

## Writing a spec (P1 to P4; the template has the checklist)

- **P1:** run every ordering, equality or cross-endpoint consistency claim against seed data and paste the query and its result into the spec. A column cast to text for output gets a new name.
- **P2:** for every input, state what happens when it is repeated, empty, malformed, too long or at a boundary, and the order of checks when several fail.
- **P3:** for every value that can be NULL or missing, say what Go scans it into and what the JSON shows (`null`, `[]`, or absent).
- **P4:** every performance requirement names the exact request, data, request count and warm-up.

## Enforced by CI (P5, P6)

- **P5:** a spec's Status matches its BACKLOG.md row in the same PR; no `[BLOCKING]` question once Approved; a Done spec lists its Implementation PRs and fills in "11. Outcome".
- **P6:** change `api/openapi.yaml` first, then the handler. `contract_test.go` fails on any response field, status or null the contract doesn't describe, and on a documented status with no test case.

## Code rules (P7, P8)

- **P7:** a GitHub Actions step that pipes (`cmd | tee file`) sets `shell: bash`. The default shell has no `pipefail`, so a failed `cmd` shows green.
- **P8:** only `YYYY-MM-DD` strings cross the Next.js server-to-client boundary, never `Date` objects: a `Date` serialised on the server shifts the day for users west of UTC. Test date logic with a timezone like `America/Los_Angeles`.

## Review log

After a review, append one row per finding to docs/review-log.md. The category must be on the list in CONTRIBUTING.md, or `other: <kebab-case-name>`; a bare `other` fails CI.
