#!/usr/bin/env python3
"""Spot repeating review findings (CONTRIBUTING.md, "Learning from review findings").

Reads the table in docs/review-log.md and the category list in CONTRIBUTING.md,
then warns when:
  1. a category shows up in 2 or more PRs and some of those findings have no
     prevention rule yet (a pattern worth a rule);
  2. a blocker has no prevention rule;
  3. the same `other: <name>` shows up in 2 or more PRs (promote it to the list);
  4. more than 20% of findings are `other` (the list is too narrow);
  5. a row uses a category that isn't on the list.

It only ever warns: it always exits 0, so it can never block a merge.
"""

import os
import re
import sys
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
LOG = ROOT / "docs" / "review-log.md"
CONTRIBUTING = ROOT / "CONTRIBUTING.md"
OTHER_SHARE_LIMIT = 0.20
SEVERITIES = {"blocker", "should-fix", "nit"}


def between(text, name):
    m = re.search(rf"<!-- {name}:start -->(.*?)<!-- {name}:end -->", text, re.S)
    return m.group(1) if m else None


def categories():
    block = between(CONTRIBUTING.read_text(), "categories")
    if block is None:
        return None
    return set(re.findall(r"^\|\s*`([a-z-]+)`\s*\|", block, re.M))


def rows():
    block = between(LOG.read_text(), "review-log")
    if block is None:
        return None
    out = []
    for line in block.strip().splitlines()[2:]:  # skip header and divider
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        if len(cells) != 7:
            out.append({"bad": line})
            continue
        pr, spec, severity, category, summary, fix, rule = cells
        out.append({"pr": pr, "spec": spec, "severity": severity,
                    "category": category, "summary": summary, "rule": rule})
    return out


def main():
    gha = os.environ.get("GITHUB_ACTIONS") == "true"
    warnings = []

    def warn(msg):
        warnings.append(msg)
        print(f"::warning title=Review pattern::{msg}" if gha else f"warning: {msg}")

    known = categories()
    found = rows()
    if known is None or found is None:
        warn("could not find the category list or the review-log table markers")
        return 0

    findings = []
    for r in found:
        if "bad" in r:
            warn(f"review-log row does not have 7 columns: {r['bad']}")
        elif r["category"] != "none":
            findings.append(r)

    by_category = defaultdict(list)
    by_other = defaultdict(set)
    for r in findings:
        cat = r["category"]
        if r["severity"] not in SEVERITIES:
            warn(f"{r['pr']}: unknown severity '{r['severity']}' (use blocker, should-fix or nit)")
        if cat.startswith("other:"):
            name = cat.split(":", 1)[1].strip()
            by_other[name].add(r["pr"])
            by_category["other"].append(r)
        elif cat in known:
            by_category[cat].append(r)
        else:
            warn(f"{r['pr']}: category '{cat}' is not on the list; use one from CONTRIBUTING.md or 'other: <name>'")
        if r["severity"] == "blocker" and r["rule"] in ("-", ""):
            warn(f"{r['pr']}: blocker with no prevention rule yet: {r['summary']}")

    for cat, rs in sorted(by_category.items()):
        if cat == "other":
            continue
        prs = sorted({r["pr"] for r in rs})
        unguarded = [r for r in rs if r["rule"] in ("-", "")]
        if len(prs) >= 2 and unguarded:
            warn(f"'{cat}' found in {len(prs)} PRs ({', '.join(prs)}), {len(unguarded)} finding(s) with no prevention rule: consider one")

    for name, prs in sorted(by_other.items()):
        if len(prs) >= 2:
            warn(f"'other: {name}' found in {len(prs)} PRs ({', '.join(sorted(prs))}): propose adding '{name}' to the category list")

    if findings:
        share = len(by_category["other"]) / len(findings)
        if share > OTHER_SHARE_LIMIT:
            warn(f"{share:.0%} of findings are 'other' (limit {OTHER_SHARE_LIMIT:.0%}): the category list needs a refresh")

    prs = {r["pr"] for r in found if "pr" in r}
    print(f"review log: {len(findings)} findings across {len(prs)} PRs, {len(warnings)} warning(s)")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as e:  # never block a merge, even on a bug here
        print(f"::warning title=Review pattern::review_patterns.py failed: {e}")
        sys.exit(0)
