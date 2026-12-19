# 0004: Agent roles and review depth

Date: 2026-12-19 · Status: superseded by [ADR 0005](0005-claude-only-roles.md) on 2026-12-19 (recorded decisions made on 2026-12-05 and 2026-12-11)

## Context

Roomlock is written by AI agents and approved by one person, Art, who reviews intent and decisions rather than every line of Go. The work needs an independent check, and every check costs time and plan quota. Who writes, who reviews and how deeply changed several times while specs 002 to 012 were built, and CONTRIBUTING.md told that story in its rules. This ADR records the decisions and their history, so CONTRIBUTING.md can describe only how things work now.

## Decision

- **Claude is the project manager and the developer.** It writes specs, docs, milestones, code and close-outs, on `claude/*` branches.
- **Antigravity is the independent reviewer, and only that.** A fresh reviewer subagent from a different vendor than the author reviews Claude's spec and code PRs. It posts comments as `roomlock-reviewer[bot]`, and never approves, merges or pushes. Art starts every review by hand.
- **Art approves and merges every PR.**
- **Review depth follows the kind of PR:** a full review for spec PRs, a light review of the diff for code PRs plus a security review for risky specs, and no AI review for docs-only PRs or dependency bumps with green CI.

## History

| When | What changed | Specs and PRs affected |
| --- | --- | --- |
| From #14 | Independent AI review starts. Specs 002 and 003 get a full review on every PR. | 002, 003 |
| 2026-12-05 | The lighter scheme above, to cut review cost. Claude writes specs and code; reviews are done by a fresh Claude subagent (`/code-review` at low effort for code PRs, plus `/security-review`). | 004 to 007 |
| 2026-12-11, first decision | Roles swapped: Antigravity plans and reviews, Claude codes (#64). | Specs 008 and 009 written by Antigravity; spec 020's PR 1 by Antigravity |
| 2026-12-11, second decision | Claude plans and codes, Antigravity only reviews (#79). | Claude takes 009 over from the Approved step, writes spec 020's PRs 2 and 3, and everything after |

## Consequences

- The reviewer never wrote the work it reviews, and two vendors' models tend to miss different things.
- Art reviews intent and decisions, so line-by-line checking rests on the AI review and on CI: the spec-to-test check, the API contract test and the review-log patterns.
- Starting every review by hand keeps cost inside the plans' quota, at the price of Art's attention on each PR.
