# How changes land in Roomlock

Roomlock uses **trunk-based development**: one long-lived branch (`main`) and short-lived feature branches. Environments are selected by the deploy pipeline, not by branches.

## Specs first

Every feature starts as a spec in [`docs/specs/`](docs/specs/README.md), approved by merging a spec-only PR on a `spec/NNN-slug` branch. Implementation PRs must link an approved spec. See [ADR 0003](docs/adr/0003-spec-driven-development.md).

## Branches

| Prefix | Use |
| --- | --- |
| `feat/` | New behaviour, e.g. `feat/search-api` |
| `fix/` | Bug fixes |
| `chore/` | Tooling, CI, dependencies |
| `docs/` | Documentation only |
| `spec/` | A new or changed spec, with no code |

Keep branches small and short-lived (ideally merged within a day or two).

## Pull requests

1. Branch from the latest `main`.
2. Open a PR and fill in the template.
3. CI must pass: Go lint, migration up/down check, tests, web lint and build, Docker builds.
4. Once CI is green, an independent AI reviewer reviews the PR (see below, how deep depends on the kind of PR), and its findings are fixed or answered.
5. The PR body opens with a **plain-language summary** for the human reviewer: what happened, the decisions made and why, and what the AI review found and how it was resolved.
6. The owner (Art) reads the summary and merges. Merging a spec PR approves the spec.
7. Squash merge. The PR title becomes the commit on `main`, so write it as a [conventional commit](https://www.conventionalcommits.org/), e.g. `feat(search): filter hotels by price`.

`main` is protected: no direct pushes, and the CI checks are required.

## Independent AI review

Code is written by Claude and approved by Art, who reviews intent and decisions rather than every line of Go. To make up for that, PRs get a second, independent review before they are handed over, by a fresh Claude subagent that did not write the work and only sees the PR, the repository and the spec.

The review effort goes where it pays off most: the spec. A spec is short, cheap to review, and a problem caught there never becomes code. (Spec 003's review caught a cursor bug that would have caused 500 errors before any code was written.)

| PR kind | Review |
| --- | --- |
| **Spec PR** | **Full review** against the rules in [docs/specs/README.md](docs/specs/README.md#rules): every requirement testable and consistent, numbers for non-functional ones, the design (SQL, API contract, edge cases) actually meeting the requirements, no `[BLOCKING]` questions. All findings reported, including small ones. |
| **Code PR** | **Light review:** `/code-review` at low effort on the diff only, posted as inline comments, reporting only high-confidence correctness problems and no nits. |
| **Code PR for a risky spec** (auth, booking and holds, payment) | The light review plus `/security-review`. Search and other read-only endpoints skip it. |
| **Docs-only PR** that changes no requirement, or a dependency bump with green CI | No AI review. |

"Every requirement has a test" is checked by CI, not by the AI reviewer: [`scripts/check_spec_tests.py`](scripts/check_spec_tests.py) fails the build if a Done spec has a requirement with no row in its test plan, or names a test that doesn't exist (`make check-specs` runs it locally). The same script checks each spec's paperwork (rule P5): its Status matches [BACKLOG.md](docs/specs/BACKLOG.md), no `[BLOCKING]` question is left once it is Approved, and a Done spec lists its Implementation PRs and has a filled-in Outcome. The API contract is checked the same way: a Go test validates every handler response against `api/openapi.yaml` (rule P6).

The author fixes every real finding in the same PR, and replies on the PR to explain any finding it disagrees with. Findings and their outcomes are listed in the PR summary. The AI review never approves or merges: only Art does.

This lighter scheme applies from spec 004 on (decided 2026-12-05, to cut review cost); 002 and 003 had full reviews on every PR.

## Learning from review findings

A finding fixed once is good. The same kind of finding fixed in three PRs is a gap in the process. So every finding is logged and tagged, CI looks for repeats, and repeats turn into prevention rules.

1. **Log.** At the end of every review, the reviewer appends one row per finding to [`docs/review-log.md`](docs/review-log.md): PR, spec, severity (`blocker`, `should-fix`, `nit`), category, a one-line summary, the fix, and the prevention rule that covers it (`-` if none). A review with no findings gets one row with category `none`. The author fills in the fix column when resolving.
2. **Tag.** The category comes from the fixed list below. When none fits, the reviewer writes `other: <suggested-name>`, for example `other: timezone-handling`, and never forces a finding into a category that doesn't fit: a wrong label hides the pattern.
3. **Spot.** [`scripts/review_patterns.py`](scripts/review_patterns.py) runs in CI (`make review-patterns` locally). It **fails the build** when a row is malformed, so the data stays clean: wrong column count, a PR not written `#123`, a spec not `NNN` or `-`, an unknown severity, a category not on the list (a bare `other` counts: write `other: <name>`), or a rule not defined below. Patterns only **warn, and never fail the build**. It warns when:
   - a category shows up in 2 or more PRs and some of those findings have no prevention rule;
   - a blocker has no prevention rule;
   - the same `other:` name shows up in 2 or more PRs, so it should be promoted to the list (the next PR proposes it, and Art approves it like a rule);
   - more than 20% of findings are `other`, so the list is too narrow and needs a refresh.
4. **Prevent.** A warning leads to a proposed prevention rule (below). Art approves every rule and every new category, by merging the PR that adds it.

### Finding categories

<!-- categories:start -->
| Category | Use for |
| --- | --- |
| `spec-sql-mismatch` | A requirement and the SQL or design that should satisfy it disagree, or the SQL doesn't do what the spec says |
| `null-handling` | NULL, nil, empty or missing values handled wrongly (scan errors, `null` vs `[]`, nil vs empty slice) |
| `input-validation` | Bad, repeated, oversized or ambiguous input accepted, rejected wrongly, or checked in an undefined order |
| `missing-edge-test` | A behaviour or edge case with no test, or a test that can't fail when the code is wrong |
| `api-contract` | OpenAPI, response shape, status codes or error bodies wrong or inconsistent |
| `perf` | Too slow, or a query or loop that won't scale |
| `naming-style` | Naming or structure that misleads a reader |
| `spec-accuracy` | The spec says something untrue: a wrong claim, a stale sketch, a contradiction between two of its sections |
| `docs-trail` | The learning trail is incomplete: missing links between spec and PR, dependencies, or Changelog lines |
| `reproducibility` | A measurement or result can't be repeated, because its inputs or conditions aren't stated |
| `test-robustness` | A test that panics instead of failing, or checks the wrong thing, so it can pass when the code is wrong |
<!-- categories:end -->

Plus `other: <suggested-name>` when none fits, and `none` for a review with no findings.

### Prevention rules

Each rule names the category it guards and the PR that triggered it. A rule takes the strongest form that works:

1. **A CI check**: a script that fails or warns. Strongest, because it can't be forgotten.
2. **A template item**: a checklist line in the spec or PR template.
3. **A CLAUDE.md rule**: an instruction to the AI author. Weakest, used only when the first two can't express it.

Rows in the review log name the rule that now guards against them (`P1`, …), so CI stops warning about a pattern once a rule covers it.

| Rule | Category | Triggered by | Form | Rule |
| --- | --- | --- | --- | --- |
| P1 | `spec-sql-mismatch` | #18 (2 blockers), #19 | Spec template item ([`docs/specs/_template.md`](docs/specs/_template.md), section 6) | Every requirement about ordering, equality, or consistency between two endpoints is run against seed data before review, with the query and its result pasted into the spec. Any column cast to text for output gets a new name. |
| P2 | `input-validation` | #13, #15, #16, #18 (10 findings) | Spec template item (section 5) | For every input, the spec states the behaviour when it is repeated, empty, malformed, too long or at a boundary, and the order of checks when several fail. |
| P3 | `null-handling` | #13, #18 | Spec template item (section 6) | For every value that can be NULL or missing, the design says what Go scans it into and what the JSON shows. |
| P4 | `reproducibility` | #13, #18 | Spec template item (section 5) | Every performance requirement names the exact request, data, request count and warm-up. |
| P5 | `docs-trail` | #15, #35 | CI check ([`scripts/check_spec_tests.py`](scripts/check_spec_tests.py)) | A spec's Status matches BACKLOG.md; an Approved, Implementing or Done spec has no `[BLOCKING]` question; a Done spec lists its Implementation PRs and has a filled-in "11. Outcome". |
| P6 | `api-contract` | #13, #18, #22, #27 | CI check ([`api/internal/httpapi/contract_test.go`](api/internal/httpapi/contract_test.go)) | Every handler response (status, error shape, nullable fields, no undocumented fields) validates against `api/openapi.yaml`, and every documented status has a case. Guards handler-vs-contract drift only, not the precision of the contract itself. |
| P7 | `test-robustness` | #25, #42 | CLAUDE.md rule | A workflow step that pipes (`cmd \| tee`) runs with `shell: bash`, so `-o pipefail` makes a failure on the left fail the step. |
| P8 | `other: timezone-handling` | #27 | CLAUDE.md rule | Only `YYYY-MM-DD` strings cross the server-to-client boundary in Next.js, never `Date` objects; date logic is tested in a timezone west of UTC. |

## Tracking on GitHub

The markdown files are the source of truth: the spec says what to build, [BACKLOG.md](docs/specs/BACKLOG.md) says in what order. GitHub mirrors them so progress is visible at a glance, from spec 007 on:

- **One milestone per spec**, named `NNN Title` and linking the spec. Every issue and PR for that spec goes in it. Milestones 001–006 were backfilled with their merged PRs and closed.
- **One issue per planned PR**, created from the spec's section 9 tasks when the spec is approved, titled `NNN PR n: …`. The PR body says `Closes #<issue>`, so merging closes it.
- **A project board** (Roomlock, owned by `artaro`) with the columns Todo, In progress and Done. Its built-in workflows add every new issue and PR of this repository, and move an item to Done when its issue closes or its PR merges. No Action or token is needed for that.
- A milestone is closed when its spec is marked Done.

## Environments

| Environment | Deployed when |
| --- | --- |
| Local | `make up` |
| Staging | Every merge to `main` (automatic) |
| Production | A release tag `vX.Y.Z` is pushed, after manual approval |

Staging is added by spec 007 and production by spec 017 (see the [backlog](docs/specs/BACKLOG.md)). Until then, both are planned, not live.

## Why not `dev` / `staging` / `prod` branches?

Long-lived environment branches drift apart, hide integration problems until a big merge, and make it unclear which commit is running where. With trunk-based development every commit on `main` is releasable, and promoting a build is a pipeline step rather than a merge. See [ADR 0002](docs/adr/0002-trunk-based-development.md).
