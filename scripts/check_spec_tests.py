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

The spec's paperwork is checked too, and fails the build at any status,
because these were the most repeated review findings (`docs-trail` and
`spec-accuracy` in docs/review-log.md, rule P5 in CONTRIBUTING.md):
  * the spec's Status matches its row in BACKLOG.md, and every spec linked
    from BACKLOG.md exists;
  * an Approved, Implementing or Done spec has no [BLOCKING] marker left
    (the sentence "No [BLOCKING] questions." is allowed);
  * a Done spec lists its Implementation PRs and has a filled-in
    "## 11. Outcome" section;
  * from In review on, section 1 ends with "At a glance" and its Key
    decision, and a Done spec has its Result too.

From spec 013 on (020 was Done before these rules), two more checks fail
the build at any status, because `spec-accuracy`, `missing-edge-test` and
`test-robustness` were the biggest categories with no rule:
  * P9: sections 1 to 10 hold at most 6,000 words outside fenced code
    blocks, and more than 4,000 warns (the teaching material lives in
    docs/learn/); section 1, the one-screen summary, holds at most 250
    (ADR 0006);
  * P10: every requirement's row in the section 8 test plan fills in a
    "Fails when" column.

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


def backlog():
    """Maps spec number to (status, linked file or None) from BACKLOG.md."""
    path = ROOT / "docs" / "specs" / "BACKLOG.md"
    rows = {}
    if not path.is_file():
        return rows
    for line in path.read_text().splitlines():
        cells = [c.strip() for c in line.strip().strip("|").split("|")]
        if len(cells) >= 3 and re.fullmatch(r"\d{3}", cells[0]):
            link = re.search(r"\]\(([^)]+\.md)\)", cells[1])
            rows[cells[0]] = (cells[-1], link.group(1) if link else None)
    return rows


NEW_RULES_FROM = 13
NEW_RULES_EXEMPT = {"020"}  # Done before P9 and P10 existed
LENGTH_WARN, LENGTH_FAIL = 4000, 6000
SUMMARY_FAIL = 250  # section 1 fits on one screen (ADR 0006)
CODE_BLOCK = re.compile(r"^```.*?^```[^\n]*\n", re.S | re.M)
# Lines still holding the template's text count as empty.
GLANCE_TEMPLATE = ("the one choice that shaped the design", "the headline measured number",
                   "Filled in when the spec is Done")


def glance(text):
    """(Key decision, Result) from section 1's "At a glance", or None without one."""
    s1 = section(text, 1)
    if "**At a glance**" not in s1:
        return None

    def line(label):
        m = re.search(rf"^- \*\*{label}:\*\*[ \t]*(.*)$", s1, re.M)
        text = m.group(1).strip() if m else ""
        return "" if text.startswith(GLANCE_TEMPLATE) else text

    return line("Key decision"), line("Result")


def contract_words(text):
    """Words in sections 1 to 10, outside fenced code blocks (rule P9)."""
    head = re.split(r"^## 11\.", text, maxsplit=1, flags=re.M)[0]
    return len(CODE_BLOCK.sub("", head).split())


def new_rules(spec, text):
    """Rules P9 and P10, from spec 013 on: (errors, warnings)."""
    number = spec.name[:3]
    if int(number) < NEW_RULES_FROM or number in NEW_RULES_EXEMPT:
        return [], []
    errors, warnings = [], []
    words = contract_words(text)
    if words > LENGTH_FAIL:
        errors.append(f"sections 1 to 10 have {words:,} words outside code blocks; the limit is {LENGTH_FAIL:,} (rule P9)")
    elif words > LENGTH_WARN:
        warnings.append(f"sections 1 to 10 have {words:,} words outside code blocks; aim for {LENGTH_WARN:,} (rule P9)")
    summary = len(CODE_BLOCK.sub("", section(text, 1)).split())
    if summary > SUMMARY_FAIL:
        errors.append(f"section 1 has {summary} words; the one-screen summary is at most {SUMMARY_FAIL} (rule P9)")

    plan = section(text, 8).splitlines()
    rows = [line for line in plan if re.match(r"^\| R\d+ \|", line)]
    if not rows:
        return errors, warnings
    cells = lambda line: [c.strip() for c in line.strip().strip("|").split("|")]
    header = next((cells(line) for line in plan if line.startswith("|") and "fails when" in line.lower()), None)
    if header is None:
        errors.append("the section 8 test plan has no 'Fails when' column (rule P10)")
        return errors, warnings
    col = next(i for i, c in enumerate(header) if c.lower().startswith("fails when"))
    for line in rows:
        row = cells(line)
        if len(row) <= col or not row[col]:
            errors.append(f"{row[0]}'s test plan row doesn't say when its test fails (rule P10)")
    return errors, warnings


NO_BLOCKING = re.compile(r"^\s*No \**\[BLOCKING\]\** questions\.?\s*$", re.I)
PLACEHOLDER_PRS = {"", "-", "(filled in later)"}


def paperwork(spec, text, status, listed):
    """Problems with the spec's status, open questions and Done trail."""
    problems = []
    number = spec.name[:3]
    if number not in listed:
        problems.append("is not listed in BACKLOG.md")
    elif listed[number][0] != status:
        problems.append(f"Status is '{status}' but BACKLOG.md says '{listed[number][0]}'")
    if status in ("Approved", "Implementing", "Done"):
        for n, line in enumerate(text.splitlines(), 1):
            if "[BLOCKING]" in line.upper() and not NO_BLOCKING.match(line):
                problems.append(f"line {n} still has a [BLOCKING] question; answer it before approval")
    if status in ("In review", "Approved", "Implementing", "Done"):
        g = glance(text)
        if g is None:
            problems.append('has no "At a glance" block at the end of section 1')
        else:
            if not g[0]:
                problems.append('"At a glance" has no Key decision')
            if status == "Done" and not g[1]:
                problems.append('is Done but "At a glance" has no Result')
    if status == "Done":
        prs = re.search(r"^\| Implementation PRs \| (.*?) \|\s*$", text, re.M)
        if not prs or prs.group(1).strip().lower() in PLACEHOLDER_PRS:
            problems.append("is Done but its Implementation PRs row is missing or empty")
        outcome = re.search(r"^## 11\. Outcome.*?\n(.*?)(?=^## |\Z)", text, re.S | re.M)
        body = outcome.group(1).strip() if outcome else ""
        if not body or body.startswith("What shipped, measured results, what surprised us"):
            problems.append("is Done but '## 11. Outcome' is missing or still the template text")
    return problems


listed = backlog()
errors = warnings = 0
for name, (_status, link) in sorted(listed.items()):
    if link and not (ROOT / "docs" / "specs" / link).is_file():
        print(f"error: BACKLOG.md: {name} links to {link}, which does not exist")
        errors += 1

for spec in SPECS:
    text = spec.read_text()
    status = re.search(r"^\| Status \| (.+?) \|", text, re.M)
    status = status.group(1).strip() if status else "?"
    for p in paperwork(spec, text, status, listed):
        print(f"error: {spec.name} ({status}): {p}")
        errors += 1
    rule_errors, rule_warnings = new_rules(spec, text)
    for p in rule_errors:
        print(f"error: {spec.name} ({status}): {p}")
    for p in rule_warnings:
        print(f"warning: {spec.name} ({status}): {p}")
    errors += len(rule_errors)
    warnings += len(rule_warnings)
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
