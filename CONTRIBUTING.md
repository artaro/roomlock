# How changes land in Roomlock

Roomlock uses **trunk-based development**: one long-lived branch (`main`) and short-lived feature branches. Environments are selected by the deploy pipeline, not by branches.

## Specs first

Every feature starts as a spec in [`docs/specs/`](docs/specs/README.md), approved by merging a spec-only PR. Implementation PRs must link an approved spec. See [ADR 0003](docs/adr/0003-spec-driven-development.md).

A PR's kind comes from the files it changes (`gh pr diff --name-only`), never from its branch name: Claude's sessions can only push to `claude/*` branches, so tooling must not rely on the `spec/` prefix.

- **Spec PR:** changes the requirements or design of a spec file (`docs/specs/NNN-*.md`) and touches no code path. It gets the full review.
- **Close-out PR:** only sets a spec's Status to Done and fills in its Outcome and the Result line of its "At a glance" (`docs(NNN): mark spec NNN Done …`). No AI review.
- **Other docs-only PR:** every file matches the CI `docs_only` filter and no spec requirement or design changes. No AI review.
- Anything else is a code PR.

## Who does what

Claude is the only AI on Roomlock, working in three roles, each in its own thread on its own model, so the thread that reviews a piece of work never wrote it. Art is the only person who approves and merges. [ADR 0005](docs/adr/0005-claude-only-roles.md) records this split, and [ADR 0004](docs/adr/0004-agent-roles.md) how the roles and the review depth got here.

| Area | Owner | Branches | What it covers |
| --- | --- | --- | --- |
| Specs, process and close-out | **Claude director**: the project's coordinator and spec threads, on Opus 5.5 at high effort. Writes no application code. | `claude/*` (its sessions can push nowhere else) | Drafts specs from the template (with the P1 seed queries), fixes spec review findings, commits their review-log rows on its branch. Owns this file, `CLAUDE.md`, `docs/adr/`, `docs/specs/BACKLOG.md`, the spec's milestone and `NNN PR n: …` issues, setting the spec's Status to `Approved` in its spec PR, and the final `docs(NNN): mark spec NNN Done …` PR, then closes the milestone. Starts a developer thread for each planned PR, and a reviewer thread when a PR's `CI ok` is green. |
| Implementation | **Claude developer**: one thread per planned PR, on Sonnet 5.5 at medium effort | `claude/*` | Implements one planned PR at a time from a merged spec: code, OpenAPI first (P6), tests named by requirement ID, review-log rows on its own branch, and the plain-language summary. Moves the spec to `Implementing` in its first PR and records measured numbers in the PR summary for the spec's Outcome. Also fixes CI and staging deploys. |
| Independent review | **Claude reviewer**: a separate thread per review, on Opus 5.5 at medium effort | none (comments only) | A fresh thread with no shared conversation history with the author, seeing only the PR diff, the repository and the spec. It reviews every spec and code PR. It comments; it never approves, merges or pushes. |
| Approval and merge | **Art** | `main` (squash merge) | Approves specs, prevention rules and categories by merging, and merges every PR. |

### Work queue

Claude starts a new spec, or `NNN PR k`, when Art asks. It starts `NNN PR k` only when all of these hold:

- spec `NNN` is on `main` with Status `Approved` or `Implementing`;
- issue `NNN PR k: …` is open, and every `NNN PR j` issue with `j < k` is closed;
- no other implementation PR is open, so only one is in flight at a time.

### Handoff signals

