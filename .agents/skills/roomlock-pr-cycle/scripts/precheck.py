#!/usr/bin/env python3
"""Zero-token deterministic triage gate for Roomlock's Orca Antigravity automation.

Checks GitHub PRs, milestones, issues, and origin/main specs against the role
boundaries in CONTRIBUTING.md (Antigravity plans, closes out, maintains its
harness, and runs independent AI reviews; Claude codes; Art approves and merges).

Exit codes:
  0  Actionable work exists for Antigravity (prints chosen action summary)
  1  Idle (no actionable work, or blocked on missing reviewer credentials)
  2  Unexpected runtime error (gh/git failure)

Works both when executed as a file and when piped into `python3 -` from
`git show origin/main:.agents/skills/roomlock-pr-cycle/scripts/precheck.py`.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import stat
import subprocess
import sys
from typing import Any

DEFAULT_REPO = "artaro/roomlock"
DEFAULT_ENV_FILE = "~/.config/roomlock/reviewer.env"
DOCS_PREFIXES = ("docs/", ".agents/", ".claude/")
RISKY_SPECS = {"008", "009", "010", "017"}
MAX_CODE_REVIEW_ROUNDS = 2

SPEC_FILE_RE = re.compile(r"^docs/specs/(\d{3})-[^/]+\.md$")
CLOSE_OUT_TITLE_RE = re.compile(r"^docs\(\d{3}\):\s*mark spec \d{3}\s+(Approved|Done)\b", re.I)
BACKLOG_ROW_RE = re.compile(
    r"^\|\s*(\d{3})\s*\|\s*\[([^\]]+)\]\(([^)]+\.md)\)\s*\|[^|]*\|[^|]*\|[^|]*\|\s*([^|]+?)\s*\|$"
)
SPEC_STATUS_RE = re.compile(r"^\s*(?:\*\*)?Status:(?:\*\*)?\s*(.+?)\s*$", re.I | re.M)


def run_cmd(cmd: list[str], cwd: str | None = None, check: bool = True) -> subprocess.CompletedProcess[str]:
    res = subprocess.run(cmd, cwd=cwd, text=True, capture_output=True, check=False)
    if check and res.returncode != 0:
        detail = (res.stderr or res.stdout or "").strip()
        raise RuntimeError(f"Command {cmd!r} failed (exit {res.returncode}): {detail}")
    return res


def is_docs_path(path: str) -> bool:
    return path.startswith(DOCS_PREFIXES) or ("/" not in path and path.endswith(".md"))


def classify_pr(files: list[str], title: str) -> str:
    clean_files = [f.strip() for f in files if f.strip()]
    if not clean_files:
        return "code"
    if not all(is_docs_path(f) for f in clean_files):
        return "code"
    touches_spec = any(SPEC_FILE_RE.match(f) for f in clean_files)
    if not touches_spec:
        return "docs_only"
    if CLOSE_OUT_TITLE_RE.match(title.strip()):
        return "close_out"
    return "spec"


def extract_spec_num(files: list[str], title: str, body: str, branch: str) -> str | None:
    for f in files:
        m = SPEC_FILE_RE.match(f.strip())
        if m:
            return m.group(1)
    for pattern in (r"\((\d{3})\)", r"\bspec\s+(\d{3})\b"):
        m = re.search(pattern, title or "", re.I)
        if m:
            return m.group(1)
    for pattern in (r"docs/specs/(\d{3})-", r"\bspec\s+(\d{3})\b"):
        m = re.search(pattern, body or "", re.I)
        if m:
            return m.group(1)
    m = re.search(r"(?:^|[-/])(\d{3})(?:[-/]|$)", branch or "")
    if m:
        return m.group(1)
    return None


def is_agy_owned_branch(branch: str) -> bool:
    return branch.startswith(("spec/", "docs/")) or branch == "chore/antigravity-harness"


def get_ci_ok_state(status_rollup: list[dict[str, Any]] | None) -> str:
    if not status_rollup:
        return "PENDING"
    ci_runs = [item for item in status_rollup if item.get("name") == "CI ok"]
    if not ci_runs:
        return "PENDING"
    latest = ci_runs[-1]
    status = (latest.get("status") or "").upper()
    conclusion = (latest.get("conclusion") or "").upper()
    if status != "COMPLETED":
        return "PENDING"
    if conclusion == "SUCCESS":
        return "SUCCESS"
    if conclusion in ("FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE"):
        return "FAILURE"
    return "PENDING"


def extract_review_markers(reviews: list[dict[str, Any]], comments: list[dict[str, Any]]) -> dict[str, list[dict[str, Any]]]:
    markers: dict[str, list[dict[str, Any]]] = {"spec": [], "code": [], "security": []}
    marker_re = re.compile(r"<!--\s*agy-(spec|code|security)-review:\s*([0-9a-f]{7,40})\s*-->", re.I)
    for item in list(reviews or []) + list(comments or []):
        body = item.get("body") or ""
        for m in marker_re.finditer(body):
            kind = m.group(1).lower()
            sha = m.group(2).lower()
            markers[kind].append({"sha": sha, "body": body, "submittedAt": item.get("submittedAt") or item.get("createdAt") or ""})
    return markers


def sha_matches(candidate: str, head_sha: str) -> bool:
    c = candidate.lower()
    h = head_sha.lower()
    return c == h or h.startswith(c) or c.startswith(h)


def review_body_has_findings(body: str) -> bool:
    if re.search(r"\|\s*TODO\s*\|", body):
        return True
    if re.search(r"\|\s*-\s*\|\s*none\s*\|", body, re.I):
        return False
    # If neither TODO nor a clean `none` row is present, look for non-none findings rows
    for line in body.splitlines():
        if re.match(r"^\|\s*#\d+\s*\|", line.strip()):
            parts = [p.strip() for p in line.strip().strip("|").split("|")]
            if len(parts) >= 4 and parts[3].lower() != "none":
                return True
    return False


def _parse_env_file_for_check(path: str) -> tuple[dict[str, str], str | None]:
    expanded = os.path.expanduser(path)
    if not os.path.exists(expanded):
        return {}, None
    mode = stat.S_IMODE(os.stat(expanded).st_mode)
    if mode & 0o077:
        return {}, f"{expanded} has overly broad permissions ({oct(mode)}); run: chmod 600 {expanded}"
    values: dict[str, str] = {}
    with open(expanded, encoding="utf-8") as handle:
        for raw_line in handle:
            line = raw_line.strip()
            if not line or line.startswith("#"):
                continue
            if line.startswith("export "):
                line = line[len("export ") :].strip()
            if "=" not in line:
                continue
            key, val = line.split("=", 1)
            key = key.strip()
            val = val.strip()
            if len(val) >= 2 and val[0] == val[-1] and val[0] in ("'", '"'):
                val = val[1:-1]
            if key:
                values[key] = val
    return values, None


def check_reviewer_credentials(env: dict[str, str] | None = None) -> tuple[bool, str | None]:
    source = os.environ if env is None else env
    env_file = source.get("ROOMLOCK_REVIEWER_ENV_FILE", DEFAULT_ENV_FILE)
    file_vals, perm_err = _parse_env_file_for_check(env_file)
    if perm_err:
        return False, perm_err

    def get_val(name: str) -> str:
        return (source.get(name) or file_vals.get(name) or "").strip()

    app_id = get_val("ROOMLOCK_REVIEWER_APP_ID")
    raw_key = get_val("ROOMLOCK_REVIEWER_PRIVATE_KEY")
    key_file = get_val("ROOMLOCK_REVIEWER_PRIVATE_KEY_FILE")
    if not app_id:
        return False, f"ROOMLOCK_REVIEWER_APP_ID missing (checked env and {env_file})"
    if raw_key:
        return True, None
    if key_file:
        expanded_key = os.path.expanduser(key_file)
        if not os.path.exists(expanded_key):
            return False, f"ROOMLOCK_REVIEWER_PRIVATE_KEY_FILE not found: {expanded_key}"
        mode = stat.S_IMODE(os.stat(expanded_key).st_mode)
        if mode & 0o077:
            return False, f"{expanded_key} has overly broad permissions ({oct(mode)}); run: chmod 600 {expanded_key}"
        return True, None
    return False, f"ROOMLOCK_REVIEWER_PRIVATE_KEY / _FILE missing (checked env and {env_file})"


def missing_review_tiers(
    pr_kind: str,
    spec_num: str | None,
    head_sha: str,
    markers: dict[str, list[dict[str, Any]]],
    compare_files_fn,
) -> list[str]:
    if pr_kind == "spec":
        required = ["spec"]
    elif pr_kind == "code":
        required = ["code", "security"] if (spec_num in RISKY_SPECS) else ["code"]
    else:
        return []

    missing: list[str] = []
    for tier in required:
        entries = markers.get(tier) or []
        unique_shas: list[str] = []
        for entry in entries:
            if not any(sha_matches(entry["sha"], s) for s in unique_shas):
                unique_shas.append(entry["sha"])

        if any(sha_matches(s, head_sha) for s in unique_shas):
            continue
        if tier in ("code", "security") and len(unique_shas) >= MAX_CODE_REVIEW_ROUNDS:
            continue
        if unique_shas:
            changed_since = compare_files_fn(unique_shas[-1], head_sha)
            if changed_since is not None and changed_since == {"docs/review-log.md"}:
                continue
        missing.append(tier)
    return missing


def has_new_human_feedback(pr: dict[str, Any], owner: str = "artaro") -> bool:
    commits = pr.get("commits") or []
    latest_commit_ts = ""
    for c in commits:
        ts = c.get("committedDate") or ""
        if ts > latest_commit_ts:
            latest_commit_ts = ts
    if not latest_commit_ts:
        return False

    for item in list(pr.get("comments") or []) + list(pr.get("reviews") or []):
        author = ((item.get("author") or {}).get("login") or "").lower()
        if author != owner.lower():
            continue
        ts = item.get("submittedAt") or item.get("createdAt") or ""
        if ts > latest_commit_ts:
            return True
    return False


def parse_backlog_specs(backlog_md: str) -> list[dict[str, str]]:
    specs: list[dict[str, str]] = []
    for line in backlog_md.splitlines():
        m = BACKLOG_ROW_RE.match(line.strip())
        if m:
            specs.append(
                {
                    "num": m.group(1),
                    "title": m.group(2).strip(),
                    "file": f"docs/specs/{m.group(3).strip()}",
                    "backlog_status": m.group(4).strip(),
                }
            )
    return specs


def parse_spec_status(spec_md: str) -> str | None:
    m = SPEC_STATUS_RE.search(spec_md)
    return m.group(1).strip() if m else None


def evaluate_state(
    open_prs: list[dict[str, Any]],
    specs: list[dict[str, str]],
    milestones: list[dict[str, Any]],
    issues: list[dict[str, Any]],
    compare_files_fn,
    creds_ok: bool,
    creds_reason: str | None,
) -> tuple[dict[str, Any] | None, list[str]]:
    """Return (highest_priority_action_or_None, blocked_messages)."""
    blocked: list[str] = []

    # Priority 1: Independent AI reviews on open Spec PRs and Code PRs with green CI ok
    for pr in open_prs:
        files = [f.get("path", "") if isinstance(f, dict) else str(f) for f in (pr.get("files") or [])]
        title = pr.get("title") or ""
        body = pr.get("body") or ""
        branch = pr.get("headRefName") or ""
        head_sha = pr.get("headRefOid") or ""
        pr_num = pr.get("number")
        pr_kind = classify_pr(files, title)
        spec_num = extract_spec_num(files, title, body, branch)

        if pr_kind not in ("spec", "code"):
            continue
        if get_ci_ok_state(pr.get("statusCheckRollup")) != "SUCCESS":
            continue

        markers = extract_review_markers(pr.get("reviews") or [], pr.get("comments") or [])
        missing = missing_review_tiers(
            pr_kind=pr_kind,
            spec_num=spec_num,
            head_sha=head_sha,
            markers=markers,
            compare_files_fn=lambda prev, cur, num=pr_num: compare_files_fn(num, prev, cur),
        )
        if missing:
            if not creds_ok:
                blocked.append(f"PR #{pr_num} needs review ({', '.join(missing)}), but credentials unavailable: {creds_reason}")
                continue
            return (
                {
                    "action": "review_pr",
                    "pr": pr_num,
                    "title": title,
                    "pr_kind": pr_kind,
                    "spec": spec_num,
                    "head_sha": head_sha,
                    "missing_reviews": missing,
                },
                blocked,
            )

    # Priority 2: Maintain Antigravity's own open PRs (spec/*, docs/*, chore/antigravity-harness)
    for pr in open_prs:
        branch = pr.get("headRefName") or ""
        if not is_agy_owned_branch(branch):
            continue
        pr_num = pr.get("number")
        title = pr.get("title") or ""
        head_sha = pr.get("headRefOid") or ""
        files = [f.get("path", "") if isinstance(f, dict) else str(f) for f in (pr.get("files") or [])]
        pr_kind = classify_pr(files, title)

        if (pr.get("mergeable") or "").upper() == "CONFLICTING":
            return (
                {"action": "fix_own_pr", "reason": "merge_conflict", "pr": pr_num, "branch": branch, "title": title},
                blocked,
            )
        if get_ci_ok_state(pr.get("statusCheckRollup")) == "FAILURE":
            return (
                {"action": "fix_own_pr", "reason": "ci_failed", "pr": pr_num, "branch": branch, "title": title},
                blocked,
            )
        if pr_kind == "spec":
            markers = extract_review_markers(pr.get("reviews") or [], pr.get("comments") or [])
            head_reviews = [r for r in markers["spec"] if sha_matches(r["sha"], head_sha)]
            if head_reviews and review_body_has_findings(head_reviews[-1]["body"]):
                return (
                    {
                        "action": "fix_own_pr",
                        "reason": "spec_review_findings",
                        "pr": pr_num,
                        "branch": branch,
                        "title": title,
                        "head_sha": head_sha,
                    },
                    blocked,
                )
        if has_new_human_feedback(pr):
            return (
                {"action": "fix_own_pr", "reason": "human_feedback", "pr": pr_num, "branch": branch, "title": title},
                blocked,
            )

    # Pre-index milestones, issues, and open PRs by spec number
    milestones_by_spec: dict[str, dict[str, Any]] = {}
    for ms in milestones:
        m = re.match(r"^(\d{3})\s+", ms.get("title") or "")
        if m:
            milestones_by_spec[m.group(1)] = ms

    issues_by_spec: dict[str, list[dict[str, Any]]] = {}
    for issue in issues:
        m = re.match(r"^(\d{3})\s+PR\s+\d+:", issue.get("title") or "", re.I)
        if m:
            issues_by_spec.setdefault(m.group(1), []).append(issue)

    open_prs_by_spec: dict[str, list[dict[str, Any]]] = {}
    for pr in open_prs:
        files = [f.get("path", "") if isinstance(f, dict) else str(f) for f in (pr.get("files") or [])]
        snum = extract_spec_num(files, pr.get("title") or "", pr.get("body") or "", pr.get("headRefName") or "")
        if snum:
            open_prs_by_spec.setdefault(snum, []).append(pr)

    # Priority 3: Post-merge Spec Approved setup (milestone, section-9 issues, Approved PR)
    for spec in specs:
        num = spec["num"]
        status = (spec.get("spec_status") or spec.get("backlog_status") or "").strip()
        ms = milestones_by_spec.get(num)
        spec_issues = issues_by_spec.get(num) or []
        spec_open_prs = open_prs_by_spec.get(num) or []

        if status.lower() == "in review":
            has_approved_pr = any(
                re.match(rf"^docs\({num}\):\s*mark spec {num}\s+Approved\b", p.get("title") or "", re.I)
                for p in spec_open_prs
            )
            needs: list[str] = []
            if not ms:
                needs.append("milestone")
            if not spec_issues:
                needs.append("issues")
            if not has_approved_pr:
                needs.append("approved_pr")
            if needs:
                return (
                    {
                        "action": "setup_approved_spec",
                        "spec": num,
                        "title": spec["title"],
                        "file": spec["file"],
                        "needs": needs,
                    },
                    blocked,
                )

        if status.lower() in ("approved", "implementing"):
            needs = []
            if not ms:
                needs.append("milestone")
            if not spec_issues:
                needs.append("issues")
            if needs:
                return (
                    {
                        "action": "setup_approved_spec",
                        "spec": num,
                        "title": spec["title"],
                        "file": spec["file"],
                        "needs": needs,
                    },
                    blocked,
                )

    # Priority 4: Post-merge Spec Close-out (Done PR) & Milestone closure
    for spec in specs:
        num = spec["num"]
        status = (spec.get("spec_status") or spec.get("backlog_status") or "").strip()
        ms = milestones_by_spec.get(num)
        spec_issues = issues_by_spec.get(num) or []
        spec_open_prs = open_prs_by_spec.get(num) or []

        if status.lower() in ("approved", "implementing"):
            if spec_issues and all((i.get("state") or "").upper() == "CLOSED" for i in spec_issues):
                if not spec_open_prs:
                    return (
                        {
                            "action": "close_out_spec",
                            "spec": num,
                            "title": spec["title"],
                            "file": spec["file"],
                            "closed_issues": [i["number"] for i in spec_issues],
                        },
                        blocked,
                    )

        if status.lower() == "done":
            if ms and (ms.get("state") or "").lower() == "open":
                return (
                    {
                        "action": "close_milestone",
                        "spec": num,
                        "title": spec["title"],
                        "milestone_number": ms.get("number"),
                        "milestone_title": ms.get("title"),
                    },
                    blocked,
                )

    return None, blocked


def fetch_github_and_git_state(repo: str, skip_fetch: bool) -> tuple[list[dict[str, Any]], list[dict[str, str]], list[dict[str, Any]], list[dict[str, Any]]]:
    if not skip_fetch:
        run_cmd(["git", "fetch", "origin", "main", "--quiet"])

    pr_list_raw = run_cmd(["gh", "pr", "list", "-R", repo, "--state", "open", "--limit", "30", "--json", "number"]).stdout
    pr_numbers = [item["number"] for item in json.loads(pr_list_raw or "[]")]

    pr_fields = "number,title,body,headRefName,headRefOid,mergeable,statusCheckRollup,files,reviews,comments,commits"
    open_prs: list[dict[str, Any]] = []
    for pr_num in pr_numbers:
        view_raw = run_cmd(["gh", "pr", "view", str(pr_num), "-R", repo, "--json", pr_fields]).stdout
        open_prs.append(json.loads(view_raw))

    ms_raw = run_cmd(["gh", "api", f"repos/{repo}/milestones?state=all&per_page=100"]).stdout
    milestones = json.loads(ms_raw or "[]")

    issues_raw = run_cmd(
        ["gh", "issue", "list", "-R", repo, "--state", "all", "--limit", "200", "--json", "number,title,state,milestone"]
    ).stdout
    issues = json.loads(issues_raw or "[]")

    backlog_md = run_cmd(["git", "show", "origin/main:docs/specs/BACKLOG.md"]).stdout
    specs = parse_backlog_specs(backlog_md)
    for spec in specs:
        res = run_cmd(["git", "show", f"origin/main:{spec['file']}"], check=False)
        if res.returncode == 0:
            spec_status = parse_spec_status(res.stdout)
            if spec_status:
                spec["spec_status"] = spec_status

    return open_prs, specs, milestones, issues


def gh_compare_files(repo: str, _pr_num: int, base_sha: str, head_sha: str) -> set[str] | None:
    res = run_cmd(["gh", "api", f"repos/{repo}/compare/{base_sha}...{head_sha}", "--jq", "[.files[].filename]"], check=False)
    if res.returncode != 0:
        return None
    try:
        return set(json.loads(res.stdout or "[]"))
    except json.JSONDecodeError:
        return None


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Deterministic triage gate for Roomlock Antigravity automation.")
    parser.add_argument("--repo", default=DEFAULT_REPO, help="GitHub repository (owner/name)")
    parser.add_argument("--skip-fetch", action="store_true", help="Do not run git fetch origin main")
    parser.add_argument("--ignore-creds", action="store_true", help="Do not block review actions when reviewer creds are unset")
    parser.add_argument("--verbose", action="store_true", help="Print detailed output")
    parser.add_argument("--json", dest="as_json", action="store_true", help="Emit JSON output")
    args = parser.parse_args(argv)

    open_prs, specs, milestones, issues = fetch_github_and_git_state(args.repo, skip_fetch=args.skip_fetch)
    if args.ignore_creds:
        creds_ok, creds_reason = True, None
    else:
        creds_ok, creds_reason = check_reviewer_credentials()

    action, blocked = evaluate_state(
        open_prs=open_prs,
        specs=specs,
        milestones=milestones,
        issues=issues,
        compare_files_fn=lambda pr_num, base_sha, head_sha: gh_compare_files(args.repo, pr_num, base_sha, head_sha),
        creds_ok=creds_ok,
        creds_reason=creds_reason,
    )

    if action:
        if args.as_json or args.verbose:
            print(json.dumps({"status": "actionable", "work": action, "blocked": blocked}, indent=2))
        else:
            print(f"actionable: {action['action']} ({json.dumps(action)})")
        return 0

    if args.as_json:
        print(json.dumps({"status": "blocked" if blocked else "idle", "blocked": blocked}, indent=2))
    elif blocked:
        for msg in blocked:
            print(f"blocked: {msg}", file=sys.stderr)
    elif args.verbose:
        print("idle: no actionable Antigravity work")
    return 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print(f"error: {exc}", file=sys.stderr)
        sys.exit(2)
