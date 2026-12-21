#!/usr/bin/env python3
"""Checks that a PR body stays short enough to read in a minute (ADR 0006).

The body follows .github/pull_request_template.md:
  * it has a `## Summary` section of at most 150 words;
  * everything outside `<details>` blocks is at most 300 words, so long
    material (each review finding, benchmarks, screenshots) is collapsed.

Words are whitespace-separated tokens holding a letter or a digit, so list
markers, table pipes and checkboxes don't count. HTML comments (the
template's hints) don't count either.

Applies from PR #130 on, when the template changed. PRs opened by bots
(Dependabot) are skipped: their bodies are generated.

In CI the body, number and author come from the environment:
  PR_BODY, PR_NUMBER, PR_AUTHOR. Locally: python3 scripts/check_pr_body.py < body.md
"""
import os
import re
import sys

FIRST_PR = 130
SUMMARY_MAX = 150
VISIBLE_MAX = 300

COMMENT = re.compile(r"<!--.*?-->", re.S)
# A real <details> tag starts its line; one mentioned in a sentence or in
# inline code (`<details>`) is text and is counted.
DETAILS = re.compile(r"^[ \t]*<details\b.*?</details\s*>", re.S | re.I | re.M)
SUMMARY = re.compile(r"^##[ \t]+Summary[ \t]*$", re.M | re.I)
NEXT_SECTION = re.compile(r"^(?:##?[ \t]|[ \t]*<details\b)", re.M | re.I)
WORD = re.compile(r"[A-Za-z0-9]")


def words(text):
    return sum(1 for token in text.split() if WORD.search(token))


def problems(body):
    """The reasons this body is too long or misshaped; empty when it passes."""
    body = COMMENT.sub("", body.replace("\r\n", "\n"))
    found = []
    heading = SUMMARY.search(body)
    if heading is None:
        found.append("the body has no '## Summary' section; start from .github/pull_request_template.md")
    else:
        rest = body[heading.end():]
        end = NEXT_SECTION.search(rest)
        n = words(rest[:end.start()] if end else rest)
        if n > SUMMARY_MAX:
            found.append(f"the Summary has {n} words; the limit is {SUMMARY_MAX}. Move detail into the <details> block")
    visible = words(DETAILS.sub("", body))
    if visible > VISIBLE_MAX:
        found.append(f"the body has {visible} words outside <details>; the limit is {VISIBLE_MAX}. Collapse the rest")
    return found


def main():
    number = int(os.environ.get("PR_NUMBER") or 0)
    author = os.environ.get("PR_AUTHOR", "")
    if author.endswith("[bot]"):
        print(f"skipped: opened by {author}")
        return 0
    if number and number < FIRST_PR:
        print(f"skipped: #{number} was opened before the short template (#{FIRST_PR})")
        return 0
    body = os.environ["PR_BODY"] if "PR_BODY" in os.environ else sys.stdin.read()
    found = problems(body)
    for p in found:
        print(f"::error::{p}")
    if not found:
        print("OK: the PR body is within its word limits")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
