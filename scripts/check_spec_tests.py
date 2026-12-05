#!/usr/bin/env python3
"""Checks that specs and tests agree (rule 6, "Done means proven").

For every spec in docs/specs/:
  * every requirement ID in section 5 appears in the section 8 test plan;
  * every Go test named in section 8 (`TestX_R3_...`, or a `TestX_R3_*`
    prefix) exists as a func in api/**/*_test.go.

Specs with status Done fail the build on any problem. Specs still being
implemented only get warnings, because their tests land PR by PR.
Rows proven by a measurement or a CI step name no test and are skipped.

Run from the repository root: python3 scripts/check_spec_tests.py
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
SPECS = sorted((ROOT / "docs" / "specs").glob("[0-9][0-9][0-9]-*.md"))

tests = set()
for f in (ROOT / "api").rglob("*_test.go"):
    tests.update(re.findall(r"^func (Test\w+)\(", f.read_text(), re.M))


def section(text, n):
    m = re.search(rf"^## {n}\..*?(?=^## {n + 1}\.)", text, re.S | re.M)
    return m.group(0) if m else ""


errors = warnings = 0
for spec in SPECS:
    text = spec.read_text()
    status = re.search(r"^\| Status \| (.+?) \|", text, re.M)
    status = status.group(1).strip() if status else "?"
    if status in ("Draft", "In review", "Not started"):
        continue
    strict = status == "Done"
    problems = []

    reqs = set(re.findall(r"^\| (R\d+) \|", section(text, 5), re.M))
    plan = section(text, 8)
    planned = set(re.findall(r"^\| (R\d+) \|", plan, re.M))
    for r in sorted(reqs - planned, key=lambda r: int(r[1:])):
        problems.append(f"{r} is in section 5 but has no row in the section 8 test plan")

    for name in sorted(set(re.findall(r"`(Test\w+\*?)`", plan))):
        if name.endswith("*"):
            if not any(t.startswith(name[:-1]) for t in tests):
                problems.append(f"no test starts with {name[:-1]}")
        elif name not in tests:
            problems.append(f"{name} is in the test plan but not in the code")

    for p in problems:
        level = "error" if strict else "warning"
        print(f"{level}: {spec.name} ({status}): {p}")
    if strict:
        errors += len(problems)
    else:
        warnings += len(problems)

print(f"checked {len(SPECS)} specs against {len(tests)} tests: {errors} errors, {warnings} warnings")
sys.exit(1 if errors else 0)
