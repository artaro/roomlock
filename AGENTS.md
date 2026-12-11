# Roomlock: instructions for AI agents

This file is for any agent that reads `AGENTS.md` (Antigravity included). It holds no rules of its own, so the two agents never follow two drifting copies. The shared rules are included from CLAUDE.md:

@[CLAUDE.md](CLAUDE.md)

- **Antigravity's role:** independent reviewer only, since 2026-12-11. It reviews Claude's spec and code PRs as `roomlock-reviewer[bot]` and never writes specs, docs, code, milestones or issues; Claude is the project manager and the developer.
- **Rules:** add or change a rule in [CLAUDE.md](CLAUDE.md), through a PR that Art approves, never here.
- **Process and roles:** [CONTRIBUTING.md](CONTRIBUTING.md), especially [Who does what](CONTRIBUTING.md#who-does-what): who owns which branches and files, the one-implementation-PR work queue, how a PR's kind is decided, and the review handoff signals.
- **Specs:** [docs/specs/README.md](docs/specs/README.md) and [BACKLOG.md](docs/specs/BACKLOG.md).

Agent-specific prompts, subagents and skills live under `.agents/`. They may say how an agent works, but not add repository rules.
