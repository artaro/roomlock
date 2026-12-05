import { afterEach, describe, expect, test } from "vitest";

import { fromISODate, toISODate, utcDayPlus } from "@/lib/dates";
import {
  guestsOrDefault,
  hotelHref,
  readSearch,
  readStay,
  searchHref,
  type SearchValues,
  searchValues,
  validStars,
} from "@/lib/search-url";

const parse = (href: string) => {
  const q = new URL(href, "http://x").searchParams;
  const out: Record<string, string[]> = {};
  q.forEach((v, k) => (out[k] = [...(out[k] ?? []), v]));
  return out;
};

describe("search URLs", () => {
  test("006 R4: reads search URLs", () => {
    expect(
      readSearch({
        city: ["Bangkok", "Tokyo"],
        checkIn: "2027-01-15",
        checkOut: "2027-01-17",
        guests: "2",
      })
    ).toMatchObject({ city: "Bangkok" });
    expect(
      readSearch({ city: "  bangkok ", stars: "", minPrice: "", sort: "" })
    ).toEqual({
      city: "bangkok",
      checkIn: undefined,
      checkOut: undefined,
      guests: undefined,
      minPrice: undefined,
      maxPrice: undefined,
      stars: undefined,
      sort: undefined,
    });
    expect(readSearch({ city: "   " }).city).toBeUndefined();
    // Values are kept as given, for the API to judge.
    expect(
      readSearch({
        stars: "4,x,9",
        guests: "abc",
        minPrice: "1,500",
        sort: "cheapest",
      })
    ).toMatchObject({
      stars: ["4", "x", "9"],
      guests: "abc",
      minPrice: "1,500",
      sort: "cheapest",
    });
    // Unknown parameters are dropped.
    expect(
      Object.keys(
        readSearch({ city: "B", cursor: "c", limit: "50", minRating: "8" })
      ).sort()
    ).toEqual([
      "checkIn",
      "checkOut",
      "city",
      "guests",
      "maxPrice",
      "minPrice",
      "sort",
      "stars",
    ]);
    expect(
      readStay({
        checkIn: ["2027-01-15", "2027-02-01"],
        checkOut: "",
        guests: "3",
        city: "x",
      })
    ).toEqual({ checkIn: "2027-01-15", checkOut: undefined, guests: "3" });
  });

  test("006 R4: writes canonical search URLs", () => {
    const v: SearchValues = {
      city: " Chiang Mai ",
      checkIn: "2027-01-15",
      checkOut: "2027-01-17",
      guests: 2,
      minPrice: " 1500 ",
      maxPrice: "",
      stars: [5, 4, 5],
      sort: "rating",
    };
    const href = searchHref(v);
    expect(href).toBe(
      "/search?city=Chiang+Mai&checkIn=2027-01-15&checkOut=2027-01-17&guests=2&minPrice=1500&stars=4,5"
    );
    expect(searchHref({ city: "Bangkok", guests: 1, sort: "price_desc" })).toBe(
      "/search?city=Bangkok&guests=1&sort=price_desc"
    );
    // Round trip: reading what was written gives the same values back.
    const cases: SearchValues[] = [
      {
        city: "Bangkok",
        checkIn: "2027-01-15",
        checkOut: "2027-01-17",
        guests: 10,
        minPrice: "0",
        maxPrice: "9999999999.99",
        stars: [1, 2, 3, 4, 5],
        sort: "price_asc",
      },
      {
        city: "Bangkok",
        checkIn: "2027-01-15",
        checkOut: "2027-01-17",
        guests: 1,
      },
      {
        city: "Kuala Lumpur & Co",
        checkIn: "2027-12-31",
        checkOut: "2028-01-01",
        guests: 3,
        stars: [3],
      },
    ];
    for (const c of cases) {
      const back = searchValues(
        readSearch(
          Object.fromEntries(
            Object.entries(parse(searchHref(c))).map(([k, vs]) => [k, vs])
          )
        )
      );
      expect(back).toEqual({
        ...c,
        minPrice: c.minPrice,
        maxPrice: c.maxPrice,
        stars: c.stars,
        sort: c.sort,
      });
    }
    // Hotel links: guests always, dates only as a pair.
    expect(
      hotelHref(7, { checkIn: "2027-01-15", checkOut: "2027-01-17", guests: 2 })
    ).toBe("/hotels/7?checkIn=2027-01-15&checkOut=2027-01-17&guests=2");
    expect(hotelHref(7, { checkIn: "2027-01-15", guests: 1 })).toBe(
      "/hotels/7?guests=1"
    );
  });

  test("006 R7: guests from the URL, 1 when absent or out of range", () => {
    expect(
      [undefined, "0", "11", "abc", "2.5", "-1", "010"].map(guestsOrDefault)
    ).toEqual([1, 1, 1, 1, 1, 1, 1]);
    expect(["1", "2", "10"].map(guestsOrDefault)).toEqual([1, 2, 10]);
    expect(validStars(["9", "4", "x", "4", "1"])).toEqual([1, 4]);
  });
});

describe("dates between the URL and the picker", () => {
  const original = process.env.TZ;
  afterEach(() => {
    process.env.TZ = original;
  });

  test("006 R6: picker days and URL dates agree in Bangkok and Los Angeles", () => {
    for (const tz of [
      "Asia/Bangkok",
      "America/Los_Angeles",
      "Pacific/Kiritimati",
      "Pacific/Pago_Pago",
    ]) {
      process.env.TZ = tz; // Node re-reads TZ when it is assigned
      // The zone really changed (so the test can fail): offsets in January, in minutes.
      expect(new Date(2027, 0, 15).getTimezoneOffset(), tz).toBe(
        {
          "Asia/Bangkok": -420,
          "America/Los_Angeles": 480,
          "Pacific/Kiritimati": -840,
          "Pacific/Pago_Pago": 660,
        }[tz]
      );
      const picked = new Date(2027, 0, 15); // what the picker gives: local midnight
      expect(toISODate(picked), tz).toBe("2027-01-15");
      const read = fromISODate("2027-01-15")!;
      expect([read.getFullYear(), read.getMonth(), read.getDate()], tz).toEqual(
        [2027, 0, 15]
      );
      expect(toISODate(read), tz).toBe("2027-01-15");
      // Late evening local time is still the same calendar day.
      expect(toISODate(new Date(2027, 0, 15, 23, 59)), tz).toBe("2027-01-15");
    }
  });

  test("006 R6: malformed and impossible URL dates leave the picker empty", () => {
    for (const bad of [
      "2027-1-5",
      "2027-02-30",
      "2027-13-01",
      "2027-00-10",
      "27-01-15",
      "2027-01-15T00:00",
      "",
      "abc",
      undefined,
    ]) {
      expect(fromISODate(bad), String(bad)).toBeUndefined();
    }
    expect(toISODate(fromISODate("2028-02-29")!)).toBe("2028-02-29"); // a leap day is real
  });

  test("006 R22: popular city links search 2 nights from today plus 14 in UTC", () => {
    // 23:30 UTC on 31 Dec: today in UTC is still the 31st, whatever the server's zone.
    process.env.TZ = "Asia/Bangkok";
    const now = new Date("2026-12-31T23:30:00Z");
    expect(utcDayPlus(now, 14)).toBe("2027-01-14");
    expect(utcDayPlus(now, 16)).toBe("2027-01-16");
  });
});
