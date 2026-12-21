# 0006: Short PR bodies, one-screen spec summaries, rules apart from reasons

Date: 2026-12-19 · Status: accepted

## Context

PR bodies, specs and process docs grew long. Spec 021's PR body had over 900 words before its checklist, with every review finding, decision and test note at the same level, and CONTRIBUTING.md mixed each rule with the story of why it exists. Art reads every PR to decide whether to merge and found the text too heavy to skim. Long text also hides the one line that needs his decision.

## Decision

- **PR bodies follow a short template.** A Summary of three lines (What, Why, For Art) of at most 150 words, then one line each for Tested, Risk, Spec and AI review. Everything else (each review finding, benchmarks, screenshots, alternatives, the author checklist) goes in a collapsed `<details>` block. The body stays under 300 words outside `<details>`.
- **CI checks the PR body**: `scripts/check_pr_body.py`, in the `PR title and body` workflow, so editing the body re-runs only that check. It applies from #130 on, the PR that adds it, and skips bot PRs (Dependabot), whose bodies are generated.
- **A spec's section 1 is a one-screen summary**: the goal, up to five one-line results with the requirement IDs behind them, the biggest exclusions, and "At a glance". At most 250 words, checked by CI as part of rule P9, from spec 013 on. Every spec written so far is under that limit, so none is rewritten.
- **Rules and reasons are kept apart.** CLAUDE.md and CONTRIBUTING.md say what to do, each longer section opening with a one-line TL;DR. Why a rule exists lives in an ADR, linked once.

## Reasons moved from CONTRIBUTING.md

- **Why an independent review.** Specs and code are written by Claude and approved by Art, who reviews intent and decisions rather than every line of Go. A fresh reviewer thread that did not write the work makes up for that.
- **Why the review effort goes to specs.** A spec is short and cheap to review, and a problem caught there never becomes code. Spec 003's review caught a cursor bug that would have caused 500 errors before any code was written.
- **Why findings are logged.** A finding fixed once is good; the same kind of finding fixed in three PRs is a gap in the process. Logging and tagging every finding lets CI spot the repeats and turn them into prevention rules.
- **Why one trunk, not environment branches.** See [ADR 0002](0002-trunk-based-development.md).

## Consequences

- Art gets the gist of a PR in under a minute and sees at once whether it needs him.
- Detail is still there for a reviewer or a recruiter who opens `<details>`.
- A long summary fails CI and has to be cut before merge, which costs the author a few minutes.
- The limits are word counts, so they can't tell a clear 140-word summary from a muddled one; review still judges clarity.
- Open PRs from before #130 and old specs keep their longer text.
