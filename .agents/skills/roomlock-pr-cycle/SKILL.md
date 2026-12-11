---
name: roomlock-pr-cycle
description: >-
  Deterministic GitHub polling, spec review dispatch, milestone/issue creation,
  and one-PR-at-a-time implementation workflow for artaro/roomlock following
  CONTRIBUTING.md and CLAUDE.md.
---

# Roomlock PR Cycle

Follow this runbook on every scheduled poll or manual sync against
`artaro/roomlock`. Perform **at most one unit of work** per run, and exit
immediately in a single turn if there is nothing actionable.

## Step 1: Fast Deterministic Triage (1 command)

Fetch `origin/main` and inspect open PRs and open issues:

```bash
git fetch origin main
gh pr list -R artaro/roomlock --state open --json number,title,headRefName,headRefOid,mergeable,statusCheckRollup
gh issue list -R artaro/roomlock --state open --limit 50 --json number,title,milestone
```

Classify every open PR strictly by `gh pr diff <N> --name-only -R artaro/roomlock`
(never by branch prefix, since Claude pushes to `claude/*`):

- **Spec PR:** Changes requirements or design in `docs/specs/NNN-*.md` and
  touches no code path (`api/`, `web/`, `deploy/`, `scripts/`, `.github/`).
- **Close-out / Docs-only PR:** Only updates `Status: Done` + `11. Outcome`, or
  only touches `docs_only` paths with no requirement/design changes.
- **Code PR:** Anything else.

## Step 2: Handle Open Spec PRs (Review Only, Never Push)

For any open **Spec PR** whose `CI ok` check concluded `SUCCESS`:

1. Check if `<!-- agy-spec-review: <headRefOid> -->` already exists:
   ```bash
   python3 .agents/skills/roomlock-pr-cycle/scripts/post_review.py \
     --check-marker <PR> "<!-- agy-spec-review: <headRefOid> -->"
   ```
2. If not present, invoke the `roomlock-reviewer` subagent via
   `invoke_subagent` (passing **only** the PR number and `<headRefOid>` so it
   starts with a clean context). It will post the Full Spec Review +
   ready-to-paste `docs/review-log.md` rows via `roomlock-reviewer[bot]`.
3. Never commit or push to the spec PR's branch. Stop after posting.

## Step 3: Maintain an Open Implementation PR (Max 1 In Flight)

If an open **Code PR** (`feat/*` or `fix/*`) already exists, **do not** start a
second implementation PR. Instead:

1. **Conflict auto-rebase:** If `mergeable == "CONFLICTING"` (commonly a
   `docs/review-log.md` append conflict), check out the branch, rebase onto
   `origin/main` keeping both sets of review-log rows, re-run `make check-specs`
   and `make review-patterns`, and force-push with `--force-with-lease`.
2. **Failing CI or human comments from Art:** Fix the failure or address Art's
   feedback, verify locally, push, and update the PR summary.
3. **Independent AI Review once `CI ok` is green:**
   - Always pass the full 40-character `headRefOid` to reviewer subagents and
     `post_review.py`.
   - Check `<!-- agy-code-review: <headRefOid> -->` and, for risky specs
     (`008`, `009`, `010`, `017`), check
     `<!-- agy-security-review: <headRefOid> -->` **independently** so a
     timeout or failure in one reviewer never causes the other to be skipped on
     subsequent polls.
   - Invoke any missing reviewer (`roomlock-reviewer` for Light Code Review;
     `roomlock-security-reviewer` in parallel for risky specs). If a custom
     subagent type is unavailable in the current session, invoke `self` with
     instructions to read and follow `.agents/agents/<name>.md`.
   - Fix every real finding (or reply explaining any disagreement), append the
     `docs/review-log.md` rows with filled-in fixes on your own branch, update
     the PR's plain-language summary (including measured numbers for Section 11
     `Outcome`), and push. Cap fix rounds at **2** before pausing for Art.
4. If CI is green, review is logged, and no new comments from Art exist, exit
   cleanly (waiting for Art to merge).

## Step 4: Post-Merge Milestone/Issues & Next Planned PR

Only when **zero** `feat/*` or `fix/*` PRs are open:

1. Inspect `docs/specs/BACKLOG.md` on `origin/main` for the active `Approved`
   or `Implementing` spec (`NNN`). If none exists, exit cleanly.
2. Check if GitHub Milestone `NNN <Title>` and Section 9 issues (`NNN PR k: …`)
   exist for spec `NNN`. If missing, create the milestone (linking the spec)
   and one issue per unchecked Section 9 task (`NNN PR k: …`), assigned to that
   milestone.
3. Find the lowest-numbered open `NNN PR k: …` issue where every `NNN PR j`
   (`j < k`) is closed. If all issues are closed, exit cleanly (Art asks Claude
   for the `Done` close-out PR).
4. Branch `feat/<slug>` from `origin/main`, implement that single PR slice:
   - Follow `CLAUDE.md` (`P1`–`P8`) and `CONTRIBUTING.md`.
   - Update `api/openapi.yaml` first (`P6`), then handlers/web client.
   - Name tests by requirement ID (`TestX_R3_...`, `NNN R3: ...`).
   - Run `make check-specs`, `make review-patterns`, and the relevant Go/web
     test suites locally.
   - Open the PR using `.github/pull_request_template.md` with `Closes #<issue>`
     and the spec's milestone, using a conventional commit title.
   - Wait for `CI ok` to turn green, then run Step 3.3 (independent review).
