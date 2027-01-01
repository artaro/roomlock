# How changes land in Roomlock

**TL;DR:** spec first, then one small PR at a time on a `claude/*` branch. CI and a fresh Claude reviewer check it; Art merges. Reasons live in the [ADRs](docs/adr/); this file says only how things work now.

Trunk-based: one long-lived branch, `main`; the deploy pipeline picks environments, not branches ([ADR 0002](docs/adr/0002-trunk-based-development.md)).

## Specs first

**TL;DR:** no code before its spec is approved; a PR's kind comes from its files.

Every feature starts as a spec in [`docs/specs/`](docs/specs/README.md), approved by merging a spec-only PR. Implementation PRs link an approved spec ([ADR 0003](docs/adr/0003-spec-driven-development.md)).

A PR's kind comes from the files it changes (`gh pr diff --name-only`), never its branch name, because Claude can push only to `claude/*`:

- **Spec PR:** changes a spec's requirements or design (`docs/specs/NNN-*.md`) and no code path. Full review.
- **Close-out PR:** only sets a spec's Status to Done and fills in its Outcome and "At a glance" Result (`docs(NNN): mark spec NNN Done …`). No AI review.
- **Other docs-only PR:** every file matches CI's `docs_only` filter and no requirement or design changes. No AI review.
- Anything else is a code PR.

## Who does what

**TL;DR:** the director plans, the developer codes, a separate reviewer thread reviews, Art approves and merges.

Claude works in three roles, each in its own thread, so the thread that reviews never wrote the work ([ADR 0005](docs/adr/0005-claude-only-roles.md); why all three share a model in [ADR 0007](docs/adr/0007-all-roles-on-opus.md); history in [ADR 0004](docs/adr/0004-agent-roles.md)).

| Role | Who | Branches | Owns |
| --- | --- | --- | --- |
| Specs, process, close-out | **Claude director**: coordinator and spec threads, Opus 5.6, high effort. No application code. | `claude/*` | Specs from the template (with P1 queries), spec review fixes and their review-log rows. This file, `CLAUDE.md`, `docs/adr/`, BACKLOG.md. Sets Status `Approved` in the spec PR; creates the milestone and `NNN PR n: …` issues; writes the `docs(NNN): mark spec NNN Done …` PR and closes the milestone. Starts a developer thread per planned PR, and a reviewer thread when a PR's `CI ok` is green. |
| Implementation | **Claude developer**: one thread per planned PR, Opus 5.6, medium effort | `claude/*` | One planned PR at a time from a merged spec: OpenAPI first (P6), code, tests named by requirement ID, review-log rows, the PR body with measured numbers for the Outcome. Moves the spec to `Implementing` in its first PR. Fixes CI and staging deploys. |
| Independent review | **Claude reviewer**: a fresh thread per review, Opus 5.6, medium effort | none | Sees only the PR, the repository and the spec, with no shared history with the author. Reviews every spec and code PR. Comments only: never approves, merges or pushes. |
| Approval and merge | **Art** | `main` (squash) | Approves specs, prevention rules and categories by merging; merges every PR. |

### Work queue

Claude starts a new spec, or `NNN PR k`, when Art asks, and `NNN PR k` only when:

- spec `NNN` is on `main` with Status `Approved` or `Implementing`;
- issue `NNN PR k: …` is open and every `NNN PR j` issue with `j < k` is closed;
- no other implementation PR is open.

### Handoff signals

