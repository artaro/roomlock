# 0001: Initial stack

Date: 2026-12-01 · Status: accepted

## Context

Roomlock is a portfolio project that has to demonstrate backend, frontend and infrastructure skills, with a focus on booking-system correctness and experimentation.

## Decision

- **Go with chi** for the API. chi is a thin layer over `net/http`, so the code stays idiomatic and transferable to any Go codebase.
- **pgx** for Postgres access; sqlc will generate typed queries once there are real queries.
- **golang-migrate** with plain SQL migrations, run as a one-off container before the API starts.
- **Next.js + TypeScript** for the frontend, with shadcn/ui and Tailwind as the design system.
- **A modular monolith first**: one API and one worker sharing one database. Services are split only where there is a clear reason.

## Consequences

- One database keeps the booking transaction simple and strongly consistent.
- Splitting services later is possible because packages are separated by domain under `api/internal`.
