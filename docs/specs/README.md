# Specs: how Roomlock is built

Roomlock is built with **spec-driven development (SDD)**. Before any feature is coded, a written spec says what it does, why, how, and how we will know it works. Code only starts once the spec is reviewed and approved.

The specs have two jobs:

1. **Contract.** A spec is the agreement that implementation PRs are checked against.
2. **Learning trail.** Read in order, from `001` to the last one, the specs teach how a production-style system is built from an empty repo. Each one explains the concepts it uses, the alternatives considered, and what was learned afterwards.

The ordered list of specs is in [BACKLOG.md](BACKLOG.md). New specs start from [_template.md](_template.md).

## Lifecycle

```
Not started ──► Draft ──► In review ──► Approved ──► Implementing ──► Done
            (spec PR)     (merged)     (impl PRs)      (outcomes recorded)
```

| Status | What it means | Who moves it |
| --- | --- | --- |
| Not started | Listed in the backlog, no spec file yet | Author |
| Draft | Being written on a branch (Claude's are `claude/*`) | Author |
| In review | A PR containing only the spec is open | Author |
| Approved | Spec PR given a full review by the independent AI reviewer, then approved and merged by the owner. No open question that affects a requirement may remain | Reviewer (Art) |
| Implementing | One or more implementation PRs reference the spec. Each one passes CI (including the spec-to-test check) and a light AI review before the owner merges it | Author |
| Done | All requirements pass, the "Outcome" section is filled in with real numbers and lessons, and "At a glance" has its Result | Author, then reviewer confirms |

## Rules

1. **No code without an approved spec.** An implementation PR must link an Approved spec. Exempt: dependency bumps, docs, tooling, and small fixes. A small fix restores behaviour an existing spec already describes; a change that adds or alters behaviour needs a spec, or a spec change (rule 5).
2. **One spec, one reviewable idea.** A spec should be implementable in about 1 to 5 PRs. If it is bigger, split it.
3. **Requirements have IDs** (`R1`, `R2`, …) and each one is testable. Tests name the requirement they cover: `TestHold_R3_NoOversellUnderConcurrency` in Go, `test('R3: …')` in Playwright, a `req:R3` tag on k6 scenarios.
4. **Implementation PRs say which requirements they cover** ("Implements 006 R1–R4").
5. **Changing an approved spec** goes through a small PR that edits the spec and adds a line to its Changelog. The spec always matches what was built.
6. **Done means proven.** Each requirement maps to a test or a measured result written into the spec.
7. **API contract first.** Every spec that adds or changes an HTTP endpoint includes the OpenAPI change, starting with 002. The web client is generated from it (spec 006).
8. **Numbers, not adjectives.** Non-functional requirements state a target and the conditions it is measured under. "Fast" or "heavy load" is not a requirement; "p95 under 200 ms at 100 requests/s" is.
9. **No open questions at approval.** A question that changes a requirement must be answered, and the requirement updated, before the spec PR is merged. Questions that don't affect requirements may stay in section 10.
10. **Short contract.** From spec 013 on, section 1 is a one-screen summary of at most 250 words, sections 1 to 10 stay under 4,000 words outside code blocks, and CI fails above 250 and 6,000 (rule P9). Concepts, interview notes and further reading live in [docs/learn/](../learn/README.md), and every test plan row says when its test fails (rule P10).
11. **Independent review before handover.** Spec PRs get a full review by a fresh AI reviewer; implementation PRs get a light one, plus a security review for risky specs. CI checks that every requirement's tests exist. See [CONTRIBUTING.md](../../CONTRIBUTING.md#independent-ai-review).

## How to read a spec for learning

Each spec opens with a one-screen summary: its goal, what ships, what is left out, and **At a glance** (the key decision, the measured result, and the section to read first). Read that to know in a minute what a spec did and where its hard part is.

Each spec follows the same order, so you can read them like chapters:

1. **Why**: the problem, in plain words.
2. **Concepts**: what you need to understand first, explained from scratch, with links (from spec 013 on, in [docs/learn/](../learn/README.md)).
3. **Requirements**: exactly what must be true.
4. **Design**: how it works, including diagrams and SQL.
5. **Alternatives and trade-offs**: what else we could have done and why we didn't.
6. **Test plan**: how each requirement is proven.
7. **Outcome**: written after it ships, with real numbers and what surprised us.
8. **Interview notes**: how to explain this in two minutes.