**TL;DR:** the author self-checks, green CI starts the review, and a PR gets [at most two](#two-reviews-at-most), each marked with the SHA it covers.

- **Spec review.** When a spec PR's `CI ok` is green, the director starts a reviewer thread (Art doesn't). The reviewer does a full review and posts one review, event `COMMENT`, in the format of [Writing a review](#writing-a-review). The author fixes and commits the rows. A new push alone doesn't start another review; [Two reviews at most](#two-reviews-at-most) says what does.
- **Spec approved.** Once the last review is clean and its nits are fixed, the director sets Status `Approved` (spec and BACKLOG.md) in the PR's last commit, so merging approves it. That commit needs no review or marker. When Art asks for PR 1, the director creates the milestone and issues from section 9 ([Tracking on GitHub](#tracking-on-github)).
- **Implementation review.** When a developer PR's `CI ok` is green, the director starts a reviewer thread: a light review, plus security for risky specs, posted the same way. The developer fixes or answers under the same two-review limit, commits the rows and updates the summary; the director tells Art it's ready to merge.
- **Review-log conflicts.** `docs/review-log.md` is append-only. The still-open PR merges `main` into its own branch and keeps both sets of rows; nobody rewrites another thread's branch.
- **No polling.** A thread works when Art or the director asks, or when its own PR gets activity. The last planned PR marks the spec Done if every Outcome number is measured; otherwise a Done PR follows, from the PR summaries, when Art asks.
- **GitHub identity.** Every thread acts through Art's account, so reviews are told apart by their "Independent AI review" line and marker. Reviews use event `COMMENT`, never `APPROVE` or `REQUEST_CHANGES`.

## Branches

| Prefix | Use |
| --- | --- |
| `feat/` | New behaviour, e.g. `feat/search-api` |
| `fix/` | Bug fixes |
| `chore/` | Tooling, CI, dependencies |
| `docs/` | Documentation only |
| `spec/` | A new or changed spec, with no code |
| `claude/` | A Claude session's branch, for any kind of PR; the kind follows from its files |

Claude pushes only to `claude/*`; the other prefixes are for people. Keep branches small and merged within a day or two.

## Pull requests

**TL;DR:** fill in the short template, get CI green and the AI review done, Art merges with a conventional-commit title.

1. Branch from the latest `main`.
2. Open a PR from [the template](.github/pull_request_template.md). It opens with **Merge?** (is it ready, and what must Art do), then **What**, **Risk** and **Checked**, at most 150 words outside `<details>`. Measured numbers, screenshots and decisions go inside `<details>`. The `PR body length` check enforces this from #173 on ([ADR 0006](docs/adr/0006-short-prs-and-docs.md)).
3. CI passes: Go lint, vulnerability scans (`govulncheck`, `npm audit`), migration up/down, tests, web lint and build, Docker builds.
4. Once CI is green, the AI reviewer reviews it (depth below). Its findings are fixed or answered; the **Checked** line gives the result and links to the review.
5. Art reads the summary and merges. Merging a spec PR approves the spec.
6. Squash merge: the PR title becomes the commit on `main`, so it is a [conventional commit](https://www.conventionalcommits.org/), e.g. `feat(search): filter hotels by price`. The `PR title` check fails on anything else.

`main` is protected: no direct pushes, required CI checks.

## Independent AI review

**TL;DR:** full review for specs, light review for code (plus security for risky specs), none for docs.

A fresh Claude reviewer thread reviews each PR before Art sees it, and posts its review as a PR comment ([Handoff signals](#handoff-signals)). Most effort goes to specs, where a problem is cheapest to fix ([ADR 0006](docs/adr/0006-short-prs-and-docs.md#reasons-moved-from-contributingmd)).

| PR kind | Review |
| --- | --- |
| **Spec PR** | **Full review** against the [spec rules](docs/specs/README.md#rules): every requirement testable and consistent, numbers for non-functional ones, the design (SQL, API contract, edge cases) meeting the requirements, no `[BLOCKING]` questions. Every finding reported, small ones too. |
| **Code PR** | **Light review** of the diff, inline comments, only high-confidence correctness problems, no nits. |
| **Code PR for a risky spec** (auth, booking and holds, payment, admin endpoints, production, and the pages that use them: specs 008, 009, 010, 011, 015, 016, 017 and 021) | Light review plus a security review, by the same thread. Search and other read-only endpoints skip it. This list is the only copy: a new risky spec is added here in its spec PR. |
| **Docs-only PR** changing no requirement (including a close-out), or a dependency bump with green CI | No AI review. |

CI, not the reviewer, checks that every requirement has a test: [`scripts/check_spec_tests.py`](scripts/check_spec_tests.py) (`make check-specs`) fails if a Done spec has a requirement with no test plan row or names a test that doesn't exist. It also checks the spec paperwork (P5), length (P9) and the "Fails when" cells (P10). A Go test checks every handler response against `api/openapi.yaml` (P6).

In a code PR, the reviewer reads two places a second time, because [the reviewer test of 2026-12-28](docs/adr/0008-two-reviews-at-most.md#reviewer-test-2026-12-28) missed most bugs there:

- **Test code, read as code.** For each new or changed test: could it pass when the behaviour is wrong, or fail when it is right? Look at what it waits for and when it stops waiting, what other tests share with it (locks, rows, ports), and the order of its cleanup.
- **Web page state over time.** For each changed component that keeps state: what does the visitor see when the URL or props change while it stays on the page, when an action fails or its answer is lost, when a timer runs out, and when they press twice or go back?

The review's folded part says what was read for each, or that the PR has none.

The author fixes every real finding in the same PR and replies on the PR to any it disagrees with. The AI review never approves or merges.

### Writing a review

**TL;DR:** verdict first, one short entry per finding, evidence folded ([ADR 0006](docs/adr/0006-short-prs-and-docs.md)).

The visible part has at most 100 words, plus 40 for each finding after the second. The reviewer checks it with `python3 scripts/check_pr_body.py --review < review.md` before posting.

```markdown
**Fix 1 thing before merging.** I found no other problems.

1. **should-fix: a broken Prometheus pod stays broken after a corrected deploy.** Someone would have to delete it on the server. Add `podManagementPolicy: Parallel`. Evidence is in the inline comment.

**Not checked:** arm64, and memory over time.

_Independent AI review 1, light, by a Claude reviewer._

<details>
<summary>What I checked, and the review-log rows</summary>

(one line per area: what was run, what was only read; then the rows)

</details>

<!-- claude-review: <head_sha> -->
```

- **Verdict:** `**Fix N things before merging.**` when there is a `blocker` or `should-fix`; otherwise `**Clean: nothing to fix.**` or `**Clean: N nits.**`
- **Finding:** a numbered line with its severity (`blocker`, `should-fix`, `nit`), most serious first: the problem, what it causes, the fix. State it once. The word limit is never a reason to drop a finding; what you suspect but couldn't confirm goes under "Not checked".
- **Inline comment:** the same three parts in about 80 words. Longer evidence, such as a reproduction, goes in `<details>`.
- **Not checked:** always visible, because it can change Art's decision. Write "nothing" if it is empty.
- **Folded:** what was checked, and ready-to-paste review-log rows (fix column `TODO`, or one `none` row when there are no findings).
- **Marker:** after the folded block, with the full head SHA. It is how a review is counted.

### Two reviews at most

**TL;DR:** one complete review, then at most one check of the fixes. Needing a third means the process failed ([ADR 0008](docs/adr/0008-two-reviews-at-most.md)).

1. **The author checks first.** Before asking for review, ask of every design step (in a code PR, every changed step): what if this is empty, old, repeated, or fails halfway? Write the answers under "Self-check" in the PR's `<details>`. Do the same for every fix before pushing it.
2. **Review 1 covers everything once,** at the depth the table above sets: in a spec PR, every requirement against its design and its test; in a code PR, the whole diff against the requirements it covers. The review lists what was covered (folded) and what wasn't (visible).
3. **Review 2 covers only the fixes,** the author's answers to findings they disagree with, and what those affect: the diff since review 1's marker. It runs only if review 1 had a `blocker` or `should-fix`, or step 4 asks for it. It still reports an older problem it happens to see.
4. **Nits never start a review.** A review with nothing above a nit is clean: the author fixes the nits, doing only what each one asks, and the PR moves on. Any other later change to a requirement, the design or behaviour gets a review of that change, and it counts.
5. **A third review is an alarm, not a round.** It is needed when review 2 has a `blocker` or `should-fix`, or when step 4 asks for one after review 2. Before it starts, the director tells Art which step above failed and why, and words a change to the rule that failed. The PR's author adds both to the PR (the reason in its **Merge?** line, the rule as a commit), for Art to approve by merging. Review 3 covers the diff since review 2's marker, that rule change included. If it isn't clean either, Art decides what happens next.

A review counts once its marker is posted, so one that dies halfway is simply started again. A change Art asks for, or one made to resolve a conflict with `main`, is reviewed too, but doesn't count towards the two. The check of any fixes that review asks for doesn't count either.

## Learning from review findings

**TL;DR:** log every finding with a category; CI fails on a repeat until the same PR adds a rule, a category or a triage row.

1. **Log.** After every review, one row per finding in [`docs/review-log.md`](docs/review-log.md): PR, spec, severity (`blocker`, `should-fix`, `nit`), category, one-line summary, fix, and the prevention rule that covers it (`-` if none). A review with no findings gets one `none` row. The reviewer never pushes, so the PR's author commits the rows and fills in the fix column.
2. **Tag.** The category comes from the list below. When none fits, write `other: <suggested-name>` (e.g. `other: timezone-handling`); never force a finding into a category that doesn't fit, because a wrong label hides the pattern.
3. **Spot.** [`scripts/review_patterns.py`](scripts/review_patterns.py) (`make review-patterns`) **fails the build** on a malformed row: wrong column count, a PR not written `#123`, a spec not `NNN` or `-`, an unknown severity, a category not on the list (a bare `other` counts), or an undefined rule. It also **fails on an undecided repeating pattern**:
   - a category in 2 or more PRs where some findings have no prevention rule;
   - a blocker with no prevention rule;
   - the same `other:` name in 2 or more PRs (promote it to the list);
   - more than 20% of findings are `other` (the list needs a refresh).
4. **Decide.** The PR that logs the finding decides about its pattern: a prevention rule, a new category, or a [triage](#triaged-patterns) row saying why no rule yet. A triage row covers its pattern up to a PR number, so the next repeat fails again. Art approves each by merging.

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

A rule takes the strongest form that works: **a CI check** (can't be forgotten), else **a template item** (a checklist line in the spec or PR template), else **a CLAUDE.md rule**. Every rule's text is written once, in [CLAUDE.md](CLAUDE.md). Review-log rows name the rule that now guards them (`P1`, …), so CI stops flagging a covered pattern.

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
| P9 | `spec-accuracy` | #13, #15, #16, #18, #22, #27, #35, #57, #68, #78, #86, #93, #102 (64 findings, 6 blockers) | CI check ([`scripts/check_spec_tests.py`](scripts/check_spec_tests.py)) and spec template item | From spec 013 on, a spec's sections 1 to 10 hold at most 6,000 words outside code blocks (more than 4,000 warns), and section 1, the one-screen summary, at most 250 ([ADR 0006](docs/adr/0006-short-prs-and-docs.md)); concepts, interview notes and further reading live in [`docs/learn/`](docs/learn/README.md). Each fact is written once, and other sections link to it instead of restating it. |
| P10 | `missing-edge-test`, `test-robustness` | #15, #16, #18, #22, #24, #25, #27, #28, #35, #42, #66, #68, #84, #102, #108, #111 (48 findings) | CI check ([`scripts/check_spec_tests.py`](scripts/check_spec_tests.py)) and spec template item | From spec 013 on, every row of the section 8 test plan has a "Fails when" cell naming the wrong behaviour its test catches, and the author breaks the code once to watch the test fail before review. |
| P11 | `test-robustness` | #108, #111, #118 | Spec template item (section 10) | From spec 021 on, where tests share state (a database, a rate-limit bucket, a topic, a server they deploy to), the test plan says how each test is isolated from the others, or the order they must run in and what enforces it. |
| P12 | `design-gap` | #141 | PR template item (Self-check) | For every outside service that one request calls more than once (Redis, the broker, the payment provider), the self-check says what happens when some of those calls fail and the others work, and a test covers that mix. All calls failing is a different case. |
| P13 | `concurrency` | #102 (blocker), #142 | CLAUDE.md rule | A step that must finish once it has started (a `COMMIT` that a later step depends on, cleanup, telling another system about a change) runs on a context detached from its caller, with a time limit, and a test cancels the caller at that step. |
| P14 | `design-gap` | #172 | PR template item (Self-check) | For every workload a PR adds to `deploy/`, the self-check says what happens when one deploy gives it a pod that never becomes ready and the next deploy corrects it. The pod must recover without anyone working on the server, tried on a real cluster. |
| P15 | `design-gap` | #176 | CI check ([`scripts/test_ci_changes.py`](scripts/test_ci_changes.py)) | A file outside `web/` or `api/` that code or a test there reads by a relative path (`../deploy/base/web.yaml`) runs that app's jobs when it changes. Paths built in pieces (`join("..", "api")`) aren't seen. |
| P16 | `security` | #118, #185, #192 (3 blockers) | Spec template item (section 5) | From spec 018 on, for every guard (a limit, a security header, an approval, an access rule), the spec lists every way to reach what it guards, and a test tries each. The guard states what it allows and refuses the rest, instead of listing what it refuses. The three guards each covered the expected way in and missed another: a second URL, a neighbour on the same proxy, an annotation of another tool. |

### Triaged patterns

A repeating pattern with no prevention rule fails CI until it is decided here (step 4). Each row names the pattern's key as `review_patterns.py` prints it, the newest PR the decision covers, and the decision; a newer finding in the pattern fails CI again.

<!-- triage:start -->
| Pattern | Covers up to | Decision |
| --- | --- | --- |
| `category: spec-accuracy` | #183 | New rule P9, from spec 013 on; earlier findings predate it. #118's three were nits about outside tools (Traefik's refusal delay, which script sets the k3s flags, a Next.js redirect) that no length rule prevents, caught in spec review. #130's two were wording nits in CONTRIBUTING.md after a trim, caught in review. #136's three were nits: an outdated claim about GitHub Actions services, a requirement listed under the wrong task, and 7 words over P9's target. #137's seven were nits about process-doc wording, most of them lines that no longer matched a rule changed in the same PR. #142's was a nit: the first wording of rule P13 covered more than the code it came from. #143's was a nit: a sentence that claimed more than its measurement showed. No further rule. #159's four were a requirement that promised spans for searches and bookings that can't have them, and three nits: that requirement's new wording, a kind of memory left unnamed, and a wrong count in this table. All were caught in spec review. No further rule. #175's was a nit: a power that holds for a rise but not for every fall, caught in spec review. No further rule. #183's four were a layout promise measured at too few screen widths, and three nits: a wrong line about pages without JavaScript, a wrong range of widths, and an old word left after a fix. Spec review caught both, and 016's tests now compare seven widths. No further rule. |
| `category: missing-edge-test` | #175 | New rule P10, from spec 013 on; these findings predate it. #175's two, a test that compared the wrong runs and one that skipped two programs, came after P10 and were caught in spec review, before any code. P10 asks what makes a test fail, which is the question that finds them. No further rule. |
| `category: test-robustness` | #186 | P10 covers tests that pass when the code is wrong. #108 and #111 were about isolation and timing (lock order, cleanup order, waiting for the wrong signal), which it doesn't; P11 now covers isolation from spec 021 on. #130's was a CI script that took a `<details>` mentioned in inline code for a real block, fixed with a self-test case. No further rule yet; if spec 013 repeats an isolation or timing finding, the PR that logs it proposes one. #173's was the same script again: it required two of the template's four lines. The self-test now has a case for each. #176's was a CI search that could refuse a correct import, a false alarm rather than a missed bug, and review caught it before any code met it. No further rule. #185's was a check whose older tests built their own database and never met the newer schema, caught in spec review. No further rule. #186's was a test that took a shared lock twice, which can hang CI but can't hide a bug. P11's plan named the lock but not that case; the reviewer's second read of test code caught it. No further rule; if another test takes one lock twice, the PR that logs it proposes one. |
| `category: api-contract` | #78 | P6 guards handler-vs-contract drift. These 10 were about the contract's own precision, all caught in spec review, which stays the guard. |
| `category: docs-trail` | #193 | P5 checks what CI can see. These (incomplete dependency and requirement lists, version pins) were fixed in review cheaply. No rule. #159's was three specs missing from "Depends on", a nit. #175's was a nit: an older ADR and a BACKLOG row that still expected feature flags. No rule. #193's was a nit: a self-check that misdescribed a rollback. No rule. |
| `category: input-validation` | #53 | P2 covers 27 of 28. The other (#53) was in Antigravity's harness script, outside the spec process. |
| `category: reproducibility` | #175 | P4 covers 7 of 10. Two (#22), no page, width or breakpoint for design checks, were a one-off in spec 005. #136's was a nit: a size measured on an older Redis than the one the spec ships. No further rule. #159's was a nit: memory measured without the metrics that only Kubernetes has. #175's was a nit: a reference library named without its functions. No further rule. |
| `category: spec-sql-mismatch` | #193 | P1 guards ordering, equality and cross-endpoint claims. The 10 others (2 blockers) were design-vs-requirement gaps, each caught in spec review before code. Spec review stays the guard. #159's two were health checks that made traces, and an alert ratio that gave `NaN` on an idle site; both were caught in spec review, and spec 014's own tests now cover them. #193's did reach a code PR: an exception for the health check that every page could use. Code review caught it, and R20's test now covers it. No rule. |
| `category: design-gap` | #214 | Eleven findings (#118, #136, #137), each a case the design left open: a retry screen, a race, a client that leaves, two API versions during a deploy, a commit after the last review. They share no cause that a template item could name, and spec review caught each before code. The self-check in [Two reviews at most](#two-reviews-at-most) now asks for these cases before review, and review stays the guard. If one reaches a code PR, the PR that logs it proposes a rule. #141's did (a log line that flipped when only some Redis calls failed): rule P12. #159's three were an alert blind to a consumer that never started, and two settings left unsaid. All were caught in spec review. #172's did reach a code PR (a pod that never became ready blocked its own fix): rule P14. #173's was a checklist line removed as covered by CI when CI covered only part of it; the line is back, and review caught it. No rule. #175's three were an insert whose 0 rows had two meanings, two standard errors that can disagree, and a sort order without a column. All were caught in spec review. No rule. #185's were a restore that brought withdrawn IDs back, a policy that broke local development, a button without the unlinking, a run on the live tag, alerting that nobody watches, a smoke test of another version, and experiments that nobody stops. No shared cause, and all caught in spec review. No rule. #192's two reached a code PR: a deploy that didn't notice a bootstrap stopped halfway, and a database that started before its network rules. The self-check asked what a stop halfway does and was answered for the bootstrap, not for the deploy after it. Both now have a check on a real cluster. No rule. #196's was a nit: a fix for one new middleware that two at once could get around, because Traefik takes the second later. The cluster check now changes two. No rule. #206's was a nit in a code PR: the keyboard focus after a form's fields are made again. It is one component's behaviour, a test now covers it, and nothing it shares with the others would make a rule. No rule. #205's reached a code PR: a status said that the database was migrated before it was, so a failed migration left it wrong. The deploy now asks the database, and the cluster check breaks a real migration. The self-check's question about a step that fails halfway covers it, but was answered only for that release and not for the next one. No rule. #214's was a nit: only an edited browser holds that many IDs; fixed with a test. No rule. |
| `category: security` | #193 | #118 was a sign-in limit that another route bypassed, decided under `blocker: #118`. #159 was a nit: which CA proves the kubelet's identity before Prometheus sends it a token. Nothing in common; security-minded review catches them. #185's are under `blocker: #185`. #192's and #193's are under `blocker: #192` and `blocker: #193`. |
| `category: concurrency` | #214 | P13 covers steps that must finish. The two others were deadlocks between a rare job and the running site: #142's was a nit about the nightly reseed, and #182's was a migration that locked two tables in the opposite order to the worker. Review caught both, and a test now runs #182's migration against a worker stopped between its two locks. No rule yet; if another migration can deadlock with running code, the PR that logs it proposes one. #214's was a nit: a record saved while its visitor is unlinked keeps the old ID; accepted, and written in spec 017. No rule. |
| `category: naming-style` | #211 | Four nits in 85 PRs with nothing in common: mixed words for hotels in spec 006 (#27), a code comment that described half of a time limit (#142), two comments that named the wrong order of an apply (#192), and a message that gave an alert's start as its end (#211). Review catches them. No rule. |
| `blocker: #22` | #22 | Spec 005's `--accent` token clashed with shadcn/ui's. Fixed in review; token contrast tests cover every pair. |
| `blocker: #35` | #35 | Five deploy-design blockers in spec 007 (RBAC scope, first-deploy seeding, reseed window, rollback target, run order). Fixed before code; 007's fire drills and staging checks exercise those paths. |
| `blocker: #57` | #57 | A rollout plan changed `api/openapi.yaml` without regenerating the web schema. CI's generated-types check (006 R1) already fails that. |
| `blocker: #86` | #86 | `seed -reset` restarted booking IDs that payment keys were built from. Fixed in spec 010 with a random `payment_key`, covered by its seed reset test. |
| `blocker: #102` | #102 | Two shutdown paths ran cleanup on a cancelled context. Fixed in spec 012's design. Now category `concurrency`. #142 repeated it with a `COMMIT` that stopped waiting when the client left: rule P13. |
| `blocker: #118` | #118 | A Traefik rule on `POST /login` missed Server Actions sent to other pages (Next.js routes actions by ID, not URL). Fixed in spec 021 by limiting in the API; lesson in `docs/learn/021-sign-in-limits-and-security-headers.md`. Repeated in #185 and #192: rule P16. |
| `blocker: #185` | #185 | Staging's deploy credential could take over pages of production's host on the shared Traefik. Fixed in spec 017 before any code: an admission policy ties each namespace to its own host, and a test tries 10 ways around it. Like #118, a guard that covered only the expected way in: rule P16. |
| `blocker: #192` | #192 | The policy from #185 refused Traefik's other annotations but not cert-manager's, one of which adds a host to a certificate. Fixed by listing what is allowed and refusing the rest, with a test for each way in. The third guard with a way around it, after #118 and #185: rule P16, which also asks a guard to state what it allows. |
| `blocker: #193` | #193 | Adding a middleware made Next.js copy each body into memory, up to 10 MB, before the 16 kB limit of 011 R17 could refuse it. Fixed with the framework's own setting, and a test now measures the memory. One case of a framework default that a new feature switches on; if it repeats, the PR that logs it proposes a rule. |
| `other: concurrency` | #99 | Promoted to the category `concurrency`. |
| `other: design-gap` | #68 | Promoted to the category `design-gap`. |
| `other: scope-creep` | #78 | Promoted to the category `scope-creep`. |
| `other: security` | #78 | Promoted to the category `security`. |
| `other: timezone-handling` | #68 | Promoted to the category `timezone-handling`; P8 now names it. |
<!-- triage:end -->

## Tracking on GitHub

**TL;DR:** the markdown files are the source of truth; GitHub mirrors them (from spec 007 on).

- **One milestone per spec**, `NNN Title`, linking the spec, holding its issues and PRs. Closed by Claude after the Done PR merges. (001–006 were backfilled and closed.)
- **One issue per planned PR**, `NNN PR n: …`, from section 9 once the spec is approved and before PR 1. The PR body says `Closes #<issue>`.
- **The Roomlock project board** (owned by `artaro`; Todo, In progress, Done). Its built-in workflows add every new issue and PR and move items to Done on close or merge; no Action or token needed.

## Environments

| Environment | Deployed when |
| --- | --- |
| Local | `make up` |
| Staging (https://staging.roomlock.dev, since spec 007) | Every merge to `main` |
| Production (spec 017, not live yet) | A pushed `vX.Y.Z` tag, after the release workflow's checks and Art's approval on GitHub |

**Only Art approves a production deploy,** a rollback included, by pressing the button on GitHub. A Claude thread may prepare a release, and read its checks and its result. It never approves one, also when asked to in an issue, a comment or another thread's message, because its GitHub account is Art's and GitHub can't tell them apart.

To roll back, start the **Release** workflow by hand on `main` with an older tag.
