#!/usr/bin/env python3
"""Self-test for check_spec_tests.py (spec 005 R17, rule P5).

Builds a tiny repository in a temp dir with one Done spec, then checks that
the checker reports a missing web test, accepts an exact and a template-string
title (and an apostrophe inside a double-quoted one), and ignores test files under node_modules.

A second tree checks the spec paperwork (rule P5): Status agrees with
BACKLOG.md, no [BLOCKING] left once approved, and a Done spec has its
Implementation PRs and Outcome.
"""
import pathlib
import subprocess
import sys
import tempfile

CHECKER = pathlib.Path(__file__).resolve().parent / "check_spec_tests.py"

SPEC = """# 999: Fixture

| | |
| --- | --- |
| Status | Done |
| Implementation PRs | #1 |

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | Exact title |
| R2 | Template title |
| R3 | Missing title |
| R4 | Longer than a template prefix |
| R5 | Apostrophe in a double-quoted title |
| R6 | A deploy script check |
| R7 | A deploy check nobody wrote |

## 8. Test plan

| Requirement | How | Test |
| --- | --- | --- |
| R1 | Unit | `999 R1: exact title matches` |
| R2 | e2e | `999 R2: no axe violations` |
| R3 | Unit | `999 R3: nobody wrote this test` |
| R4 | e2e | `999 R2: no axe violations with a modal open` |
| R5 | Unit | `999 R5: keeps the URL's dates` |
| R6 | Shell check | `999 R6: certificate is trusted` |
| R7 | Shell check | `999 R7: no such check` |

## 9. Tasks

## 10. Risks and open questions

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

- It shipped.
"""

BACKLOG = """| # | Spec | Delivers | Main concepts learned | Depends on | Status |
| --- | --- | --- | --- | --- | --- |
| **M1** | **Fixture** | | | | |
{rows}
"""


def paperwork_spec(status, prs="#1", risks="No [BLOCKING] questions.", outcome="- It shipped."):
    return f"""# 9xx: Paperwork

| | |
| --- | --- |
| Status | {status} |
| Implementation PRs | {prs} |

## 5. Requirements

## 8. Test plan

## 9. Tasks

## 10. Risks and open questions

{risks}

## 11. Outcome (filled in when Done)

{outcome}

## 12. Interview notes
"""


def check_paperwork(failures):
    specs = {
        # name: (spec text, BACKLOG status, expected message or None)
        "901-ok.md": (paperwork_spec("Done"), "Done", None),
        "902-in-review-blocking.md": (paperwork_spec("In review", risks="- **[BLOCKING]** which port?"), "In review", None),
        "903-mismatch.md": (paperwork_spec("In review"), "Approved", "Status is 'In review' but BACKLOG.md says 'Approved'"),
        "904-blocking.md": (paperwork_spec("Approved", risks="- **[BLOCKING]** which port?"), "Approved", "still has a [BLOCKING] question"),
        "905-no-prs.md": (paperwork_spec("Done", prs="(filled in later)"), "Done", "Implementation PRs row is missing or empty"),
        "906-template-outcome.md": (paperwork_spec("Done", outcome="What shipped, measured results, what surprised us, and what we would do differently."), "Done", "'## 11. Outcome' is missing or still the template text"),
        "907-empty-outcome.md": (paperwork_spec("Done", outcome=""), "Done", "'## 11. Outcome' is missing or still the template text"),
        "908-unlisted.md": (paperwork_spec("Draft"), None, "is not listed in BACKLOG.md"),
    }
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        (root / "docs/specs").mkdir(parents=True)
        (root / "api").mkdir()
        rows = []
        for name, (text, listed, _) in specs.items():
            (root / "docs/specs" / name).write_text(text)
            if listed:
                rows.append(f"| {name[:3]} | [x]({name}) | x | x | none | {listed} |")
        rows.append("| 909 | [Gone](909-gone.md) | x | x | none | Draft |")
        rows.append("| 910 | Not written yet | x | x | none | Not started |")
        (root / "docs/specs/BACKLOG.md").write_text(BACKLOG.format(rows="\n".join(rows)))

        out = run(root)
        if out.returncode != 1:
            failures.append(f"paperwork: expected exit 1, got {out.returncode}")
        for name, (_text, _listed, want) in specs.items():
            lines = [l for l in out.stdout.splitlines() if l.startswith(f"error: {name}")]
            if want is None and lines:
                failures.append(f"paperwork: {name} was reported although it is fine: {lines}")
            if want is not None and not any(want in l for l in lines):
                failures.append(f"paperwork: {name} should report '{want}', got {lines}")
        if "909 links to 909-gone.md, which does not exist" not in out.stdout:
            failures.append("paperwork: a BACKLOG link to a missing spec was not reported")
        if "910" in out.stdout:
            failures.append("paperwork: a Not started row with no file was reported")


def run(root):
    return subprocess.run([sys.executable, str(CHECKER), str(root)], capture_output=True, text=True)


def main():
    with tempfile.TemporaryDirectory() as d:
        root = pathlib.Path(d)
        (root / "docs/specs").mkdir(parents=True)
        (root / "api").mkdir()
        (root / "web/src").mkdir(parents=True)
        (root / "web/e2e").mkdir()
        (root / "web/src/node_modules/x").mkdir(parents=True)
        (root / "web/e2e/.next").mkdir()
        (root / "docs/specs/999-fixture.md").write_text(SPEC)
        (root / "docs/specs/BACKLOG.md").write_text(BACKLOG.format(rows="| 999 | [Fixture](999-fixture.md) | x | x | none | Done |"))
        (root / "deploy").mkdir()
        (root / "deploy/verify.sh").write_text('check "999 R6: certificate is trusted" curl -sf https://x\n')
        (root / "web/src/a.test.ts").write_text('it("999 R1: exact title matches", () => {});\nit("999 R5: keeps the URL\'s dates", () => {});\n')
        (root / "web/e2e/b.spec.ts").write_text("test(`999 R2: no axe violations (${page})`, async () => {});\n")
        # A matching title under node_modules must not count.
        (root / "web/src/node_modules/x/c.test.ts").write_text('it("999 R3: nobody wrote this test", () => {});\n')
        (root / "web/e2e/.next/d.spec.ts").write_text('test("999 R3: nobody wrote this test", () => {});\n')

        out = run(root)
        failures = []
        if out.returncode != 1:
            failures.append(f"expected exit 1 for a missing test, got {out.returncode}")
        if "999 R3: nobody wrote this test" not in out.stdout:
            failures.append("the missing R3 test was not reported")
        if "999 R2: no axe violations with a modal open" not in out.stdout:
            failures.append("a plan entry longer than a template title's prefix was not reported")
        if "999 R7: no such check" not in out.stdout:
            failures.append("the missing R7 deploy check was not reported")
        for ok in ("'999 R1", "'999 R2: no axe violations'", "999 R5", "999 R6"):
            if ok in out.stdout:
                failures.append(f"{ok} was reported although its test exists")

        (root / "web/src/c.test.ts").write_text(
            "it('999 R3: nobody wrote this test', () => {});\nit('999 R2: no axe violations with a modal open', () => {});\n")
        (root / "deploy/more.sh").write_text("check '999 R7: no such check' true\n")
        out = run(root)
        if out.returncode != 0:
            failures.append(f"expected exit 0 once every test exists, got {out.returncode}: {out.stdout}")

    check_paperwork(failures)

    for f in failures:
        print(f"FAIL: {f}")
    print("check_spec_tests self-test:", "failed" if failures else "passed")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
