#!/usr/bin/env python3
"""Fail when a mockup page's First Load JS is over budget (spec 005 R16).

Reads the route table that `next build` prints (Next.js 15; Next 16 drops
the column, so upgrading Next must update this check):

    python3 scripts/check_first_load_js.py web/build.log
"""
import re
import sys

LIMIT_KB = 170.0
# 005 R16 (mockups), 006 R26 (the real pages) and 011 R22 (account pages) and
# 016 R18 (admin pages), 017 R25 (/privacy).
PAGES = ["/design/mockups/search", "/design/mockups/hotel", "/", "/search", "/hotels/[id]", "/login", "/signup", "/checkout/[holdId]", "/trips", "/trips/[id]", "/admin/experiments", "/admin/experiments/[key]", "/privacy"]
UNITS = {"B": 1 / 1000, "kB": 1.0, "MB": 1000.0}
SIZE = r"([\d.]+)\s*(B|kB|MB)"


def first_load_kb(log: str, page: str) -> float | None:
    """The second size on the page's row: Size, then First Load JS."""
    row = re.compile(r"^[^\S\n]*[┌├└]\s*[○ƒ●λ]?\s*" + re.escape(page) + r"\s+" + SIZE + r"\s+" + SIZE + r"\s*$", re.M)
    m = row.search(log)
    if not m:
        return None
    return float(m.group(3)) * UNITS[m.group(4)]


def check(log: str) -> list[str]:
    errors = []
    for page in PAGES:
        kb = first_load_kb(log, page)
        if kb is None:
            errors.append(f"{page}: no First Load JS found in the build output")
        elif kb > LIMIT_KB:
            errors.append(f"{page}: First Load JS {kb:g} kB is over {LIMIT_KB:g} kB")
        else:
            print(f"{page}: First Load JS {kb:g} kB (limit {LIMIT_KB:g} kB)")
    return errors


def main() -> int:
    if len(sys.argv) != 2:
        print(__doc__)
        return 2
    with open(sys.argv[1], encoding="utf-8") as f:
        errors = check(f.read())
    for e in errors:
        print(f"::error::{e}")
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
