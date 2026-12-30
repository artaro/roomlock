import { expect, test, vi } from "vitest";

import { averageTHB, formatTHB } from "@/lib/money";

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

test("016 R3: average per night", () => {
  for (const [total, nights, want] of [
    ["6336.00", 2, "฿3,168"], // exact
    ["12500.00", 3, "฿4,167"], // 4,166.67
    ["10000.00", 3, "฿3,333"], // 3,333.33
    ["5.00", 2, "฿3"], // a half goes up
    ["4.99", 2, "฿2"], // 2.495: just under it
    ["5.01", 2, "฿3"],
    ["1000.99", 7, "฿143"], // 142.9986
    ["999.99", 2, "฿500"], // 499.995
    ["45.00", 30, "฿2"], // 1.5
    ["44.99", 30, "฿1"],
    ["0.00", 2, "฿0"],
    // Floating point can't hold these: Number() makes the first one a half.
    ["99999999999999.98", 2, "฿50,000,000,000,000"],
    ["90071992547409930.98", 2, "฿45,035,996,273,704,965"],
    ["90071992547409931.00", 2, "฿45,035,996,273,704,966"],
  ] as const)
    expect(averageTHB(total, nights), `${total} / ${nights}`).toBe(want);
  // The same rounding for every stay, checked with whole numbers only.
  for (let nights = 2; nights <= 30; nights++)
    for (let satang = 100_000; satang < 100_000 + 200 * nights; satang += 7) {
      const total = `${Math.floor(satang / 100)}.${String(satang % 100).padStart(2, "0")}`;
      const baht = Number(averageTHB(total, nights).replace(/[฿,]/g, ""));
      const gap = 2 * (satang - baht * 100 * nights);
      expect(gap >= -100 * nights && gap < 100 * nights, total).toBe(true);
    }
});