- **Spec review.** When a spec PR's `CI ok` is green, the director starts a reviewer thread on it; Art does not start reviews by hand. The reviewer checks the PR's reviews for `<!-- claude-review: <head_sha> -->` with the PR's current head commit. If there is none, it does a full review (below) and posts one review with event `COMMENT`, starting with `**[Independent AI review, Claude reviewer]**`. The review groups findings by `blocker`, `should-fix` and `nit`, gives ready-to-paste `docs/review-log.md` rows (fix column `TODO`, or one `none` row when clean), and ends with the marker. The author fixes the findings and commits the rows with their fixes; the new head commit gets a new review, until one is clean.
- **Spec approved.** Once a spec PR's review is clean, the director sets its Status to `Approved` (in the spec and in BACKLOG.md) in the PR's last commit, so merging the spec PR approves it and no follow-up PR is needed. When Art asks for PR 1, the director creates the `NNN Title` milestone and the `NNN PR k: …` issues from section 9 (see [Tracking on GitHub](#tracking-on-github)).
- **Implementation review.** On a developer's PR, once `CI ok` is green, the director starts a reviewer thread. It does a light review, plus a security review for risky specs, and posts its findings as one review with ready-to-paste review-log rows and the same marker. The developer fixes or answers them (at most 2 rounds), commits the rows, updates the summary, and the director tells Art the PR is ready to merge.
- **Review-log conflicts.** `docs/review-log.md` is append-only, so a spec PR and an implementation PR merged near each other can conflict on its last lines. The author of the PR that is still open merges `main` into its own branch and keeps both sets of rows; nobody rewrites another thread's branch.
- **Polling.** No thread polls GitHub: a thread works when Art or the director asks, or when a PR it opened gets activity, so a review on its PR wakes it. Claude marks the spec Done in its last planned PR when every number the Outcome needs is already measured; otherwise it opens the Done PR after that PR merges, from the numbers in the PR summaries, when Art asks.
- **GitHub identity.** Every Claude thread acts through Art's connected GitHub account, so reviews are told apart by their prefix and marker, not their author. Reviews use event `COMMENT`, never `APPROVE` or `REQUEST_CHANGES`.

## Branches

| Prefix | Use |
| --- | --- |
| `feat/` | New behaviour, e.g. `feat/search-api` |
| `fix/` | Bug fixes |
| `chore/` | Tooling, CI, dependencies |
| `docs/` | Documentation only |
| `spec/` | A new or changed spec, with no code |
| `claude/` | A Claude session's branch, used for Claude's implementation and fix PRs. What kind of PR it is follows from its files, as above |

Claude threads push only to `claude/*`. The other prefixes are for branches a person creates.

Keep branches small and short-lived (ideally merged within a day or two).

## Pull requests

1. Branch from the latest `main`.
2. Open a PR and fill in the template.
3. CI must pass: Go lint, known-vulnerability scans (`govulncheck`, `npm audit`), migration up/down check, tests, web lint and build, Docker builds.
4. Once CI is green, an independent AI reviewer reviews the PR (see below, how deep depends on the kind of PR), and its findings are fixed or answered.
5. The PR body opens with a **plain-language summary** for the human reviewer: what happened, the decisions made and why, and what the AI review found and how it was resolved.
6. The owner (Art) reads the summary and merges. Merging a spec PR approves the spec.
7. Squash merge. The PR title becomes the commit on `main`, so write it as a [conventional commit](https://www.conventionalcommits.org/), e.g. `feat(search): filter hotels by price`. The `PR title` check fails on any other title.

`main` is protected: no direct pushes, and the CI checks are required.

## Independent AI review

Specs and code are written by Claude and approved by Art, who reviews intent and decisions rather than every line of Go. To make up for that, PRs get a second, independent review before they are handed over, by a fresh Claude reviewer thread that did not write the work and only sees the PR, the repository and the spec. Its review is posted as a PR comment (see [Handoff signals](#handoff-signals)).

The review effort goes where it pays off most: the spec. A spec is short, cheap to review, and a problem caught there never becomes code. (Spec 003's review caught a cursor bug that would have caused 500 errors before any code was written.)

| PR kind | Review |
| --- | --- |
| **Spec PR** | **Full review** against the rules in [docs/specs/README.md](docs/specs/README.md#rules): every requirement testable and consistent, numbers for non-functional ones, the design (SQL, API contract, edge cases) actually meeting the requirements, no `[BLOCKING]` questions. All findings reported, including small ones. |
| **Code PR** | **Light review** of the diff only, posted as inline comments, reporting only high-confidence correctness problems and no nits. |
| **Code PR for a risky spec** (auth, booking and holds, payment, production, and the pages that use them: specs 008, 009, 010, 011, 017 and 021) | The light review plus a security review, by the same reviewer thread. Search and other read-only endpoints skip it. This list is the only copy: a new risky spec is added here in its spec PR. |
| **Docs-only PR** that changes no requirement (including a spec's close-out), or a dependency bump with green CI | No AI review. |

"Every requirement has a test" is checked by CI, not by the AI reviewer: [`scripts/check_spec_tests.py`](scripts/check_spec_tests.py) fails the build if a Done spec has a requirement with no row in its test plan, or names a test that doesn't exist (`make check-specs` runs it locally). The same script checks each spec's paperwork (rule P5): its Status matches [BACKLOG.md](docs/specs/BACKLOG.md), no `[BLOCKING]` question is left once it is Approved, and a Done spec lists its Implementation PRs and has a filled-in Outcome. The API contract is checked the same way: a Go test validates every handler response against `api/openapi.yaml` (rule P6).

The author fixes every real finding in the same PR, and replies on the PR to explain any finding it disagrees with. Findings and their outcomes are listed in the PR summary. The AI review never approves or merges: only Art does.

How the review depth and the roles changed over time is recorded in [ADR 0004](docs/adr/0004-agent-roles.md) and [ADR 0005](docs/adr/0005-claude-only-roles.md).

## Learning from review findings

A finding fixed once is good. The same kind of finding fixed in three PRs is a gap in the process. So every finding is logged and tagged, CI looks for repeats, and repeats turn into prevention rules.

1. **Log.** At the end of every review, the reviewer writes one row per finding for [`docs/review-log.md`](docs/review-log.md): PR, spec, severity (`blocker`, `should-fix`, `nit`), category, a one-line summary, the fix, and the prevention rule that covers it (`-` if none). A review with no findings gets one row with category `none`. The reviewer never pushes, so the PR's author commits the rows on its own branch and fills in the fix column when resolving.
2. **Tag.** The category comes from the fixed list below. When none fits, the reviewer writes `other: <suggested-name>`, for example `other: timezone-handling`, and never forces a finding into a category that doesn't fit: a wrong label hides the pattern.
3. **Spot.** [`scripts/review_patterns.py`](scripts/review_patterns.py) runs in CI (`make review-patterns` locally). It **fails the build** when a row is malformed, so the data stays clean: wrong column count, a PR not written `#123`, a spec not `NNN` or `-`, an unknown severity, a category not on the list (a bare `other` counts: write `other: <name>`), or a rule not defined below. It also **fails the build on a repeating pattern that nobody has decided about yet**:
   - a category shows up in 2 or more PRs and some of those findings have no prevention rule;
   - a blocker has no prevention rule;
   - the same `other:` name shows up in 2 or more PRs, so it should be promoted to the list;
   - more than 20% of findings are `other`, so the list is too narrow and needs a refresh.
4. **Decide.** The PR that logs the finding also decides about its pattern: a prevention rule (below), a new category, or a row in the [triage table](#triaged-patterns) that says why no rule is needed yet. A triage row covers its pattern up to a PR number, so the next repeat fails the build again and gets a fresh decision. Art approves every rule, category and triage decision by merging the PR that adds it.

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
| `security` | A caller can read, change or break something it shouldn't: authorization, secrets, injection, sensitive data in logs or command lines |
| `concurrency` | Races, deadlocks, lock order, or cancellation and shutdown that leave shared state wrong |
| `design-gap` | The design leaves a case undecided or unhandled that a requirement depends on |
| `scope-creep` | Work outside what the spec or the PR set out to do |
| `timezone-handling` | A date or time shifted by a timezone, or computed in the wrong one |
<!-- categories:end -->

Plus `other: <suggested-name>` when none fits, and `none` for a review with no findings.

### Prevention rules

Each rule names the category it guards and the PR that triggered it. A rule takes the strongest form that works:

1. **A CI check**: a script that fails or warns. Strongest, because it can't be forgotten.
2. **A template item**: a checklist line in the spec or PR template.
3. **A CLAUDE.md rule**: an instruction to the AI authors. Weakest, used only when the first two can't express it. The rule is written once, in [CLAUDE.md](CLAUDE.md), which every Claude thread reads.

Rows in the review log name the rule that now guards against them (`P1`, …), so CI stops flagging a pattern once a rule covers it.

| Rule | Category | Triggered by | Form | Rule |
| --- | --- | --- | --- | --- |
| P1 | `spec-sql-mismatch` | #18 (2 blockers), #19 | Spec template item ([`docs/specs/_template.md`](docs/specs/_template.md), section 6) | Every requirement about ordering, equality, or consistency between two endpoints is run against seed data before review, with the query and its result pasted into the spec. Any column cast to text for output gets a new name. |
| P2 | `input-validation` | #13, #15, #16, #18 (10 findings) | Spec template item (section 5) | For every input, the spec states the behaviour when it is repeated, empty, malformed, too long or at a boundary, and the order of checks when several fail. |
| P3 | `null-handling` | #13, #18 | Spec template item (section 6) | For every value that can be NULL or missing, the design says what Go scans it into and what the JSON shows. |
| P4 | `reproducibility` | #13, #18 | Spec template item (section 5) | Every performance requirement names the exact request, data, request count and warm-up. |
| P5 | `docs-trail` | #15, #35 | CI check ([`scripts/check_spec_tests.py`](scripts/check_spec_tests.py)) | A spec's Status matches BACKLOG.md; an Approved, Implementing or Done spec has no `[BLOCKING]` question; a Done spec lists its Implementation PRs and has a filled-in "11. Outcome"; from In review on, section 1 ends with "At a glance" and its Key decision, plus its Result once Done. |
| P6 | `api-contract` | #13, #18, #22, #27 | CI check ([`api/internal/httpapi/contract_test.go`](api/internal/httpapi/contract_test.go)) | Every handler response (status, error shape, nullable fields, no undocumented fields) validates against `api/openapi.yaml`, and every documented status has a case. Guards handler-vs-contract drift only, not the precision of the contract itself. |
| P7 | `test-robustness` | #25, #42 | CLAUDE.md rule | A workflow step that pipes (`cmd \| tee`) runs with `shell: bash`, so `-o pipefail` makes a failure on the left fail the step. |
| P8 | `timezone-handling` | #27 | CLAUDE.md rule | Only `YYYY-MM-DD` strings cross the server-to-client boundary in Next.js, never `Date` objects; date logic is tested in a timezone west of UTC. |
| P9 | `spec-accuracy` | #13, #15, #16, #18, #22, #27, #35, #57, #68, #78, #86, #93, #102 (64 findings, 6 blockers) | CI check ([`scripts/check_spec_tests.py`](scripts/check_spec_tests.py)) and spec template item | From spec 013 on, a spec's sections 1 to 10 hold at most 6,000 words outside code blocks (more than 4,000 warns); concepts, interview notes and further reading live in [`docs/learn/`](docs/learn/README.md). Each fact is written once, and other sections link to it instead of restating it. |
| P10 | `missing-edge-test`, `test-robustness` | #15, #16, #18, #22, #24, #25, #27, #28, #35, #42, #66, #68, #84, #102, #108, #111 (48 findings) | CI check ([`scripts/check_spec_tests.py`](scripts/check_spec_tests.py)) and spec template item | From spec 013 on, every row of the section 8 test plan has a "Fails when" cell naming the wrong behaviour its test catches, and the author breaks the code once to watch the test fail before review. |
| P11 | `test-robustness` | #108, #111, #118 | Spec template item (section 10) | From spec 021 on, where tests share state (a database, a rate-limit bucket, a topic, a server they deploy to), the test plan says how each test is isolated from the others, or the order they must run in and what enforces it. |

### Triaged patterns

A repeating pattern with no prevention rule fails CI until it is decided here (step 4 above). Each row names the pattern's key, as `review_patterns.py` prints it, the newest PR the decision covers, and the decision. A newer finding in the same pattern fails CI again.

<!-- triage:start -->
| Pattern | Covers up to | Decision |
| --- | --- | --- |
| `category: spec-accuracy` | #118 | New rule P9 (spec length cap, each fact written once), from spec 013 on. The findings up to #102 came before it. #118's three were nits about how outside tools behave (Traefik's delay before refusing, which script sets the k3s flags, a Next.js redirect), which no length rule prevents; the full spec review caught them before code. |
| `category: missing-edge-test` | #102 | New rule P10 (a "Fails when" cell on every test plan row, and break the code once), from spec 013 on. These findings came before it. |
| `category: test-robustness` | #111 | P10 covers tests that can pass when the code is wrong. #108 and #111 were mostly about test isolation and timing (lock order, cleanup order, waiting for the wrong signal), which P10 doesn't cover. No rule yet; if spec 013 repeats it, the PR that logs it proposes one. |
| `category: api-contract` | #78 | P6 guards drift between handlers and the contract. These 10 are about the precision of the contract itself, and the full spec review caught every one before code. The spec review stays the guard. |
| `category: docs-trail` | #102 | P5 checks the paperwork CI can see. These were incomplete dependency lists, requirement lists and version pins inside specs, all fixed in review. No rule: review catches them cheaply. |
| `category: input-validation` | #53 | P2 covers 27 of 28 findings. The one without a rule (#53) was in Antigravity's harness script, outside the spec process. |
| `category: reproducibility` | #22 | P4 covers 7 of 9 findings. The other 2 (#22) named no page, width or breakpoint for design checks, a one-off in spec 005. |
| `category: spec-sql-mismatch` | #102 | P1 guards ordering, equality and cross-endpoint claims. The 9 findings without a rule, 2 of them blockers, were other gaps between a design and the requirement it should meet, each found in a spec review before any code was written. The spec review is working as the guard. |
| `blocker: #22` | #22 | Spec 005's `--accent` token clashed with how shadcn/ui uses it. Fixed in review; the token contrast tests now cover every token pair. |
| `blocker: #35` | #35 | Five deploy-design blockers in spec 007's review: RBAC scope, seeding a first deploy, the reseed window, the rollback target and run ordering. All fixed before code; spec 007's fire drills and staging checks exercise the deploy paths they touched. |
| `blocker: #57` | #57 | A rollout plan that changed `api/openapi.yaml` without regenerating the web schema. CI's generated-types check (006 R1) already fails such a PR. |
| `blocker: #86` | #86 | `seed -reset` restarted booking IDs that payment keys were built from. Fixed in spec 010 with a random `payment_key`, which its seed reset test covers. |
| `blocker: #102` | #102 | Two shutdown paths ran cleanup on a cancelled context (consumer commits, the relay's advisory unlock). Fixed in spec 012's design. Now category `concurrency`: if it repeats, the PR that logs it proposes a CLAUDE.md rule that cleanup after cancellation runs on a fresh context with a timeout. |
| `blocker: #118` | #118 | A Traefik path rule on `POST /login` missed Server Actions sent to any other page, because Next.js routes an action by its ID, not the URL. Fixed in spec 021's design by limiting in the API, where every route meets; the lesson is in `docs/learn/021-sign-in-limits-and-security-headers.md`. One case so far: if a guard placed in front of the app is bypassed again, the PR that logs it proposes a spec template item that lists every route into the guarded code. |
| `other: concurrency` | #99 | Promoted to the category `concurrency`. |
| `other: design-gap` | #68 | Promoted to the category `design-gap`. |
| `other: scope-creep` | #78 | Promoted to the category `scope-creep`. |
| `other: security` | #78 | Promoted to the category `security`. |
| `other: timezone-handling` | #68 | Promoted to the category `timezone-handling`; P8 now names it. |
<!-- triage:end -->

## Tracking on GitHub

The markdown files are the source of truth: the spec says what to build, [BACKLOG.md](docs/specs/BACKLOG.md) says in what order. GitHub mirrors them so progress is visible at a glance, from spec 007 on:

- **One milestone per spec**, named `NNN Title` and linking the spec. Every issue and PR for that spec goes in it. Milestones 001–006 were backfilled with their merged PRs and closed.
- **One issue per planned PR**, created from the spec's section 9 tasks when the spec is approved, titled `NNN PR n: …`. The PR body says `Closes #<issue>`, so merging closes it. Claude creates the milestone and these issues after the spec PR merges, before PR 1.
- **A project board** (Roomlock, owned by `artaro`) with the columns Todo, In progress and Done. Its built-in workflows add every new issue and PR of this repository, and move an item to Done when its issue closes or its PR merges. No Action or token is needed for that.
- A milestone is closed when its spec is marked Done, by Claude after the Done PR merges.

## Environments

| Environment | Deployed when |
| --- | --- |
| Local | `make up` |
| Staging | Every merge to `main` (automatic) |
| Production | A release tag `vX.Y.Z` is pushed, after manual approval |

Staging is live since spec 007 (https://staging.roomlock.dev). Production comes with spec 017 (see the [backlog](docs/specs/BACKLOG.md)) and is not live yet.

## Why not `dev` / `staging` / `prod` branches?

Long-lived environment branches drift apart, hide integration problems until a big merge, and make it unclear which commit is running where. With trunk-based development every commit on `main` is releasable, and promoting a build is a pipeline step rather than a merge. See [ADR 0002](docs/adr/0002-trunk-based-development.md).
