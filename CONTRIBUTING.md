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
4. Squash merge. The PR title becomes the commit on `main`, so write it as a [conventional commit](https://www.conventionalcommits.org/), e.g. `feat(search): filter hotels by price`.

`main` is protected: no direct pushes, and the CI checks are required.

## Environments

| Environment | Deployed when |
| --- | --- |
| Local | `make up` |
| Staging | Every merge to `main` (automatic) |
| Production | A release tag `vX.Y.Z` is pushed, after manual approval |

Staging is added by spec 007 and production by spec 017 (see the [backlog](docs/specs/BACKLOG.md)). Until then, both are planned, not live.

## Why not `dev` / `staging` / `prod` branches?

Long-lived environment branches drift apart, hide integration problems until a big merge, and make it unclear which commit is running where. With trunk-based development every commit on `main` is releasable, and promoting a build is a pipeline step rather than a merge. See [ADR 0002](docs/adr/0002-trunk-based-development.md).
