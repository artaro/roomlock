# Roomlock: instructions for AI agents

This file is for any agent that reads `AGENTS.md` (Antigravity included). It holds no rules of its own, so the two agents never follow two drifting copies.

1. **Rules:** read [CLAUDE.md](CLAUDE.md). Its rules (P1 to P8) apply to every AI author, whatever its vendor. Add or change a rule there, through a PR that Art approves, never here.
2. **Process and roles:** read [CONTRIBUTING.md](CONTRIBUTING.md), especially [Who does what](CONTRIBUTING.md#who-does-what): who owns which branches and files, the one-implementation-PR work queue, and the review handoff signals.
3. **Specs:** [docs/specs/README.md](docs/specs/README.md) and [BACKLOG.md](docs/specs/BACKLOG.md).

Agent-specific prompts, subagents and skills live under `.agents/`. They may say how an agent works, but not add repository rules.
