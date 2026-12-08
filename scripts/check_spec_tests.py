#!/usr/bin/env python3
"""Checks that specs and tests agree (rule 6, "Done means proven").

For every spec in docs/specs/:
  * every requirement ID in section 5 appears in the section 8 test plan;
  * every Go test named in section 8 (`TestX_R3_...`, or a `TestX_R3_*`
    prefix) exists as a func in api/**/*_test.go;
  * every web test named in section 8 (`005 R5: title`) exists as a
    test(...) or it(...) title in web/src/**/*.test.ts(x) or
    web/e2e/**/*.spec.ts (spec 005 R17). A title built from a template
    string (`005 R12: no axe violations (${state})`) matches on its text
    before the first `${`;
  * every infra check named in section 8 exists as `check "007 R13: title"`
    in deploy/**/*.sh (spec 007 R23), matched like a web title.

Specs with status Done fail the build on any problem. Specs still being
implemented only get warnings, because their tests land PR by PR.
Rows proven by a measurement or a CI step name no test and are skipped.

Run from the repository root: python3 scripts/check_spec_tests.py
(or pass another root, as scripts/test_check_spec_tests.py does).
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else pathlib.Path(__file__).resolve().parent.parent
SPECS = sorted((ROOT / "docs" / "specs").glob("[0-9][0-9][0-9]-*.md"))
SKIP_DIRS = {"node_modules", ".next"}

tests = set()
for f in (ROOT / "api").rglob("*_test.go"):
    tests.update(re.findall(r"^func (Test\w+)\(", f.read_text(), re.M))


def web_files():
    for base, pattern in (("web/src", "*.test.ts"), ("web/src", "*.test.tsx"), ("web/e2e", "*.spec.ts")):
        for f in (ROOT / base).rglob(pattern):
            if not SKIP_DIRS.intersection(f.parts):
                yield f


# The title ends at its own closing quote, so "the URL's dates" keeps its apostrophe.
WEB_TITLE = re.compile(r"""\b(?:test|it)\(\s*(['"`])(\d{3} R\d+:(?:(?!\1)[^$])*)(\$\{)?""")
web_exact, web_prefix = set(), set()
for f in web_files():
    for _quote, title, templated in WEB_TITLE.findall(f.read_text()):
        # "005 R12: no axe violations (${x})" -> "005 R12: no axe violations"
        (web_prefix if templated else web_exact).add(title.rstrip(" ([-,:") if templated else title)


# Spec 007 R23: infra checks in deploy scripts: check "007 R13: title" ...
SHELL_TITLE = re.compile(r"""\bcheck\s+(['"])(\d{3} R\d+:(?:(?!\1).)*)\1""")
shell_count = 0
for f in (ROOT / "deploy").rglob("*.sh") if (ROOT / "deploy").is_dir() else []:
    for _quote, title in SHELL_TITLE.findall(f.read_text()):
        web_exact.add(title)
        shell_count += 1


def web_test_exists(name):
    # A template title matches the plan entry its fixed text starts with. Not the
    # reverse: a longer entry ("... with a modal open") needs its own test.
    return name in web_exact or any(p.startswith(name) for p in web_prefix)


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

    for name in sorted(set(re.findall(r"`(\d{3} R\d+:[^`]+)`", plan))):
        if not web_test_exists(name):
            problems.append(f"test '{name}' is in the test plan but not in web/ or deploy/*.sh")

    for p in problems:
        level = "error" if strict else "warning"
        print(f"{level}: {spec.name} ({status}): {p}")
    if strict:
        errors += len(problems)
    else:
        warnings += len(problems)

print(f"checked {len(SPECS)} specs against {len(tests)} Go tests, {len(web_exact) + len(web_prefix) - shell_count} web tests and {shell_count} deploy checks: {errors} errors, {warnings} warnings")
sys.exit(1 if errors else 0)
