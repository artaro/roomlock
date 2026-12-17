---
name: roomlock-pr-cycle
description: >-
  Deterministic GitHub triage and independent AI review dispatch for
  artaro/roomlock following CONTRIBUTING.md and CLAUDE.md. Antigravity is the
  reviewer only; Claude plans, codes and closes out.
---

# Roomlock PR Cycle (Antigravity Reviewer)

Follow this runbook only when Art runs it by hand against `artaro/roomlock`.
Never set up or rely on a schedule, Orca automation or any other trigger:
since 2026-12-11 every review is started manually by Art. Perform **at most one unit of work** per run, and
exit immediately in a single turn if there is nothing actionable.

## Role Boundaries (`CONTRIBUTING.md`, since 2026-12-11)

- **Antigravity owns:** independent AI reviews (via fresh reviewer subagents
  posting as `roomlock-reviewer[bot]`) and its own harness under `.agents/`
  (`chore/antigravity-harness`).
- **Claude owns:** everything else: specs, `BACKLOG.md`, ADRs, process docs,
  GitHub milestones and `NNN PR k` issues, the `Approved` and `Done` PRs,
  closing milestones, implementation PRs, CI and deploys (all on `claude/*`).
- **Art owns:** approving specs, prevention rules, and categories, and merging
  every PR.
- **Hard boundaries:**
  1. Never approve (`APPROVE`), request changes (`REQUEST_CHANGES`), or merge
     any PR.
  2. Never commit to, rebase, or push to Claude's branches (`claude/*`).
  3. Never write specs or code, open docs or close-out PRs, or create or close
     milestones and issues. Those are Claude's, started when Art asks.

## Step 1: Fast Deterministic Triage (1 command)

Always start from a clean checkout synced with `origin/main` and run the
deterministic triage script:

```bash
git fetch origin main --quiet
python3 .agents/skills/roomlock-pr-cycle/scripts/precheck.py --verbose
```

If `precheck.py` exits with code `1` (idle or blocked on missing credentials),
report the one-line status and **exit immediately**. Otherwise, perform only
the single highest-priority action returned by `precheck.py`.

## Step 2: Independent AI Reviews on Open PRs (Priority 1)

Applies to any open **Spec PR** or **Code PR** whose `CI ok` check concluded
`SUCCESS` (never close-out or other docs-only PRs, classified strictly by
changed files per `CONTRIBUTING.md`, never by branch prefix):

1. Verify which markers are missing for the full 40-character `headRefOid`:
   - **Spec PR:** `<!-- agy-spec-review: <headRefOid> -->`
   - **Code PR:** `<!-- agy-code-review: <headRefOid> -->`
   - **Code PR for a risky spec** (`008`, `009`, `010`, `011`, `017`): check
     `<!-- agy-code-review: <headRefOid> -->` and
     `<!-- agy-security-review: <headRefOid> -->` **independently** so a
     timeout or failure in one reviewer never skips the other on a later run.
2. Skip re-reviewing if:
   - An earlier commit on the PR already has the required marker(s) and the
     only file changed since that commit is `docs/review-log.md`.
   - A Code PR has already reached the 2-round review cap (`CONTRIBUTING.md`).
3. Invoke fresh, context-isolated reviewer subagent(s) via `invoke_subagent`,
   passing **only** the PR number and full 40-character `<headRefOid>`:
   - `roomlock-reviewer` for Full Spec Review (Spec PR) or Light Code Review
     (Code PR).
   - `roomlock-security-reviewer` in parallel for risky Code PRs (`008`, `009`,
     `010`, `011`, `017`).
   - If a custom subagent type is unavailable in the current session, invoke
     `self` with instructions to read and follow `.agents/agents/<name>.md`.
4. Each reviewer posts a single `COMMENT` review via
   `.agents/skills/roomlock-pr-cycle/scripts/post_review.py` as
   `roomlock-reviewer[bot]`, with ready-to-paste `docs/review-log.md` rows.
5. **Stop after posting.** Never push to Claude's branch; a review on Claude's
   PR wakes Claude to fix and log findings. For Antigravity's own Spec PR, the
   next run (or Step 3 if you are explicitly completing a manual cycle) fixes
   any findings.

## Step 3: Maintain Antigravity's Own Open PRs (Priority 2)

Applies **only** to open PRs on `chore/antigravity-harness` (and any `spec/*`
or `docs/*` PR Antigravity opened before the 2026-12-11 role change):

1. **Merge conflict (`mergeable == "CONFLICTING"`):** Check out the branch,
   merge `origin/main` into it keeping both sets of `docs/review-log.md` rows
   (`CONTRIBUTING.md`, "Review-log conflicts"), run `make check-specs` and
   `make review-patterns`, and push.
2. **Failing CI (`CI ok` concluded `FAILURE`):** Diagnose and fix the failure,
   verify locally with `make check-specs` and `make review-patterns`, and push.
3. **Unresolved review findings on an old `spec/*` PR:** fix every real
   finding (or reply explaining any disagreement), append the
   `docs/review-log.md` rows with the `Fix` column filled in, and push.
4. **Human feedback from Art:** If Art posted a comment or review after the
   latest commit on Antigravity's open PR, address it, verify locally, update
   the PR summary, and push.
5. Otherwise exit cleanly and wait for Art to merge.

Post-merge setup (the `Approved` PR, milestone, issues), the `Done` PR and
closing milestones are Claude's work since 2026-12-11, so this skill no longer
does them.
