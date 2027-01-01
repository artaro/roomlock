#!/usr/bin/env python3
"""Self-test for check_first_load_js.py (spec 005 R16)."""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from check_first_load_js import check, first_load_kb  # noqa: E402

LOG = """
Route (app)                                 Size  First Load JS
┌ ○ /                                    4.71 kB         107 kB
├ ƒ /admin/experiments                   3.21 kB         123 kB
├ ƒ /admin/experiments/[key]             1.42 kB         118 kB
├ ƒ /checkout/[holdId]                   3.81 kB         122 kB
├ ○ /design                              22.9 kB         179 kB
├ ƒ /design/mockups/hotel                 2.7 kB         142 kB
├ ƒ /design/mockups/search                 422 B         157 kB
├ ƒ /hotels/[id]                         4.85 kB         148 kB
├ ƒ /login                               2.74 kB         121 kB
├ ƒ /privacy                             1.4 kB         120 kB
├ ƒ /search                              4.12 kB         167 kB
├ ƒ /signup                              2.74 kB         121 kB
├ ƒ /trips                               1.89 kB         119 kB
└ ƒ /trips/[id]                          1.56 kB         120 kB
"""

assert first_load_kb(LOG, "/design/mockups/search") == 157.0
assert first_load_kb(LOG, "/design/mockups/hotel") == 142.0
assert first_load_kb(LOG, "/") == 107.0  # not confused with /design
assert first_load_kb(LOG, "/hotels/[id]") == 148.0  # brackets matched literally
assert first_load_kb(LOG, "/signup") == 121.0  # spec 011 R22
assert first_load_kb(LOG, "/checkout/[holdId]") == 122.0
assert first_load_kb(LOG, "/trips/[id]") == 120.0
assert first_load_kb(LOG, "/trips") == 119.0  # not confused with /trips/[id]
assert first_load_kb(LOG, "/admin/experiments") == 123.0  # spec 016 R18
assert first_load_kb(LOG, "/admin/experiments/[key]") == 118.0
assert first_load_kb(LOG, "/privacy") == 120.0  # spec 017 R25
assert check(LOG) == []

over = LOG.replace("157 kB", "170.1 kB")
assert check(over) == ["/design/mockups/search: First Load JS 170.1 kB is over 170 kB"], check(over)

mb = LOG.replace("142 kB", "1.2 MB")
assert "over" in check(mb)[0]
assert first_load_kb(LOG.replace("142 kB", "900 B"), "/design/mockups/hotel") == 0.9

missing = LOG.replace("/design/mockups/hotel ", "/design/mockups/hotels")
assert check(missing) == ["/design/mockups/hotel: no First Load JS found in the build output"], check(missing)
assert len(check("Route (app)  Size\n")) == 13  # Next 16: no column at all, one error per page

print("check_first_load_js self-test passed")
