<!-- Everything outside the <details> block: at most 150 words, Merge? first (CI fails otherwise). Plain language, no Go knowledge needed. Cut it once more before asking for review. -->

**Merge?** <!-- "Ready", "Not yet: waiting for review", or what blocks it. Then what Art must do or decide, before or after merging, including any new rule that merging approves. -->

**What:** <!-- What changes for the site or the team, and why, in one or two sentences. Closes #<issue>. -->

**Risk:** <!-- Low, Medium or High: what could break and how you would notice. -->

**Checked:** <!-- One line: how it was tested, and the AI review's result with a link, or "No review: docs only". -->

<details>
<summary>Details</summary>

**Spec:** <!-- "docs/specs/NNN R1–R4", "This PR is the spec", or "Exempt: docs" (small fixes, dependency bumps, docs). -->

<!-- Then only what a reader can't find in the diff, the spec or the review: measured numbers, screenshots, decisions and their alternatives, known limits. Link to a review finding, don't retell it. Delete what doesn't apply. -->

**Self-check**

<!-- Before review: for each design step (code PR: each changed step), what if it is empty, old, repeated, or fails halfway? One line each. For a service one request calls more than once (Redis, a broker), also: what if only some of its calls fail (P12)? For a new workload in deploy/: does the next deploy repair a pod that never became ready (P14)? Add a line for every review fix. Docs-only PRs: delete this. -->

**Author checklist** (only what CI can't see)

- [ ] Self-check above is filled in, for every fix too
- [ ] AI review findings fixed or answered, and logged in `docs/review-log.md`
- [ ] Tests added or updated for new behaviour and for every bug fix, named by requirement ID where there is one
- [ ] Spec updated, with a Changelog line, if what was built differs from it
- [ ] Docs or ADR updated if a decision changed

</details>
