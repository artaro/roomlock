import { describe, expect, test } from "vitest";

import {
  addDays,
  dayLabel,
  earliestCheckIn,
  isAllowedStay,
  isDayDisabled,
  nightsBetween,
  pickDay,
  rangeLabel,
} from "@/lib/dates";

const d = (y: number, m: number, day: number) => new Date(y, m - 1, day);
const iso = (x: Date) =>
  `${x.getFullYear()}-${String(x.getMonth() + 1).padStart(2, "0")}-${String(x.getDate()).padStart(2, "0")}`;

describe("DateRangePicker rules", () => {
  test("005 R5: earliest check-in is the later of local and UTC today", () => {
    // Los Angeles, 20:00 on 1 Jan = 04:00 UTC on 2 Jan: the API already says 2 Jan.
    expect(
      iso(
        earliestCheckIn(new Date("2027-01-02T04:00:00Z"), "America/Los_Angeles")
      )
    ).toBe("2027-01-02");
    // Bangkok, 01:00 on 2 Jan = 18:00 UTC on 1 Jan: local is later.
    expect(
      iso(earliestCheckIn(new Date("2027-01-01T18:00:00Z"), "Asia/Bangkok"))
    ).toBe("2027-01-02");
    // Los Angeles, 20:00 on 31 Jan: every January day is disabled, so the picker opens on February.
    const feb = earliestCheckIn(
      new Date("2027-02-01T04:00:00Z"),
      "America/Los_Angeles"
    );
    expect(iso(feb)).toBe("2027-02-01");
    expect(isDayDisabled(d(2027, 1, 31), undefined, feb)).toBe(true);
    expect(isDayDisabled(d(2027, 2, 1), undefined, feb)).toBe(false);
    // Same day everywhere at midday UTC.
    expect(iso(earliestCheckIn(new Date("2027-06-15T12:00:00Z"), "UTC"))).toBe(
      "2027-06-15"
    );
    // No upper limit on how far ahead a stay starts (R5e).
    expect(isDayDisabled(d(2030, 12, 31), undefined, feb)).toBe(false);
  });

  test("005 R5: stays are limited to 1 to 30 nights", () => {
    const earliest = d(2027, 1, 5);
    const checkIn = d(2027, 1, 15);
    const picking = { from: checkIn };
    expect(isDayDisabled(checkIn, picking, earliest)).toBe(true); // 0 nights
    expect(isDayDisabled(d(2027, 1, 16), picking, earliest)).toBe(false); // 1 night
    expect(isDayDisabled(addDays(checkIn, 30), picking, earliest)).toBe(false); // 30 nights
    expect(isDayDisabled(addDays(checkIn, 31), picking, earliest)).toBe(true); // 31 nights
    expect(isDayDisabled(d(2027, 1, 4), picking, earliest)).toBe(true); // before the earliest check-in
    // A day before the check-in stays enabled and starts a new range (R5c).
    expect(isDayDisabled(d(2027, 1, 10), picking, earliest)).toBe(false);
    expect(pickDay(picking, d(2027, 1, 10))).toEqual({
      from: d(2027, 1, 10),
      to: undefined,
    });
    expect(pickDay(picking, d(2027, 1, 17))).toEqual({
      from: checkIn,
      to: d(2027, 1, 17),
    });
    // A full range: the next click starts again.
    expect(
      pickDay({ from: checkIn, to: d(2027, 1, 17) }, d(2027, 1, 20))
    ).toEqual({ from: d(2027, 1, 20), to: undefined });
    expect(pickDay(undefined, checkIn)).toEqual({
      from: checkIn,
      to: undefined,
    });

    expect(isAllowedStay(checkIn, addDays(checkIn, 30), earliest)).toBe(true);
    expect(isAllowedStay(checkIn, addDays(checkIn, 31), earliest)).toBe(false);
    expect(isAllowedStay(checkIn, checkIn, earliest)).toBe(false);
    expect(isAllowedStay(d(2027, 1, 4), d(2027, 1, 6), earliest)).toBe(false);
    // Across a year, in calendar days.
    expect(nightsBetween(d(2026, 12, 20), d(2027, 1, 9))).toBe(20);
  });

  test("005 R5: trigger shows the range and night count", () => {
    expect(rangeLabel()).toBe("Add dates");
    expect(rangeLabel(d(2027, 1, 15))).toBe("Fri 15 Jan – Add check-out");
    expect(rangeLabel(d(2027, 1, 15), d(2027, 1, 17))).toBe(
      "Fri 15 Jan – Sun 17 Jan · 2 nights"
    );
    expect(rangeLabel(d(2027, 1, 15), d(2027, 1, 16))).toBe(
      "Fri 15 Jan – Sat 16 Jan · 1 night"
    );
  });

  test("005 R5: day buttons are named starting with the day number", () => {
    expect(dayLabel(d(2027, 1, 15), false)).toBe("15 January 2027, Friday");
    expect(dayLabel(d(2027, 1, 15), true)).toBe(
      "15 January 2027, Friday, selected"
    );
    expect(dayLabel(d(2027, 2, 1), false)).toMatch(/^1 /);
  });
});
