import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";

import { HotelCard } from "@/components/roomlock/hotel-card";
import { HotelOverview, RoomList } from "@/components/roomlock/hotel-overview";
import { Rating } from "@/components/roomlock/rating";
import { ResultsList } from "@/components/roomlock/results-list";
import { RoomTypeRow } from "@/components/roomlock/room-type-row";
import { hotelAvailable, hotelNoFit } from "@/fixtures/hotel";
import { searchLastPage, searchResults } from "@/fixtures/search";
import type { RoomType } from "@/fixtures/types";

afterEach(cleanup);

const room = (availability: RoomType["availability"]): RoomType => ({
  id: 1,
  name: "Garden Double",
  capacity: 2,
  basePrice: "3168.00",
  photo: null,
  freeCancellation: false,
  breakfastIncluded: false,
  availability,
});

describe("display rules", () => {
  test("005 R9: null, zero and boundary data display rules", () => {
    // Rating: null is "New", 0 is a score, always one decimal.
    const { container: r1 } = render(<Rating value={null} />);
    expect(r1.textContent).toBe("New");
    cleanup();
    const { container: r2 } = render(<Rating value={0} />);
    expect(r2.textContent).toContain("0.0");
    expect(r2.textContent).not.toContain("New");
    cleanup();
    expect(render(<Rating value={10} />).container.textContent).toContain(
      "10.0"
    );
    cleanup();
    expect(render(<Rating value={8.6} />).container.textContent).toContain(
      "8.6"
    );
    cleanup();

    // Coordinates: null hides the map link, 0 shows it.
    const h = hotelAvailable.data;
    render(<HotelOverview hotel={{ ...h, lat: 0, lng: 0 }} />);
    expect(screen.getByRole("link", { name: "View on map" })).not.toBeNull();
    cleanup();
    render(<HotelOverview hotel={{ ...h, lat: null }} />);
    expect(screen.queryByRole("link", { name: "View on map" })).toBeNull();
    cleanup();
    render(<HotelOverview hotel={{ ...h, lng: null }} />);
    expect(screen.queryByRole("link", { name: "View on map" })).toBeNull();
    cleanup();

    // Description: "" hides the block.
    const { container: d1 } = render(<HotelOverview hotel={hotelNoFit.data} />);
    expect(d1.querySelector("p")).toBeNull();
    expect(d1.textContent).toContain("New");
    cleanup();
    const { container: d2 } = render(<HotelOverview hotel={h} />);
    expect(d2.querySelector("p")?.textContent).toBe(h.description);
    cleanup();

    // Availability: null, sold out, few left, plenty left.
    expect(
      render(<RoomTypeRow room={room(null)} nights={null} />).container
        .textContent
    ).toContain("Add dates to see prices");
    expect(screen.queryByText(/฿/)).toBeNull();
    cleanup();
    const sold = render(
      <RoomTypeRow
        room={room({ available: false, roomsLeft: 0, totalPrice: null })}
        nights={2}
      />
    ).container;
    expect(sold.textContent).toContain("Sold out for these dates");
    expect(screen.queryByRole("button", { name: /Reserve/ })).toBeNull();
    cleanup();
    for (const [left, shown] of [
      [1, true],
      [3, true],
      [4, false],
      [6, false],
    ] as const) {
      const c = render(
        <RoomTypeRow
          room={room({
            available: true,
            roomsLeft: left,
            totalPrice: "6336.00",
          })}
          nights={2}
        />
      ).container;
      expect(
        c.textContent?.includes(`Only ${left} left`),
        `roomsLeft ${left}`
      ).toBe(shown);
      expect(c.textContent).toContain("฿6,336");
      expect(c.textContent).toContain("total, 2 nights");
      cleanup();
    }
    expect(
      render(
        <RoomTypeRow
          room={room({ available: true, roomsLeft: 5, totalPrice: "3168.00" })}
          nights={1}
        />
      ).container.textContent
    ).toContain("total, 1 night");
    cleanup();

    // roomTypes: [] names the guests.
    expect(
      render(<RoomList rooms={[]} nights={2} guests={6} />).container
        .textContent
    ).toBe("No rooms fit 6 guests. Try fewer guests.");
    cleanup();
    expect(
      render(<RoomList rooms={[]} nights={2} guests={1} />).container
        .textContent
    ).toBe("No rooms fit 1 guest. Try fewer guests.");
    cleanup();

    // HotelCard nights, and Load more only with a next page.
    expect(
      render(<HotelCard hotel={searchResults.data[0]} nights={1} />).container
        .textContent
    ).toContain("total, 1 night");
    cleanup();
    render(<ResultsList response={searchResults} />);
    expect(screen.getByRole("button", { name: "Load more" })).not.toBeNull();
    cleanup();
    render(<ResultsList response={searchLastPage} />);
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull();
    // The 80-character name keeps its full text in title.
    const long = searchResults.data[2];
    expect(long.name).toHaveLength(80);
    expect(screen.getByTitle(long.name)).toBeTruthy();
  });
});
