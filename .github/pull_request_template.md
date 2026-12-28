## Summary

<!-- At most 150 words; CI fails above that. Plain language, no Go knowledge needed. One line each. -->

- **What:** what this PR changes.
- **Why:** the problem or plan item. Implementation PRs: `Closes #<issue>`.
- **For Art:** a decision or manual step Art needs to take, or "Nothing".

## Tested

<!-- One or two lines: the commands run and the tests added. Numbers and screenshots go in Details. -->

## Risk

<!-- One line: what could break and how you would notice, or "Low: docs only". -->

## Review and spec

<!-- One line each. Spec: "docs/specs/NNN R1–R4", "This PR is the spec", or "Exempt: docs" (small fixes, dependency bumps, docs). AI review: the result in one line, e.g. "light review: 2 should-fix, both fixed", or "Skipped: docs only". -->

- **Spec:**
- **AI review:**

<details>
<summary>Details</summary>

<!-- Everything a reader may want but doesn't need first: each review finding and how it was resolved, benchmarks, screenshots, decisions and alternatives. Delete what doesn't apply. The whole body outside this block stays under 300 words (CI). -->

**Self-check**

<!-- Before review: for each design step (code PR: each changed step), what if it is empty, old, repeated, or fails halfway? One line each. For a service one request calls more than once (Redis, a broker), also: what if only some of its calls fail (P12)? For a new workload in deploy/: does the next deploy repair a pod that never became ready (P14)? Add a line for every review fix. Docs-only PRs: delete this. -->

**Author checklist**

- [ ] Self-check above is filled in, for every fix too
- [ ] CI is green
- [ ] AI review done at the level CONTRIBUTING.md sets for this kind of PR; findings fixed or answered
- [ ] Findings logged in `docs/review-log.md` with a category
- [ ] Tests added or updated for new behaviour, named by requirement ID
- [ ] Migrations are reversible (up and down)
- [ ] Spec updated, with a Changelog line, if what was built differs from it
- [ ] OpenAPI updated if an endpoint changed
- [ ] Docs or ADR updated if a decision changed

</details>
