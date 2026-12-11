---
name: roomlock-pr-cycle
description: >-
  Deterministic GitHub triage, independent AI review dispatch, own-PR
  maintenance, post-merge milestone/issue setup, and spec close-out workflow
  for artaro/roomlock following CONTRIBUTING.md and CLAUDE.md.
---

# Roomlock PR Cycle (Antigravity Planner & Reviewer)

Follow this runbook on every scheduled Orca automation run or manual sync
against `artaro/roomlock`. Perform **at most one unit of work** per run, and
exit immediately in a single turn if there is nothing actionable.

## Role Boundaries (`CONTRIBUTING.md`, since 2026-12-11)

- **Antigravity owns:** specs (`spec/*`), process and close-out PRs (`docs/*`),
  GitHub milestones and `NNN PR k` issues, its own harness under `.agents/`
  (`chore/antigravity-harness`), and independent AI reviews (via fresh reviewer
  subagents posting as `roomlock-reviewer[bot]`).
- **Claude owns:** implementation PRs (`claude/*`, `feat/*`, `fix/*`).
- **Art owns:** approving specs, prevention rules, and categories, and merging
  every PR.
- **Hard boundaries:**
  1. Never approve (`APPROVE`), request changes (`REQUEST_CHANGES`), or merge
     any PR.
  2. Never commit to, rebase, or push to Claude's branches (`claude/*`,
     `feat/*`, `fix/*`).
  3. Never implement code PRs or trigger Claude's work queue.
  4. Never draft the next backlog spec automatically; draft a new spec only
     when Art explicitly asks.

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
   - **Code PR for a risky spec** (`008`, `009`, `010`, `017`): check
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
     `010`, `017`).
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

Applies **only** to open PRs whose branch starts with `spec/`, `docs/`, or
equals `chore/antigravity-harness`:

1. **Merge conflict (`mergeable == "CONFLICTING"`):** Check out the branch,
   merge `origin/main` into it keeping both sets of `docs/review-log.md` rows
   (`CONTRIBUTING.md`, "Review-log conflicts"), run `make check-specs` and
   `make review-patterns`, and push.
2. **Failing CI (`CI ok` concluded `FAILURE`):** Diagnose and fix the failure,
   verify locally with `make check-specs` and `make review-patterns`, and push.
3. **Unresolved review findings on an open `spec/*` PR:** When
   `roomlock-reviewer[bot]` reviewed the current `headRefOid` with findings
   (not a clean `none` row), fix every real finding (or reply explaining any
   disagreement), append the `docs/review-log.md` rows with the `Fix` column
   filled in, verify with `make check-specs` and `make review-patterns`, update
   the PR summary, and push.
4. **Human feedback from Art:** If Art posted a comment or review after the
   latest commit on Antigravity's open PR, address it, verify locally, update
   the PR summary, and push.
5. If CI is green, any required Spec PR review is clean and logged, and no new
   comments from Art exist, exit cleanly and wait for Art to merge.

## Step 4: Post-Merge Spec Approved Setup (Priority 3)

When a Spec PR has merged to `origin/main` and its spec file still has
`Status: In review` (or an `Approved`/`Implementing` spec is missing its
GitHub milestone or Section 9 issues):

1. Check if GitHub Milestone `NNN <Title>` (description linking
   `https://github.com/artaro/roomlock/blob/main/docs/specs/NNN-*.md`) exists.
   Create it if missing.
2. Check if one GitHub issue per Section 9 planned PR (`NNN PR k: ...`) exists
   in that milestone. Create any missing issues assigned to the milestone.
3. If the spec on `origin/main` still says `Status: In review` and no open PR
   already updates it, branch `docs/NNN-approved` from `origin/main`:
   - Set `Status` to `Approved` in `docs/specs/NNN-*.md` and
     `docs/specs/BACKLOG.md`, and add the Approved Changelog line.
   - Run `make check-specs` and `make review-patterns`.
   - Open a docs-only PR titled `docs(NNN): mark spec NNN Approved` assigned
     to the spec's milestone, using `.github/pull_request_template.md`.
   - Stop and wait for Art to merge.

## Step 5: Post-Merge Spec Close-out & Milestone Closure (Priority 4)

1. **Close-out (`Done`) PR:** When an `Approved` or `Implementing` spec `NNN`
   on `origin/main` has at least one `NNN PR k` issue, **all** of its
   `NNN PR k` issues are closed, zero PRs for spec `NNN` are open, and no
   close-out PR is open yet:
   - Gather the merged implementation PR numbers and measured numbers from
     Claude's PR summaries (`gh pr list -R artaro/roomlock --state merged`).
   - Branch `docs/NNN-mark-done` from `origin/main`.
   - Update `docs/specs/NNN-*.md`: set `Status` to `Done`, list all
     Implementation PRs, verify Section 8 test-plan rows match the merged tests,
     fill in Section 11 (`Outcome`) with real numbers and lessons, and add a
     Changelog line.
   - Update `docs/specs/BACKLOG.md` to `Done`.
   - Run `make check-specs` and `make review-patterns` (both must exit 0 with
     no errors).
   - Open a docs-only PR titled `docs(NNN): mark spec NNN Done with the Outcome`
     assigned to the spec's milestone, using `.github/pull_request_template.md`.
   - Stop and wait for Art to merge.
2. **Close milestone:** When a spec `NNN` on `origin/main` has `Status: Done`
   and its GitHub Milestone `NNN <Title>` is still open, close the milestone
   via `gh api -X PATCH repos/artaro/roomlock/milestones/<number> -f state=closed`.
