import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import { SearchForm } from "@/components/roomlock/search-form";

afterEach(cleanup);

describe("search form", () => {
  test("006 R7: form checks city then dates and focuses the first error", async () => {
    const user = userEvent.setup();
    const onSearch = vi.fn();
    render(
      <SearchForm
        initial={{ city: "   ", guests: 2 }}
        onSearch={onSearch}
        earliest={new Date(2027, 0, 5)}
      />
    );
    const city = screen.getByLabelText("Where");
    const search = screen.getByRole("button", { name: "Search" });

    // Both missing: the city is checked first, and focused.
    await user.click(search);
    expect(screen.getByText("Enter a city")).toBeTruthy();
    expect(city.getAttribute("aria-invalid")).toBe("true");
    expect(city.getAttribute("aria-describedby")).toBe(
      screen.getByText("Enter a city").id
    );
    expect(document.activeElement).toBe(city);
    expect(screen.queryByText("Add your dates")).toBeNull();

    // City given, dates missing: the dates error, on the picker's trigger.
    await user.type(city, " Bangkok ");
    await user.click(search);
    expect(screen.queryByText("Enter a city")).toBeNull();
    const datesError = screen.getByText("Add your dates");
    const trigger = document.getElementById(
      datesError.id.replace(/-error$/, "")
    )!;
    expect(trigger.getAttribute("aria-invalid")).toBe("true");
    expect(trigger.getAttribute("aria-describedby")).toBe(datesError.id);
    expect(document.activeElement).toBe(trigger);
    expect(onSearch).not.toHaveBeenCalled();
    expect(city.getAttribute("maxLength")).toBe("100");
  });

  test("006 R7: a valid search sends trimmed values and YYYY-MM-DD dates", async () => {
    const user = userEvent.setup();
    const onSearch = vi.fn();
    render(
      <SearchForm
        initial={{
          city: "  Chiang Mai ",
          checkIn: "2027-01-15",
          checkOut: "2027-01-17",
          guests: 3,
        }}
        onSearch={onSearch}
      />
    );
    await user.click(screen.getByRole("button", { name: "Search" }));
    expect(onSearch).toHaveBeenCalledWith({
      city: "Chiang Mai",
      checkIn: "2027-01-15",
      checkOut: "2027-01-17",
      guests: 3,
    });
  });
});
