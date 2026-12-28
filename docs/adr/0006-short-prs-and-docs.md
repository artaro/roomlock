# 0006: Short PR bodies, one-screen spec summaries, rules apart from reasons

Date: 2026-12-19 · Status: accepted, updated 2026-12-28 ([below](#update-2026-12-28-reviews-too-and-the-decision-first))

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

## Update 2026-12-28: reviews too, and the decision first

This replaces the PR template and limits above; the rest stands.

**Why.** Art still found PRs and reviews too long and slow to get to the point. Over the six reviewed code PRs from #165 to #172, a PR body showed a median of 195 words and a first review 543. Reviews had no limit, and a clean one was as long as the others, because its list of what was checked was in plain view. In PRs, what Art had to do came third.

**What changed.**

- A PR opens with **Merge?**, then What, Risk and Checked, at most 150 words outside `<details>`. The checklist keeps only what CI can't see.
- A review opens with its verdict and folds its evidence, at most 100 visible words plus 40 for each finding after the second ([Writing a review](../../CONTRIBUTING.md#writing-a-review)). "Not checked" stays visible, so a short review can't hide a shallow one.
- `scripts/check_pr_body.py` checks both. CI runs it on PR bodies from #173 on; the reviewer runs it with `--review` before posting, because CI doesn't see reviews.

**Where it comes from.** Google's guides ask for a [short first line that stands alone](https://google.github.io/eng-practices/review/developer/cl-descriptions.html) and [a severity on each comment](https://google.github.io/eng-practices/review/reviewer/comments.html). GitHub asks people to [cut an agent's PR text](https://blog.github.com/ai-and-ml/generative-ai/agent-pull-requests-are-everywhere-heres-how-to-review-them/) before review. No source gives an ideal length: the limits come from rewriting #171 and #172.

**How we'll know it works.** After five PRs, count the visible words again and ask Art whether the first two lines were enough to decide.
