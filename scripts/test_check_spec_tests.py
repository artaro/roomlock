#!/usr/bin/env python3
"""Self-test for check_spec_tests.py (spec 005 R17).

Builds a tiny repository in a temp dir with one Done spec, then checks that
the checker reports a missing web test, accepts an exact and a template-string
title (and an apostrophe inside a double-quoted one), and ignores test files under node_modules.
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
"""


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

    for f in failures:
        print(f"FAIL: {f}")
    print("check_spec_tests self-test:", "failed" if failures else "passed")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
