#!/usr/bin/env python3
"""CI wall times, the same way for the baseline and the result (spec 007 R1, R2).

Wall time is a run's `updated_at` minus its `run_started_at`, so time queued
before the first job starts is not counted (spec 007, under R4). Pull request
runs are classed with ci_changes.py using the PR's files: `docs_only`, `web`
(touches web/, other paths allowed), `api` (touches api/ but not web/) or
`other`. Pushes to main are their own class.

Usage: python3 scripts/ci_timings.py [--runs 60] [--after RUN_ID]
Needs the `gh` CLI, signed in. Only successful runs of the CI workflow count.
"""
import argparse
import json
import pathlib
import statistics
import subprocess
import sys
from datetime import datetime

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from ci_changes import classify  # noqa: E402

REPO = "artaro/roomlock"


def gh(path):
    return json.loads(subprocess.run(["gh", "api", path], check=True, capture_output=True, text=True).stdout)


def ts(s):
    return datetime.fromisoformat(s.replace("Z", "+00:00"))


def pr_class(number, cache={}):
    if number not in cache:
        files = [f["filename"] for f in gh(f"repos/{REPO}/pulls/{number}/files?per_page=100")]
        c = classify(files)
        cache[number] = "docs_only" if c["docs_only"] else "web" if c["web"] else "api" if c["api"] else "other"
    return cache[number]


def pr_number(run):
    # Ask by commit: run.pull_requests names whatever PR the branch has *now*,
    # which is wrong once a branch is reused, and is empty once it's deleted.
    pulls = gh(f"repos/{REPO}/commits/{run['head_sha']}/pulls")
    if pulls:
        return pulls[0]["number"]
    return run["pull_requests"][0]["number"] if run["pull_requests"] else None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--runs", type=int, default=60, help="how many recent successful runs to read")
    ap.add_argument("--after", type=int, default=0, help="only runs with an id greater than this")
    args = ap.parse_args()

    runs = gh(f"repos/{REPO}/actions/runs?status=success&per_page={min(args.runs, 100)}")["workflow_runs"]
    by_class = {}
    for r in runs:
        if r["name"] != "CI" or r["id"] <= args.after:
            continue
        wall = (ts(r["updated_at"]) - ts(r["run_started_at"])).total_seconds()
        if r["event"] == "pull_request" and pr_number(r):
            cls = "pr:" + pr_class(pr_number(r))
        elif r["event"] == "push":
            cls = "push:main"
        else:
            cls = r["event"]
        by_class.setdefault(cls, []).append(wall)
        print(f"{r['id']}\t{cls}\t{wall:.0f}s\t{r['display_title'][:60]}")
    print()
    for cls, walls in sorted(by_class.items()):
        print(f"{cls}: n={len(walls)} median={statistics.median(walls):.0f}s max={max(walls):.0f}s")


if __name__ == "__main__":
    main()
