# 0003: Spec-driven development

Date: 2026-12-04 · Status: accepted

## Context

Roomlock has to reach a finished, production-style version while the owner spends most of their time on fundamentals and interview practice. The owner reviews and approves the work but does not implement most of it. The project should also leave a record that teaches how it was built.

## Decision

- Every feature starts as a written spec in `docs/specs/`, following the template.
- A spec is approved by merging its spec-only PR. No implementation PR is opened before that.
- Implementation PRs reference the spec and the requirement IDs they cover. Tests carry requirement IDs in their names.
- Specs are updated when reality differs, and get an "Outcome" section with measured results when done.
- Work follows the ordered backlog in `docs/specs/BACKLOG.md`.
- Work started before this ADR is covered by retroactive specs: 001 (Foundation, already on `main`) and 002 (Hotel search v1, open in PR #6). PR #6 merges only after spec 002 is approved. No other exemptions.

## Consequences

- Design mistakes are caught on paper, where they are cheap to fix.
- Review effort goes into decisions, not into reading every line of Go.
- Slower start for each feature, because writing the spec takes time.
- The specs, read in order, become a course on building the system.
