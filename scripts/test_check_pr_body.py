#!/usr/bin/env python3
"""Self-test for check_pr_body.py (ADR 0006)."""
import os
import pathlib
import subprocess
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from check_pr_body import problems, words  # noqa: E402

SCRIPT = pathlib.Path(__file__).resolve().parent / "check_pr_body.py"
TEMPLATE = (pathlib.Path(__file__).resolve().parent.parent / ".github" / "pull_request_template.md").read_text()
failures = 0


def expect(name, got, want):
    global failures
    if got != want:
        failures += 1
        print(f"FAIL {name}: got {got!r}, want {want!r}")


def body(summary_words, extra="", details_words=0):
    return (
        "<!-- attribution -->\n_Requested by **Art**_\n\n## Summary\n\n"
        + " ".join(["word"] * summary_words)
        + "\n\n## Tested\n\n`make check-specs` passes.\n"
        + extra
        + "\n<details>\n<summary>Details</summary>\n\n"
        + " ".join(["more"] * details_words)
        + "\n\n</details>\n"
    )


# Counting: markers, pipes and checkboxes are not words; comments are ignored.
expect("words", words("- [ ] **What:** adds | a | row"), 4)
expect("comment ignored", problems(body(150, extra="<!-- " + "x " * 500 + "-->")), [])

# The template itself passes, so a PR that starts from it is never red for its hints.
expect("template", problems(TEMPLATE), [])

# Summary limit: 150 passes, 151 fails.
expect("summary at limit", problems(body(150)), [])
expect("summary over", len(problems(body(151))), 1)

# The Summary ends at the next heading or at <details>.
expect("details right after summary",
       problems("## Summary\n\nshort\n<details>\n" + "x " * 400 + "\n</details>\n"), [])

# A missing Summary fails, and so does the old heading.
expect("no summary", len(problems("## What\n\nsomething\n")), 1)
expect("old heading", len(problems("## Summary for the reviewer\n\nsomething\n")), 1)

# Visible limit: long text outside <details> fails even when the Summary is short.
expect("visible over", len(problems(body(20, extra="\n## Notes\n\n" + "w " * 300))), 1)
# The same text inside <details> passes.
expect("collapsed", problems(body(20, details_words=2000)), [])

# A <details> mentioned in the text is not a block: it neither ends the
# Summary nor hides the text after it (review of #130).
mention = "## Summary\n\n- moves detail inside `<details>` blocks\n\n## Tested\n\n" + "w " * 400 + "\n<details>\nx\n</details>\n"
expect("mention is not a block", len(problems(mention)), 1)
expect("mention stays in the Summary",
       len(problems("## Summary\n\nsee `<details>` " + "w " * 160 + "\n")), 1)

# Windows line endings in a body pasted from a browser.
expect("crlf", problems(body(150).replace("\n", "\r\n")), [])


def run(env_extra, stdin=""):
    env = {k: v for k, v in os.environ.items() if not k.startswith("PR_")}
    env.update(env_extra)
    return subprocess.run([sys.executable, str(SCRIPT)], input=stdin, env=env,
                          capture_output=True, text=True).returncode


# Scope: bots and PRs before #130 are skipped; later ones are checked.
expect("bot skipped", run({"PR_AUTHOR": "dependabot[bot]", "PR_NUMBER": "200", "PR_BODY": "x"}), 0)
expect("old PR skipped", run({"PR_AUTHOR": "artaro", "PR_NUMBER": "129", "PR_BODY": "x"}), 0)
expect("new PR checked", run({"PR_AUTHOR": "artaro", "PR_NUMBER": "130", "PR_BODY": "x"}), 1)
expect("new PR passes", run({"PR_AUTHOR": "artaro", "PR_NUMBER": "130", "PR_BODY": body(10)}), 0)
expect("stdin", run({}, stdin=body(151)), 1)

print(f"check_pr_body self-test: {failures} failures")
sys.exit(1 if failures else 0)
