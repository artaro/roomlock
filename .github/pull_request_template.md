## Summary for the reviewer

<!-- Plain language, no Go knowledge needed. What happened, the decisions made and why, and anything that surprised us. -->

## AI review

<!-- Findings from the independent reviewer and how each was resolved: fixed, or answered with a reason. Spec PRs: full review. Code PRs: light review (plus security review for auth, booking or payment). "Skipped: docs only" is fine where it applies. See CONTRIBUTING.md. -->

## Spec

<!-- Implementation PRs: link the approved spec and the requirement IDs covered, e.g. "docs/specs/009 — R1–R4". Spec PRs: write "This PR is the spec". Exempt: small fixes, dependency bumps, docs. -->

## What

<!-- One or two sentences on what this PR changes. -->

## Why

<!-- The problem or roadmap item it addresses. From spec 007 on, write "Closes #<issue>" for the planned PR's issue, and set the spec's milestone. -->

## How it was tested

<!-- Commands run, tests added, screenshots for UI changes, numbers for performance changes. -->

## Checklist

- [ ] CI is green
- [ ] Independent AI review done at the level CONTRIBUTING.md sets for this kind of PR, findings fixed or answered
- [ ] Review findings logged in `docs/review-log.md`, tagged with a category (CONTRIBUTING.md, "Learning from review findings")
- [ ] Tests added or updated for new behaviour
- [ ] Migrations are reversible (up and down)
- [ ] Requirement IDs covered are listed above, and tests carry them in their names
- [ ] Spec updated (with a Changelog line) if what was built differs from it
- [ ] OpenAPI updated if an endpoint changed
- [ ] Docs or ADR updated if a decision changed
