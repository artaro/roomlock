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
4. Once CI is green, an independent AI reviewer reviews the PR (see below), and its findings are fixed or answered.
5. The PR body opens with a **plain-language summary** for the human reviewer: what happened, the decisions made and why, and what the AI review found and how it was resolved.
6. The owner (Art) reads the summary and merges. Merging a spec PR approves the spec.
7. Squash merge. The PR title becomes the commit on `main`, so write it as a [conventional commit](https://www.conventionalcommits.org/), e.g. `feat(search): filter hotels by price`.

`main` is protected: no direct pushes, and the CI checks are required.

## Independent AI review

Code is written by Claude and approved by Art, who reviews intent and decisions rather than every line of Go. To make up for that, every PR gets a second, independent review before it is handed over:

| Step | What happens |
| --- | --- |
| Fresh reviewer | A new Claude subagent that did not write the code and has not seen the conversation behind it. It only gets the PR, the repository and the spec. |
| Code review | Runs `/code-review --comment` on code PRs, so findings land as inline comments on the PR, where anyone can read them. |
| Security review | Runs `/security-review` as well on backend, auth, payment or infrastructure PRs. |
| Spec coverage | Checks that every requirement the PR claims (for example "Implements 003 R1–R6") has a test named after it that really proves it, and that the code does nothing the spec doesn't describe. |
| Spec PRs | Reviewed against the rules in [docs/specs/README.md](docs/specs/README.md#rules): every requirement testable, numbers for non-functional ones, no `[BLOCKING]` questions, the design matching the requirements. |

The author fixes every real finding in the same PR, and replies on the PR to explain any finding it disagrees with. Findings and their outcomes are listed in the PR summary. The AI review never approves or merges: only Art does.

Skipped for: docs-only PRs that change no requirement, and dependency bumps with green CI.

## Environments

| Environment | Deployed when |
| --- | --- |
| Local | `make up` |
| Staging | Every merge to `main` (automatic) |
| Production | A release tag `vX.Y.Z` is pushed, after manual approval |

Staging is added by spec 007 and production by spec 017 (see the [backlog](docs/specs/BACKLOG.md)). Until then, both are planned, not live.

## Why not `dev` / `staging` / `prod` branches?

Long-lived environment branches drift apart, hide integration problems until a big merge, and make it unclear which commit is running where. With trunk-based development every commit on `main` is releasable, and promoting a build is a pipeline step rather than a merge. See [ADR 0002](docs/adr/0002-trunk-based-development.md).
