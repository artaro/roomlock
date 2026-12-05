import { expect, test, vi } from "vitest";

import { formatTHB } from "@/lib/money";

test("005 R11: formats THB without floating point", () => {
  expect(formatTHB("6336.00")).toBe("฿6,336");
  expect(formatTHB("6336.50")).toBe("฿6,336.50");
  expect(formatTHB("0.00")).toBe("฿0");
  expect(formatTHB("1234567890.99")).toBe("฿1,234,567,890.99");
  expect(formatTHB("9999999999.99")).toBe("฿9,999,999,999.99"); // no Number(): every digit kept
  expect(formatTHB("999.00")).toBe("฿999");
  const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
  for (const bad of ["6336", "6336.5", "abc", "", "-1.00", "1,000.00", "NaN"]) {
    expect(formatTHB(bad)).toBe("—");
  }
  expect(warn).toHaveBeenCalledTimes(7);
  warn.mockRestore();
});
