# How changes land in Roomlock

Roomlock uses **trunk-based development**: one long-lived branch (`main`) and short-lived feature branches. Environments are selected by the deploy pipeline, not by branches.

## Specs first

Every feature starts as a spec in [`docs/specs/`](docs/specs/README.md), approved by merging a spec-only PR on a `spec/NNN-slug` branch. Implementation PRs must link an approved spec. See [ADR 0003](docs/adr/0003-spec-driven-development.md).

## Branches

| Prefix | Use |
| --- | --- |
| `feat/` | New behaviour, e.g. `feat/search-api` |
| `fix/` | Bug fixes |
| `chore/` | Tooling, CI, dependencies |
| `docs/` | Documentation only |
| `spec/` | A new or changed spec, with no code |

Keep branches small and short-lived (ideally merged within a day or two).

## Pull requests

1. Branch from the latest `main`.
2. Open a PR and fill in the template.
3. CI must pass: Go lint, migration up/down check, tests, web lint and build, Docker builds.
4. Once CI is green, an independent AI reviewer reviews the PR (see below, how deep depends on the kind of PR), and its findings are fixed or answered.
5. The PR body opens with a **plain-language summary** for the human reviewer: what happened, the decisions made and why, and what the AI review found and how it was resolved.
6. The owner (Art) reads the summary and merges. Merging a spec PR approves the spec.
7. Squash merge. The PR title becomes the commit on `main`, so write it as a [conventional commit](https://www.conventionalcommits.org/), e.g. `feat(search): filter hotels by price`.

`main` is protected: no direct pushes, and the CI checks are required.

## Independent AI review

Code is written by Claude and approved by Art, who reviews intent and decisions rather than every line of Go. To make up for that, PRs get a second, independent review before they are handed over, by a fresh Claude subagent that did not write the work and only sees the PR, the repository and the spec.

The review effort goes where it pays off most: the spec. A spec is short, cheap to review, and a problem caught there never becomes code. (Spec 003's review caught a cursor bug that would have caused 500 errors before any code was written.)

| PR kind | Review |
| --- | --- |
| **Spec PR** | **Full review** against the rules in [docs/specs/README.md](docs/specs/README.md#rules): every requirement testable and consistent, numbers for non-functional ones, the design (SQL, API contract, edge cases) actually meeting the requirements, no `[BLOCKING]` questions. All findings reported, including small ones. |
| **Code PR** | **Light review:** `/code-review` at low effort on the diff only, posted as inline comments, reporting only high-confidence correctness problems and no nits. |
| **Code PR for a risky spec** (auth, booking and holds, payment) | The light review plus `/security-review`. Search and other read-only endpoints skip it. |
| **Docs-only PR** that changes no requirement, or a dependency bump with green CI | No AI review. |

"Every requirement has a test" is checked by CI, not by the AI reviewer: [`scripts/check_spec_tests.py`](scripts/check_spec_tests.py) fails the build if a Done spec has a requirement with no row in its test plan, or names a test that doesn't exist (`make check-specs` runs it locally).

The author fixes every real finding in the same PR, and replies on the PR to explain any finding it disagrees with. Findings and their outcomes are listed in the PR summary. The AI review never approves or merges: only Art does.

This lighter scheme applies from spec 004 on (decided 2026-12-05, to cut review cost); 002 and 003 had full reviews on every PR.

## Environments

| Environment | Deployed when |
| --- | --- |
| Local | `make up` |
| Staging | Every merge to `main` (automatic) |
| Production | A release tag `vX.Y.Z` is pushed, after manual approval |

Staging is added by spec 007 and production by spec 017 (see the [backlog](docs/specs/BACKLOG.md)). Until then, both are planned, not live.

## Why not `dev` / `staging` / `prod` branches?

Long-lived environment branches drift apart, hide integration problems until a big merge, and make it unclear which commit is running where. With trunk-based development every commit on `main` is releasable, and promoting a build is a pipeline step rather than a merge. See [ADR 0002](docs/adr/0002-trunk-based-development.md).
