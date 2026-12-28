#!/usr/bin/env python3
"""Checks that a PR body or a review gets to the point (ADR 0006).

"Visible" text is everything outside `<details>` blocks. Long material goes
inside them.

A PR body (.github/pull_request_template.md):
  * opens with its `**Merge?**` line;
  * has a `**What:**`, a `**Risk:**` and a `**Checked:**` line;
  * has at most 150 visible words.

A review (`--review`; CONTRIBUTING.md, "Writing a review"):
  * opens with its verdict, `**Clean...` or `**Fix ...`;
  * has at most 100 visible words, plus 40 for each finding after the second.
    A finding is a numbered line: `1. **should-fix: ...`.

Words are whitespace-separated tokens holding a letter or a digit, so list
markers, table pipes and checkboxes don't count. HTML comments (the
template's hints) don't count either.

PR bodies are checked from #173 on, when the template changed. PRs opened by
bots (Dependabot) are skipped: their bodies are generated.

In CI the body, number and author come from the environment:
  PR_BODY, PR_NUMBER, PR_AUTHOR. Locally: python3 scripts/check_pr_body.py < body.md
The reviewer runs this before posting: python3 scripts/check_pr_body.py --review < review.md
"""
import os
import re
import sys

FIRST_PR = 173
VISIBLE_MAX = 150
REVIEW_MAX = 100
REVIEW_FREE_FINDINGS = 2
REVIEW_PER_FINDING = 40

COMMENT = re.compile(r"<!--.*?-->", re.S)
# A real <details> tag starts its line; one mentioned in a sentence or in
# inline code (`<details>`) is text and is counted.
DETAILS = re.compile(r"^[ \t]*<details\b.*?</details\s*>", re.S | re.I | re.M)
ATTRIBUTION = re.compile(r"^_Requested by\b.*$", re.M)
LABELS = ("What", "Risk", "Checked")
FINDING = re.compile(r"^\d+\. \*\*(?:blocker|should-fix|nit)\b", re.M)
WORD = re.compile(r"[A-Za-z0-9]")


def words(text):
    return sum(1 for token in text.split() if WORD.search(token))


def visible_text(body):
    return DETAILS.sub("", COMMENT.sub("", body.replace("\r\n", "\n")))


def problems(body):
    """The reasons this PR body is too long or misshaped; empty when it passes."""
    visible = visible_text(body)
    found = []
    if not ATTRIBUTION.sub("", visible).lstrip().startswith("**Merge?**"):
        found.append("the body must open with its '**Merge?**' line; start from .github/pull_request_template.md")
    for label in LABELS:
        if not re.search(rf"^\*\*{label}:\*\*", visible, re.M):
            found.append(f"the body has no '**{label}:**' line; start from .github/pull_request_template.md")
    n = words(visible)
    if n > VISIBLE_MAX:
        found.append(f"the body has {n} words outside <details>; the limit is {VISIBLE_MAX}. Cut or collapse the rest")
    return found


def review_problems(review):
    """The same for a review's text."""
    visible = visible_text(review)
    found = []
    if not visible.lstrip().startswith(("**Clean", "**Fix ")):
        found.append("the review must open with its verdict: '**Clean...' or '**Fix ...'")
    extra = max(0, len(FINDING.findall(visible)) - REVIEW_FREE_FINDINGS)
    limit = REVIEW_MAX + REVIEW_PER_FINDING * extra
    n = words(visible)
    if n > limit:
        found.append(f"the review has {n} words outside <details>; the limit is {limit}. Cut or collapse the rest")
    return found


def main(argv):
    if "--review" in argv:
        found, what = review_problems(sys.stdin.read()), "review"
    else:
        number = int(os.environ.get("PR_NUMBER") or 0)
        author = os.environ.get("PR_AUTHOR", "")
        if author.endswith("[bot]"):
            print(f"skipped: opened by {author}")
            return 0
        if number and number < FIRST_PR:
            print(f"skipped: #{number} was opened before the current template (#{FIRST_PR})")
            return 0
        body = os.environ["PR_BODY"] if "PR_BODY" in os.environ else sys.stdin.read()
        found, what = problems(body), "PR body"
    for p in found:
        print(f"::error::{p}")
    if not found:
        print(f"OK: the {what} opens with its point and is within its word limit")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
