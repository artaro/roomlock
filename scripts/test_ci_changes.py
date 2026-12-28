#!/usr/bin/env python3
"""Self-test for ci_changes.py (spec 007 R1, R3)."""
import pathlib
import re
import subprocess
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from ci_changes import classify  # noqa: E402

SCRIPT = pathlib.Path(__file__).resolve().parent / "ci_changes.py"
failures = 0


def expect(paths, **want):
    global failures
    got = classify(paths)
    for k, v in want.items():
        if got[k] != v:
            failures += 1
            print(f"FAIL {paths}: {k}={got[k]}, want {v}")


# R1: docs-only changes
expect(["docs/specs/007-staging-deployment.md"], docs_only=True, api=False, web=False, everything=False)
expect(["README.md", "CONTRIBUTING.md", "docs/review-log.md"], docs_only=True, everything=False)
# Agent skills build nothing (2026-12-11)
expect([".claude/skills/caveman/SKILL.md", ".claude/skills/caveman/NOTICE", "CLAUDE.md"], docs_only=True, everything=False, api=False, web=False, deploy=False)
expect([".claude/skills/caveman/SKILL.md", "web/src/a.ts"], docs_only=False, web=True)
# Only the root .claude/ folder counts, not one nested in an app
expect(["web/.claude/x.md"], docs_only=False, web=True)
# The retired .agents/ folder is no longer docs-only (2026-12-19, ADR 0005)
expect([".agents/agents/roomlock-reviewer.md"], docs_only=False, everything=True)
# A .md inside api/ or web/ is that app's change, not docs-only
expect(["web/README.md"], docs_only=False, web=True, api=False)
expect(["api/internal/hotel/doc.md"], docs_only=False, api=True, web=False)
# Single areas
expect(["web/src/app/page.tsx"], web=True, api=False, deploy=False, everything=False)
expect(["api/cmd/api/main.go"], api=True, web=False, deploy=False)
expect(["api/openapi.yaml"], api=True, web=True, deploy=False, everything=False)  # the web job checks the generated types
expect(["deploy/base/web.yaml"], web=True, deploy=True, api=False, everything=False)  # spec 014 R11 reads it
expect(["api/go.sum"], api=True, deploy=True)
expect(["web/package-lock.json"], web=True, deploy=True)
expect(["web/Dockerfile"], web=True, deploy=True)
expect(["api/migrations.Dockerfile"], api=True, deploy=True)
expect(["deploy/base/api.yaml"], deploy=True, api=False, web=False, everything=False)
expect(["deploy/base/monitoring/dashboards/overview.json"], deploy=True, api=True, web=False, everything=False)  # spec 014 R16
# Tooling and unknown paths run everything
for p in (".github/workflows/ci.yml", "scripts/check_spec_tests.py", "Makefile", "docker-compose.yml", ".gitignore"):
    expect([p], everything=True, api=True, web=True, deploy=True, docs_only=False)
expect(["newtool/thing.txt"], everything=True, docs_only=False)
expect(["LICENSE"], everything=True)
# Mixed docs and code is not docs-only
expect(["docs/x.md", "web/src/a.ts"], docs_only=False, web=True)
# Nothing known changed: run everything
expect([], everything=True, docs_only=False)
expect(["", "  "], everything=True)

# P15: a file of another area that web/ or api/ reads by a relative path, such
# as "../deploy/base/web.yaml", must run that app's jobs when it changes.
ROOT = SCRIPT.parent.parent
OUTSIDE = re.compile(r"""(?:\.\./)+((?:api|web|deploy|docs)/[^\s"'`)]*)""")
for app, found_at_least in (("web", 2), ("api", 1)):
    reads = set()
    for f in (ROOT / app).rglob("*"):
        if f.suffix in (".ts", ".tsx", ".mjs", ".js", ".go") or f.name == "package.json":
            if not {"node_modules", ".next"} & set(f.parts):
                reads |= {p for p in OUTSIDE.findall(f.read_text()) if not p.startswith(app + "/") and (ROOT / p).exists()}  # not an import of the app's own api/ folder
    for p in reads:
        expect([p], **{app: True})
    if len(reads) < found_at_least:
        failures += 1
        print(f"FAIL {app}/ reads {sorted(reads)}: the search for outside files found fewer than {found_at_least}")

# R3: --all on main
out = subprocess.run([sys.executable, str(SCRIPT), "--all"], capture_output=True, text=True, input="docs/x.md\n").stdout
if "everything=true" not in out or "docs_only=false" not in out:
    failures += 1
    print(f"FAIL --all printed {out!r}")

print("ci_changes self-test:", "ok" if not failures else f"{failures} failure(s)")
sys.exit(1 if failures else 0)
