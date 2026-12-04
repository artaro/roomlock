# Specs: how Roomlock is built

Roomlock is built with **spec-driven development (SDD)**. Before any feature is coded, a written spec says what it does, why, how, and how we will know it works. Code only starts once the spec is reviewed and approved.

The specs have two jobs:

1. **Contract.** A spec is the agreement that implementation PRs are checked against.
2. **Learning trail.** Read in order, from `001` to the last one, the specs teach how a production-style system is built from an empty repo. Each one explains the concepts it uses, the alternatives considered, and what was learned afterwards.

The ordered list of specs is in [BACKLOG.md](BACKLOG.md). New specs start from [_template.md](_template.md).

## Lifecycle

```
Draft ──► In review ──► Approved ──► Implementing ──► Done
            (spec PR)     (merged)     (impl PRs)      (outcomes recorded)
```

| Status | What it means | Who moves it |
| --- | --- | --- |
| Draft | Being written on a `spec/NNN-slug` branch | Author |
| In review | A PR containing only the spec is open | Author |
| Approved | Reviewer approved and the spec PR is merged | Reviewer (Art) |
| Implementing | One or more `feat/` PRs reference the spec | Author |
| Done | All requirements pass, and the "Outcome" section is filled in with real numbers and lessons | Author, then reviewer confirms |

## Rules

1. **No code without an approved spec.** An implementation PR must link an Approved spec. Small fixes, dependency bumps and docs are exempt.
2. **One spec, one reviewable idea.** A spec should be implementable in about 1 to 5 PRs. If it is bigger, split it.
3. **Requirements have IDs** (`R1`, `R2`, …) and each one is testable. Tests name the requirement they cover, for example `TestHold_R3_NoOversellUnderConcurrency`.
4. **Implementation PRs say which requirements they cover** ("Implements 006 R1–R4").
5. **Changing an approved spec** goes through a small PR that edits the spec and adds a line to its Changelog. The spec always matches what was built.
6. **Done means proven.** Each acceptance criterion maps to a test or a measured result written into the spec.

## How to read a spec for learning

Each spec follows the same order, so you can read them like chapters:

1. **Why**: the problem, in plain words.
2. **Concepts**: what you need to understand first, explained from scratch, with links.
3. **Requirements**: exactly what must be true.
4. **Design**: how it works, including diagrams and SQL.
5. **Alternatives and trade-offs**: what else we could have done and why we didn't.
6. **Test plan**: how each requirement is proven.
7. **Outcome**: written after it ships, with real numbers and what surprised us.
8. **Interview notes**: how to explain this in two minutes.
