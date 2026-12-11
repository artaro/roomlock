#!/usr/bin/env python3
"""Spot repeating review findings (CONTRIBUTING.md, "Learning from review findings").

Reads the table in docs/review-log.md, the category list and the prevention
rules in CONTRIBUTING.md, and does two different jobs.

Schema errors fail the build (exit 1), because a malformed row hides the
pattern it belongs to. A row is an error when:
  * it doesn't have 7 columns, or the table markers are missing;
  * its PR isn't `#123`, or its spec isn't `NNN` or `-`;
  * its severity isn't blocker, should-fix or nit;
  * its category isn't on the list, `none`, or `other: <name>` with a
    lower-case kebab-case name (a bare `other` is an error);
  * its rule isn't `-` or a rule defined in CONTRIBUTING.md (`P1`, `P1, P3`).

Pattern warnings never fail the build. They warn when:
  1. a category shows up in 2 or more PRs and some of those findings have no
     prevention rule yet (a pattern worth a rule);
  2. a blocker has no prevention rule;
  3. the same `other: <name>` shows up in 2 or more PRs (promote it to the list);
  4. more than 20% of findings are `other` (the list is too narrow).

Pass a repository root to check another tree, as test_review_patterns.py does.
"""

import os
import re
import sys
from collections import defaultdict
from pathlib import Path

ROOT = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else Path(__file__).resolve().parent.parent
LOG = ROOT / "docs" / "review-log.md"
CONTRIBUTING = ROOT / "CONTRIBUTING.md"
OTHER_SHARE_LIMIT = 0.20
SEVERITIES = {"blocker", "should-fix", "nit"}
OTHER = re.compile(r"other: ([a-z0-9]+(?:-[a-z0-9]+)*)")


def between(text, name):
    m = re.search(rf"<!-- {name}:start -->(.*?)<!-- {name}:end -->", text, re.S)
    return m.group(1) if m else None


def categories():
    block = between(CONTRIBUTING.read_text(), "categories")
    if block is None:
        return None
    return set(re.findall(r"^\|\s*`([a-z-]+)`\s*\|", block, re.M))


def rule_ids():
    return set(re.findall(r"^\|\s*(P\d+)\s*\|", CONTRIBUTING.read_text(), re.M))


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


def schema_errors(found, known, rules):
    """Rows that break the log's format. Each one fails the build."""
    errors = []
    for r in found:
        if "bad" in r:
            errors.append(f"row does not have 7 columns: {r['bad']}")
            continue
        where = r["pr"]
        if not re.fullmatch(r"#\d+", r["pr"]):
            errors.append(f"PR '{r['pr']}' is not written as #123: {r['summary']}")
        if not re.fullmatch(r"\d{3}|-", r["spec"]):
            errors.append(f"{where}: spec '{r['spec']}' is not NNN or -")
        cat = r["category"]
        if cat == "none":
            continue
        if r["severity"] not in SEVERITIES:
            errors.append(f"{where}: unknown severity '{r['severity']}' (use blocker, should-fix or nit)")
        if cat.startswith("other"):
            if not OTHER.fullmatch(cat):
                errors.append(f"{where}: '{cat}' needs a name, written 'other: <kebab-case-name>': {r['summary']}")
        elif cat not in known:
            errors.append(f"{where}: category '{cat}' is not on the list in CONTRIBUTING.md; use one, or 'other: <name>'")
        if r["rule"] != "-":
            for rule in (x.strip() for x in r["rule"].split(",")):
                if rule not in rules:
                    errors.append(f"{where}: rule '{rule}' is not defined in CONTRIBUTING.md (use '-' or P1, P2, ...)")
    return errors


def pattern_warnings(findings):
    """Repeating patterns worth a prevention rule. Never fails the build."""
    warnings = []
    by_category = defaultdict(list)
    by_other = defaultdict(set)
    for r in findings:
        cat = r["category"]
        m = OTHER.fullmatch(cat)
        if m:
            by_other[m.group(1)].add(r["pr"])
            by_category["other"].append(r)
        else:
            by_category[cat].append(r)
        if r["severity"] == "blocker" and r["rule"] == "-":
            warnings.append(f"{r['pr']}: blocker with no prevention rule yet: {r['summary']}")

    for cat, rs in sorted(by_category.items()):
        if cat == "other":
            continue
        prs = sorted({r["pr"] for r in rs}, key=lambda p: int(p[1:]) if p[1:].isdigit() else 0)
        unguarded = [r for r in rs if r["rule"] == "-"]
        if len(prs) >= 2 and unguarded:
            warnings.append(f"'{cat}' found in {len(prs)} PRs ({', '.join(prs)}), {len(unguarded)} finding(s) with no prevention rule: consider one")

    for name, prs in sorted(by_other.items()):
        if len(prs) >= 2:
            warnings.append(f"'other: {name}' found in {len(prs)} PRs ({', '.join(sorted(prs))}): propose adding '{name}' to the category list")

    if findings:
        share = len(by_category["other"]) / len(findings)
        if share > OTHER_SHARE_LIMIT:
            warnings.append(f"{share:.0%} of findings are 'other' (limit {OTHER_SHARE_LIMIT:.0%}): the category list needs a refresh")
    return warnings


def main():
    gha = os.environ.get("GITHUB_ACTIONS") == "true"

    def report(level, msg):
        if gha:
            print(f"::{level} title=Review log::{msg}")
        else:
            print(f"{level}: {msg}")

    known = categories()
    found = rows()
    if known is None or found is None:
        report("error", "could not find the category list or the review-log table markers")
        return 1

    errors = schema_errors(found, known, rule_ids())
    for e in errors:
        report("error", e)

    findings = [r for r in found if "bad" not in r and r["category"] != "none"]
    warnings = pattern_warnings(findings)
    for w in warnings:
        report("warning", w)

    prs = {r["pr"] for r in found if "pr" in r}
    print(f"review log: {len(findings)} findings across {len(prs)} PRs, {len(errors)} error(s), {len(warnings)} warning(s)")
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
