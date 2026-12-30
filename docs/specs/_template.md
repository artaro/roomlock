# NNN: Title

| | |
| --- | --- |
| Status | Draft |
| Depends on | NNN, NNN |
| Implementation PRs | (filled in later) |

## 1. Summary

The one screen a reader needs: at most 250 words (rule P9). Everything after it is detail they can stop before.

**Goal:** one or two sentences: what this delivers, for whom.

**Ships:**

- One line per user-visible result, with the requirement IDs that pin it down, e.g. "Sign-in is limited per address (R4 to R8)". At most five lines; section 5 holds the exact wording.

**Not in this spec:** one line naming the biggest exclusions; section 4 has the full list.

**At a glance**

- **Key decision:** the one choice that shaped the design, what it was chosen over, and why. Filled in before review.
- **Result:** the headline measured number from section 11, with its target. Filled in when the spec is Done; until then, "Filled in when the spec is Done."
- **Read first:** the section that holds the hard part.

## 2. Why

The problem in plain words. What breaks, or what can't be done, without this?

## 3. Concepts

In [`docs/learn/NNN-slug.md`](../learn/README.md), not here (rule P9): the ideas a reader needs before the design makes sense, each explained from scratch with one good link. Keep this one line, linking to that file.

## 4. Scope

**In scope**

-

**Out of scope** (and which spec covers it, if any)

-

## 5. Requirements

Each requirement is testable and has an ID. Use the form "WHEN <situation>, THE system SHALL <behaviour>".

| ID | Requirement |
| --- | --- |
| R1 | WHEN …, THE system SHALL … |

Non-functional requirements (performance, security, limits) get IDs too, and must state a number and the conditions it is measured under, e.g. "WHEN 500 clients try to hold the last room at once, THE system SHALL confirm exactly 1 hold".

### Edge cases and failure modes

What happens at the boundaries and when things go wrong: empty results, invalid input, timeouts, retries, concurrent requests, a dependency being down. Each case either has a requirement ID above or is listed as out of scope.

-

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4, P16):

- [ ] P2: for every input, the spec says what happens when it is repeated, empty (`x=`), malformed, too long, or at each boundary, and in what order the checks run when several fail at once.
- [ ] P4: every performance requirement names the exact request (all parameters), the data it runs on, the number of requests and warm-up, so anyone can re-measure it.
- [ ] P16: for every guard (a limit, a security header, an approval, an access rule), the spec lists every way to reach what it guards, and the test plan tries each. The guard states what it allows and refuses the rest.

### Assumptions

What this spec takes as given without proving it (data volumes, traffic, behaviour of other specs). If an assumption turns out false, the spec is revisited.

-

## 6. Design

How it works: API contract (for any HTTP endpoint, the change to the OpenAPI document, which is the source of truth for the typed web client), data model and migrations, sequence of steps, and diagrams where they help. Include the actual SQL or interfaces for the hard parts.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [ ] Every requirement about ordering, equality, or consistency between two endpoints was run against seed data, and the query and its result are pasted here.
- [ ] Every column cast to text for output (`price::text`) has a new name, so `ORDER BY` can't sort the text by accident.
- [ ] P3: for every value that can be NULL or missing (nullable columns, `LEFT JOIN`s, aggregates over no rows, optional parameters), the design says what Go scans it into and what the JSON shows (`null`, `[]`, or omitted).

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| | | | |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | Unit / integration / e2e / load test | | The wrong behaviour this test catches |

Naming: Go tests `TestThing_R1_Behaviour`, Playwright tests `test('R1: behaviour')`, k6 scenarios tagged `req:R1` with the measured result written into section 11.

## 9. Tasks

The implementation broken into PR-sized steps. Each task lists the requirement IDs it covers, and every requirement appears in at least one task.

- [ ] PR 1: … (R1, R2)
- [ ] PR 2: … (R3)

## 10. Risks and open questions

Mark any question that affects a requirement with **[BLOCKING]**. The spec cannot be approved while one remains.

-

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P9, P10, P11):

- [ ] P9: section 1 is at most 250 words and sections 1 to 10 are under 4,000 words outside code blocks (CI fails above 250 and 6,000), and each fact is written once; other sections link to it instead of restating it.
- [ ] P10: every row of the section 8 test plan says when its test fails, and you broke the code once to watch each new test fail.
- [ ] P11: where tests share state (a database, a rate-limit bucket, a topic, a server they deploy to), the test plan says how each test is isolated from the others, or the order they must run in and what enforces it.

## 11. Outcome (filled in when Done)

What shipped, measured results, what surprised us, and what we would do differently.

## 12. Interview notes

In [`docs/learn/NNN-slug.md`](../learn/README.md), written when the spec is Done. Keep this one line, linking to that file.

## 13. Further reading

In [`docs/learn/NNN-slug.md`](../learn/README.md).

## Changelog

- YYYY-MM-DD: Draft created.
