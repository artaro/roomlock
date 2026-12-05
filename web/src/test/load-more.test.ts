import { describe, expect, test, vi } from "vitest";

const searchHotels = vi.fn(async () => ({ kind: "error" as const }));
vi.mock("@/lib/api/hotels", () => ({ searchHotels }));
const { loadMore } = await import("@/app/search/actions");

describe("Load more's Server Action", () => {
  test("006 R14: loadMore forwards only search parameters", async () => {
    // A Server Action is a public endpoint: whatever the client sends, only R4's keys pass.
    const sent = {
      city: "Bangkok",
      checkIn: "2027-01-15",
      checkOut: "2027-01-17",
      guests: "2",
      stars: ["4", "5"],
      sort: "price_asc",
      limit: "50",
      minRating: "9",
      cursor: "evil",
    };
    await loadMore(sent as never, "p2");
    expect(searchHotels).toHaveBeenCalledWith({
      city: "Bangkok",
      checkIn: "2027-01-15",
      checkOut: "2027-01-17",
      guests: "2",
      minPrice: undefined,
      maxPrice: undefined,
      stars: ["4", "5"],
      sort: "price_asc",
      cursor: "p2",
    });
    // Wrong types are dropped, not forwarded.
    searchHotels.mockClear();
    await loadMore(
      { city: { $ne: 1 }, stars: [4, 5], guests: 2 } as never,
      "p2"
    );
    expect(searchHotels).toHaveBeenCalledWith(
      expect.objectContaining({
        city: undefined,
        stars: undefined,
        guests: undefined,
        cursor: "p2",
      })
    );
    // A bad cursor never reaches the API.
    searchHotels.mockClear();
    for (const bad of ["", "x".repeat(257), 42 as unknown as string])
      expect(await loadMore(sent as never, bad)).toEqual({ kind: "error" });
    expect(searchHotels).not.toHaveBeenCalled();
    expect((await loadMore(sent as never, "x".repeat(256))).kind).toBe("error"); // 256 is allowed through (the fake returns error)
    expect(searchHotels).toHaveBeenCalledTimes(1);
  });
});
