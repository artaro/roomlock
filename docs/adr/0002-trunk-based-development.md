# 0002: Trunk-based development with pipeline-driven environments

Date: 2026-12-01 · Status: accepted

## Context

Many teams use long-lived `dev`, `staging` and `main` branches, one per environment. Roomlock needs a workflow that keeps `main` always releasable and makes it obvious which code runs where.

## Decision

- One long-lived branch, `main`, protected so changes land only through pull requests with green CI.
- Short-lived feature branches, squash merged with conventional commit titles.
- Environments are promoted by the pipeline: merge to `main` deploys to staging; a `vX.Y.Z` tag deploys to production behind a manual approval (GitHub Environments).

## Consequences

- No merge drift between environment branches, and integration problems surface on every PR.
- The same built image moves from staging to production, so what was tested is what ships.
- Unfinished features must stay hidden from visitors. This ADR first expected feature flags from the experimentation service, but [spec 015](../specs/015-experiment-service.md) leaves them out, because no feature has needed one yet (2026-12-28).
