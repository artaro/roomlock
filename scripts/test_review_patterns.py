#!/usr/bin/env python3
"""Self-test for review_patterns.py.

Builds a tiny repository in a temp dir and checks that malformed review-log
rows fail the build (exit 1), that a repeating pattern fails it until the
triage table covers it, and that a finding newer than its triage row fails it again.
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

<!-- triage:start -->
| Pattern | Covers up to | Decision |
| --- | --- | --- |
{triage}
<!-- triage:end -->
"""

ALL_TRIAGED = """| `blocker: #3` | #3 | One-off |
| `category: api-contract` | #2 | Watch |
| `other: timezone-handling` | #5 | Promote |
| `other-share` | #5 | Refresh the list |"""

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


def run(rows, triage=ALL_TRIAGED):
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        (root / "docs").mkdir()
        (root / "CONTRIBUTING.md").write_text(CONTRIBUTING.format(triage=triage))
        (root / "docs/review-log.md").write_text(
            "# Review log\n\n<!-- review-log:start -->\n" + HEADER + "\n".join(rows) + "\n<!-- review-log:end -->\n")
        return subprocess.run([sys.executable, str(SCRIPT), str(root)], capture_output=True, text=True,
                              env={"PATH": "/usr/bin:/bin"})


def main():
    failures = []

    out = run(GOOD)
    if out.returncode != 0 or "error:" in out.stdout:
        failures.append(f"valid rows with every pattern triaged should exit 0, got {out.returncode}: {out.stdout}")

    out = run(GOOD, triage="")
    if out.returncode != 1:
        failures.append(f"untriaged patterns should exit 1, got {out.returncode}")
    for key, want in (("blocker: #3", "#3: blocker with no prevention rule yet"),
                      ("category: api-contract", "'api-contract' found in 2 PRs"),
                      ("other: timezone-handling", "'other: timezone-handling' found in 2 PRs"),
                      ("other-share", "of findings are 'other'")):
        line = next((l for l in out.stdout.splitlines() if f"untriaged pattern `{key}`:" in l), "")
        if want not in line:
            failures.append(f"missing untriaged pattern `{key}`: {out.stdout}")

    # A triage row covers its pattern only up to its PR: #2 is newer than #1.
    out = run(GOOD, triage=ALL_TRIAGED.replace("| `category: api-contract` | #2 |", "| `category: api-contract` | #1 |"))
    if out.returncode != 1 or "untriaged pattern `category: api-contract`" not in out.stdout:
        failures.append(f"a finding newer than its triage row should fail: {out.stdout}")
    if "untriaged pattern `blocker: #3`" in out.stdout:
        failures.append(f"a triaged blocker was reported: {out.stdout}")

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
