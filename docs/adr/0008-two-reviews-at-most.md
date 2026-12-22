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
