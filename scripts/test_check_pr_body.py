#!/usr/bin/env python3
"""Self-test for check_pr_body.py (ADR 0006)."""
import os
import pathlib
import subprocess
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from check_pr_body import problems, review_problems, words  # noqa: E402

REST = "\n\n**Risk:** Low.\n\n**Checked:** Tests.\n"
SCRIPT = pathlib.Path(__file__).resolve().parent / "check_pr_body.py"
TEMPLATE = (pathlib.Path(__file__).resolve().parent.parent / ".github" / "pull_request_template.md").read_text()
failures = 0


def expect(name, got, want):
    global failures
    if got != want:
        failures += 1
        print(f"FAIL {name}: got {got!r}, want {want!r}")


def details(n):
    return "\n<details>\n<summary>Details</summary>\n\n" + "more " * n + "\n\n</details>\n"


def body(visible_words, extra="", details_words=0):
    """A PR body with exactly this many visible words, before `extra`."""
    head = "<!-- attribution -->\n_Requested by **Art**_\n\n**Merge?** Ready.\n\n**What:** "
    fill = visible_words - words(head.split("-->")[1]) - words(REST)
    return head + "word " * fill + REST + extra + details(details_words)


def review(visible_words, findings=0):
    """A review with exactly this many visible words and this many findings."""
    head = "**Fix this before merging.**\n\n" if findings else "**Clean: nothing to fix.**\n\n"
    head += "".join(f"{i + 1}. **should-fix: a problem.**\n" for i in range(findings))
    return head + "\n" + "word " * (visible_words - words(head)) + "\n" + details(500)


# Counting: markers, pipes and checkboxes are not words; comments are ignored.
expect("words", words("- [ ] **What:** adds | a | row"), 4)
expect("comment ignored", problems(body(150, extra="<!-- " + "x " * 500 + "-->")), [])

# The template itself passes, so a PR that starts from it is never red for its hints.
expect("template", problems(TEMPLATE), [])

# Visible limit: 150 passes, 151 fails, and text inside <details> is free.
expect("at limit", problems(body(150)), [])
expect("over limit", len(problems(body(151))), 1)
expect("collapsed", problems(body(20, details_words=2000)), [])

# Merge? comes first, after the attribution line only; the other three must be there.
expect("no attribution", problems("**Merge?** Ready.\n\n**What:** a fix." + REST), [])
expect("Merge? not first", len(problems("**What:** a fix.\n\n**Merge?** Ready." + REST)), 1)
expect("old template", len(problems("## Summary\n\n- **What:** a fix.\n")), 4)
expect("no What", len(problems("**Merge?** Ready." + REST)), 1)
expect("no Risk", len(problems(body(20).replace("**Risk:** ", ""))), 1)
expect("no Checked", len(problems(body(20).replace("**Checked:** ", ""))), 1)
expect("What only in Details", len(problems("**Merge?** Ready." + REST + "<details>\n**What:** x\n</details>\n")), 1)

# A <details> mentioned in the text is not a block, so it doesn't hide the
# text after it (review of #130).
expect("mention is not a block",
       len(problems(body(20, extra="see `<details>` " + "w " * 200))), 1)

# Windows line endings in a body pasted from a browser.
expect("crlf", problems(body(150).replace("\n", "\r\n")), [])

# Reviews: the verdict comes first, and the limit grows from the third finding on.
expect("review at limit", review_problems(review(100)), [])
expect("review over", len(review_problems(review(101))), 1)
expect("two findings at limit", review_problems(review(100, findings=2)), [])
expect("two findings over", len(review_problems(review(101, findings=2))), 1)
expect("four findings at limit", review_problems(review(180, findings=4)), [])
expect("four findings over", len(review_problems(review(181, findings=4))), 1)
expect("nits and blockers count too", review_problems(
    review(180, findings=4).replace("should-fix", "nit", 2).replace("should-fix", "blocker", 1)), [])
expect("verdict not first", len(review_problems("Review 1 of #171.\n\n**Clean: nothing to fix.**\n")), 1)


def run(env_extra, stdin="", args=()):
    env = {k: v for k, v in os.environ.items() if not k.startswith("PR_")}
    env.update(env_extra)
    return subprocess.run([sys.executable, str(SCRIPT), *args], input=stdin, env=env,
                          capture_output=True, text=True).returncode


# Scope: bots and PRs before #173 are skipped; later ones are checked.
expect("bot skipped", run({"PR_AUTHOR": "dependabot[bot]", "PR_NUMBER": "200", "PR_BODY": "x"}), 0)
expect("old PR skipped", run({"PR_AUTHOR": "artaro", "PR_NUMBER": "172", "PR_BODY": "x"}), 0)
expect("new PR checked", run({"PR_AUTHOR": "artaro", "PR_NUMBER": "173", "PR_BODY": "x"}), 1)
expect("new PR passes", run({"PR_AUTHOR": "artaro", "PR_NUMBER": "173", "PR_BODY": body(20)}), 0)
expect("stdin", run({}, stdin=body(151)), 1)
expect("review passes", run({}, stdin=review(50), args=["--review"]), 0)
expect("review fails", run({}, stdin=review(101), args=["--review"]), 1)

print(f"check_pr_body self-test: {failures} failures")
sys.exit(1 if failures else 0)
