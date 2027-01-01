#!/usr/bin/env python3
"""Decides which CI jobs a change needs (spec 007 R1-R3, section 6.2).

Reads changed file paths (one per line) on stdin and prints GitHub Actions
outputs, one `name=true|false` per line:

  api         api/**, and the two folders of monitoring files in deploy/, whose
              metric names a Go test checks (spec 014 R16)
  web         web/**, api/openapi.yaml, which the web app's API types are
              generated from, and deploy/base/web.yaml, whose health check
              paths a web test reads (spec 014 R11)
  deploy      deploy/**, any Dockerfile, the lockfiles
  everything  CI or shared tooling changed (.github/**, scripts/**, Makefile,
              docker-compose.yml, .editorconfig, .gitignore), or a file
              matched no rule at all, so the filter fails safe
  docs_only   every file is under docs/ or .claude/ (agent skills, which no
              build reads), or is a root-level *.md

`--all` (used on pushes to main and manual runs) sets everything to true.
An empty change list also runs everything: CI can't tell what changed.

Usage in CI:  git diff --no-renames --name-only BASE...HEAD | python3 scripts/ci_changes.py >> "$GITHUB_OUTPUT"
"""
import sys

TOOLING = (".github/", "scripts/")
TOOLING_FILES = {"Makefile", "docker-compose.yml", ".editorconfig", ".gitignore"}
WEB_READS = {"api/openapi.yaml", "deploy/base/web.yaml"}  # test_ci_changes.py fails if one is missing (P15)
LOCKFILES = {"web/package-lock.json", "api/go.sum"}


DOCS = ("docs/", ".claude/")


def is_docs(path):
    return path.startswith(DOCS) or ("/" not in path and path.endswith(".md"))


def classify(paths):
    out = dict.fromkeys(("api", "web", "deploy", "everything", "docs_only"), False)
    paths = [p.strip() for p in paths if p.strip()]
    if not paths:
        out["everything"] = True
    for p in paths:
        name = p.rsplit("/", 1)[-1]
        matched = False
        if p.startswith(("api/", "deploy/base/monitoring/", "deploy/overlays/production/monitoring/")):
            out["api"] = matched = True
        if p.startswith("web/") or p in WEB_READS:
            out["web"] = matched = True
        if p.startswith("deploy/") or name == "Dockerfile" or name.endswith(".Dockerfile") or p in LOCKFILES:
            out["deploy"] = matched = True
        if p.startswith(TOOLING) or p in TOOLING_FILES:
            out["everything"] = matched = True
        if is_docs(p):
            matched = True
        if not matched:
            out["everything"] = True
    out["docs_only"] = bool(paths) and all(is_docs(p) for p in paths)
    if out["everything"]:
        out.update(api=True, web=True, deploy=True, docs_only=False)
    return out


def main(argv):
    if "--all" in argv:
        out = dict(api=True, web=True, deploy=True, everything=True, docs_only=False)
    else:
        out = classify(sys.stdin.read().splitlines())
    for k, v in out.items():
        print(f"{k}={'true' if v else 'false'}")


if __name__ == "__main__":
    main(sys.argv[1:])
