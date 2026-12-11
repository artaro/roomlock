#!/usr/bin/env python3
"""Self-test for review_patterns.py.

Builds a tiny repository in a temp dir and checks that malformed review-log
rows fail the build (exit 1), while repeating patterns only warn (exit 0).
"""
import pathlib
import subprocess
import sys
import tempfile

SCRIPT = pathlib.Path(__file__).resolve().parent / "review_patterns.py"

CONTRIBUTING = """# Contributing

<!-- categories:start -->
| Category | Use for |
| --- | --- |
| `api-contract` | Contract drift |
| `docs-trail` | Missing links |
<!-- categories:end -->

| Rule | Category | Triggered by | Form | Rule |
| --- | --- | --- | --- | --- |
| P1 | `api-contract` | #1 | CI | A rule |
| P2 | `docs-trail` | #2 | CI | Another |
"""

HEADER = """| PR | spec | severity | category | summary | fix | rule? |
| --- | --- | --- | --- | --- | --- | --- |
"""

GOOD = [
    "| #1 | 001 | nit | api-contract | a | b | P1 |",
    "| #2 | 001 | nit | api-contract | a | b | - |",
    "| #3 | - | blocker | docs-trail | unguarded blocker | b | - |",
    "| #4 | 002 | should-fix | other: timezone-handling | a | b | P1, P2 |",
    "| #5 | 002 | nit | other: timezone-handling | a | b | - |",
    "| #6 | 002 | - | none | No findings | - | - |",
]

BAD = {
    "| #7 | 002 | nit | other | bare other | b | - |": "'other' needs a name",
    "| #8 | 002 | nit | other: Time Zones | not kebab-case | b | - |": "'other: Time Zones' needs a name",
    "| #9 | 002 | nit | typo-category | a | b | - |": "category 'typo-category' is not on the list",
    "| #10 | 002 | major | docs-trail | a | b | - |": "unknown severity 'major'",
    "| #11 | 002 | nit | docs-trail | a | b | P9 |": "rule 'P9' is not defined",
    "| #12 | 002 | nit | docs-trail | a | b | |": "rule '' is not defined",
    "| 13 | 002 | nit | docs-trail | no hash | b | - |": "PR '13' is not written as #123",
    "| #14 | 2 | nit | docs-trail | a | b | - |": "spec '2' is not NNN or -",
    "| #15 | 002 | nit | docs-trail | six columns | b |": "row does not have 7 columns",
}


def run(rows):
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        (root / "docs").mkdir()
        (root / "CONTRIBUTING.md").write_text(CONTRIBUTING)
        (root / "docs/review-log.md").write_text(
            "# Review log\n\n<!-- review-log:start -->\n" + HEADER + "\n".join(rows) + "\n<!-- review-log:end -->\n")
        return subprocess.run([sys.executable, str(SCRIPT), str(root)], capture_output=True, text=True,
                              env={"PATH": "/usr/bin:/bin"})


def main():
    failures = []

    out = run(GOOD)
    if out.returncode != 0:
        failures.append(f"valid rows should exit 0, got {out.returncode}: {out.stdout}")
    if "error:" in out.stdout:
        failures.append(f"valid rows reported an error: {out.stdout}")
    for want in ("#3: blocker with no prevention rule yet", "'api-contract' found in 2 PRs",
                 "'other: timezone-handling' found in 2 PRs", "of findings are 'other'"):
        if want not in out.stdout:
            failures.append(f"missing warning '{want}': {out.stdout}")

    for row, want in BAD.items():
        out = run(GOOD + [row])
        if out.returncode != 1:
            failures.append(f"{row!r} should exit 1, got {out.returncode}")
        if want not in out.stdout:
            failures.append(f"{row!r} should report '{want}': {out.stdout}")

    for f in failures:
        print(f"FAIL: {f}")
    print("review_patterns self-test:", "failed" if failures else "passed")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
