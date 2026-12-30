# Roomlock: rules for AI authors

The repository rules every Claude thread follows, whatever its role. Process: [CONTRIBUTING.md](CONTRIBUTING.md). Reasons: the [ADRs](docs/adr/). Each rule's ID is defined in CONTRIBUTING.md's [prevention rules](CONTRIBUTING.md#prevention-rules); change one only through a PR Art approves.

Roles ([ADR 0005](docs/adr/0005-claude-only-roles.md), models in [ADR 0007](docs/adr/0007-all-roles-on-opus.md), [Who does what](CONTRIBUTING.md#who-does-what)): **director** (Opus 5.6, high) writes specs, docs, milestones and close-outs, no code; **reviewer** (Opus 5.6, medium) reviews PRs from a separate thread; **developer** (Opus 5.6, medium) writes the code.

## Before you start

- No code without an Approved spec in [docs/specs/](docs/specs/README.md), in [BACKLOG.md](docs/specs/BACKLOG.md) order. Tests name their requirement: `TestX_R3_...` in Go, `'NNN R3: ...'` in web tests.
- Run `make check-specs` and `make review-patterns` before pushing. CI fails on what they fail on.
- Before asking for review, and again for every fix, fill in the PR's "Self-check". A PR gets [at most two reviews](CONTRIBUTING.md#two-reviews-at-most); needing a third is a process failure to report to Art.

## Writing short ([ADR 0006](docs/adr/0006-short-prs-and-docs.md))

- **PR bodies** follow [the template](.github/pull_request_template.md): Merge?, What, Risk, Checked, at most 150 words outside `<details>`. CI checks it (`scripts/check_pr_body.py`).
- **Reviews** open with the verdict and fold the evidence: [Writing a review](CONTRIBUTING.md#writing-a-review). Run `python3 scripts/check_pr_body.py --review < review.md` before posting.
- **Specs:** section 1 is the one-screen summary (rule P9).
- **Docs:** rules here and in CONTRIBUTING.md, reasons in ADRs. Write each fact once and link to it.

## Writing a spec (P1 to P4, P9 to P11, P16; the template has the checklist)

- **P1:** run every ordering, equality or cross-endpoint consistency claim against seed data and paste the query and its result into the spec. A column cast to text for output gets a new name.
- **P2:** for every input, state what happens when it is repeated, empty, malformed, too long or at a boundary, and the order of checks when several fail.
- **P3:** for every value that can be NULL or missing, say what Go scans it into and what the JSON shows (`null`, `[]`, or absent).
- **P4:** every performance requirement names the exact request, data, request count and warm-up.
- **P9:** from spec 013 on, section 1 is at most 250 words, and sections 1 to 10 stay under 4,000 words outside code blocks; CI fails above 250 and 6,000. Concepts, interview notes and further reading go in `docs/learn/NNN-slug.md`. Write each fact once and link to it from other sections.
- **P10:** from spec 013 on, every test plan row fills in "Fails when": the wrong behaviour its test catches. Break the code once and watch each new test fail before review.
- **P11:** from spec 021 on, where tests share state (a database, a rate-limit bucket, a topic, a server they deploy to), the test plan says how each test is isolated, or the order they must run in and what enforces it.
- **P16:** from spec 018 on, for every guard (a limit, a security header, an approval, an access rule), list every way to reach what it guards, and test each. The guard states what it allows and refuses the rest.

## Enforced by CI (P5, P6, P15)

- **P5:** a spec's Status matches its BACKLOG.md row in the same PR; no `[BLOCKING]` question once Approved; a Done spec lists its Implementation PRs and fills in "11. Outcome"; from In review on, section 1 ends with "At a glance" (its Key decision, and its Result once Done).
- **P6:** change `api/openapi.yaml` first, then the handler. `contract_test.go` fails on any response field, status or null the contract doesn't describe, and on a documented status with no test case.
- **P15:** when code or a test in `web/` or `api/` reads a file outside its own folder, `scripts/ci_changes.py` counts that file as that app, so its jobs run when the file changes. `scripts/test_ci_changes.py` fails if it doesn't.

## Code rules (P7, P8, P12 to P14)

- **P7:** a GitHub Actions step that pipes (`cmd | tee file`) sets `shell: bash`. The default shell has no `pipefail`, so a failed `cmd` shows green.
- **P8:** only `YYYY-MM-DD` strings cross the Next.js server-to-client boundary, never `Date` objects: a `Date` serialised on the server shifts the day for users west of UTC. Test date logic with a timezone like `America/Los_Angeles`.
- **P12:** for every outside service one request calls more than once, the PR's self-check says what happens when some of those calls fail and others work, and a test covers that mix.
- **P13:** a step that must finish once it has started, such as a `COMMIT` that a later step depends on, cleanup, or telling another system about a change, doesn't stop when the client or the process's context is cancelled: it runs on `context.WithoutCancel` with a time limit, and a test cancels the caller at that step.
- **P14:** for every workload a PR adds to `deploy/`, the self-check says what happens when a deploy gives it a pod that never becomes ready and the next deploy corrects it: the pod must recover without anyone working on the server. Try it on a real cluster, such as k3s in Docker.

## Working style (ponytail, caveman)

Style defaults from [.claude/skills/](.claude/skills/README.md), not prevention rules.

- **ponytail** (code): the smallest change that fully meets the Approved spec. This file wins: every requirement still gets its named test, and scope is argued in the spec PR, not a code PR.
- **caveman** (chat replies only): everything kept in the repository or on GitHub (specs, code, comments, commits, PR bodies, reviews, review-log rows, docs) is full, plain English, because recruiters read it. So are questions to Art, security warnings and steps that can't be undone.

## Review log

After a review, append one row per finding to docs/review-log.md. The category is on CONTRIBUTING.md's list, or `other: <kebab-case-name>`; a bare `other` fails CI. A repeating pattern fails CI until the same PR adds a prevention rule, a category, or a [triage](CONTRIBUTING.md#triaged-patterns) row, for Art to approve by merging.
