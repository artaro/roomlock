# 0008: At most two reviews per PR

Date: 2026-12-22 · Status: accepted (the roles in [ADR 0005](0005-claude-only-roles.md) stand)

## Context

On a spec PR, every new head commit got a new review until one was clean; code PRs already stopped at two rounds. Spec 013's PR (#136) took three:

- **Review 1:** 10 findings, 3 of them should-fix, mostly cases the author had not thought through, such as a cached page holding `null`.
- **Review 2:** 3 findings. Two came from the wording of the fixes, and one of those could have shown a sold room. The third had been there from the start, and review 1 missed it.
- **Review 3:** the spec was 7 words too long.

Art's view: many reviews on one PR mean the author, the reviewer or both didn't do their best work the first time, and needing a third means the way of working is in danger.

## Decision

One complete review, then at most one check of the fixes. The author self-checks before each. Needing a third review is an alarm that Art hears about, and the rule that failed is changed. The steps are in [CONTRIBUTING.md](../../CONTRIBUTING.md#two-reviews-at-most).

The second review stays because it caught a real bug that a fix had introduced.

## Consequences

- Authors spend more time before the first review, and reviewers write down what they covered, so a gap can be traced to the step that missed it.
- Fixes to nits are no longer reviewed. The self-check and CI are what guard them. Any other later change to a requirement, the design or behaviour still gets a review.
- No CI check enforces the self-check. If it gets skipped, that is the first rule to strengthen.
- **How we'll know it works:** the four spec PRs before #136 (#86, #93, #102, #118) took two reviews each, and #136 took three; compare the next spec PRs with those. Spec 012's four code PRs took one each; compare spec 013's with that. Count the alarms too: each third review needed.

## Reviewer test (2026-12-28)

With at most two reviews, what the first one misses mostly reaches `main`. So we measured it: a fresh reviewer read 13 old code PRs, once each, with 18 bugs whose answers we knew (16 real, 2 planted).

- **Result:** it caught 8 of 18, raised no false alarms, and found 8 real problems nobody had logged.
- **Weak spots:** bugs in test code (0 of 4) and web page state over time (1 of 5). It caught 7 of the other 9.
- **Limits:** one run per PR, with no database or web packages, so it could read those tests but not run them.

**Change:** a code review now reads those two places a second time ([Independent AI review](../../CONTRIBUTING.md#independent-ai-review)). The review stays light: this is a second look at two places, not a third review.

**How we'll know it works:** those 18 answers are now known, so a fair re-test needs new bugs. Until then, compare how many `test-robustness` and web state findings come from reviews, and how many bugs of those kinds are found after a merge.
