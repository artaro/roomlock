# 0007: All Claude roles on Opus 5.6

Date: 2026-12-22 · Status: accepted (replaces the model choices in [ADR 0005](0005-claude-only-roles.md); the rest of it stands)

## Context

ADR 0005 put the director and reviewer on Opus 5.5 and the developer on Sonnet 5.5. Newer Claude models are now available. On 2026-12-22 Art decided to move from 5.5 to 5.6 and to use Opus for every role, with no Sonnet.

## Decision

- **Director, reviewer and developer all run on Claude Opus 5.6.**
- **Effort levels are unchanged:** director high, reviewer medium, developer medium.
- What each role does, and who approves and merges, is unchanged from ADR 0005.

## Consequences

- Developer and reviewer now share a model and an effort level, so a review's independence comes only from its fresh thread, which never saw the author's conversation. ADR 0005 also counted on a different model. The two are more likely to share blind spots, so CI's checks (spec-to-test, API contract, review-log patterns) matter more as the backstop.
- All of the work, including the code, now counts against the Opus usage on Art's Claude plan.
