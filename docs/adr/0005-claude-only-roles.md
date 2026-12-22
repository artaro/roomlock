# 0005: Claude-only roles, split by model

Date: 2026-12-19 · Status: accepted (supersedes [ADR 0004](0004-agent-roles.md)); model choices replaced by [ADR 0007](0007-all-roles-on-opus.md) on 2026-12-22

## Context

Since 2026-12-11 Claude planned and coded, and Antigravity reviewed every spec and code PR from a different vendor (ADR 0004). In practice that meant two tools, two plans and two sets of instructions to keep in step (`AGENTS.md`, the `.agents/` harness and its own copy of the risky-spec list), and Art had to start every review by hand. On 2026-12-19, in the middle of spec 012 (after #111 merged), Art decided to use Claude as the only AI and to split the work by role and model instead of by vendor.

## Decision

- **Director (spec and project manager): Claude Opus 5.5, high effort.** The project's coordinator and its spec threads. Writes specs, BACKLOG.md, ADRs, process docs, milestones and issues, and the close-out PRs. Writes no application code.
- **Reviewer: Claude Opus 5.5, medium effort.** A separate thread with no shared history with the author, started for each review. A full review on spec PRs; a light review plus a security review (for risky specs) on code PRs. It posts one PR review as a comment, never approves, merges or pushes.
- **Developer: Claude Sonnet 5.5, medium effort.** One implementation thread per planned PR. Writes the code, tests and review-log rows, and fixes CI.
- **Art approves and merges every PR**, as before.
- **Reviews start without Art.** When a PR's `CI ok` is green, the coordinator starts the reviewer thread; Art no longer runs reviews by hand.
- **Antigravity is retired.** `AGENTS.md` and `.agents/` are removed. The risky-spec list lives only in CONTRIBUTING.md.
- Review depth per kind of PR is unchanged from ADR 0004.

## Consequences

- One set of instructions (CLAUDE.md, CONTRIBUTING.md) and one copy of the risky-spec list, so nothing can drift.
- Independence now comes from a fresh thread that never saw the author's conversation, on a different model and effort from the developer, rather than from a different vendor. Two Claude models may share blind spots that a second vendor would not; CI's checks (spec-to-test, API contract, review-log patterns) stay the backstop.
- Reviews no longer wait for Art to start them, so a PR reaches Art already reviewed.
- Every role runs on Art's Claude plan, so its usage limits now cover the reviews too.
- Specs and review-log rows written before this date still name Antigravity and `roomlock-reviewer[bot]`; they are history and stay as written.
