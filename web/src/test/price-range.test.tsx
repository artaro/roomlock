import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { PriceRangeInput } from "@/components/roomlock/price-range-input";
import {
  FORMAT_ERROR,
  ORDER_ERROR,
  validatePriceRange,
} from "@/lib/price-range";

afterEach(cleanup);

test("005 R7: price range validates like the API", () => {
  const ok = (min: string, max: string) =>
    expect(validatePriceRange(min, max), `${min}|${max}`).toBeNull();
  const bad = (
    min: string,
    max: string,
    field: "min" | "max",
    message: string
  ) =>
    expect(validatePriceRange(min, max), `${min}|${max}`).toEqual({
      field,
      message,
    });

  ok("", ""); // no limit
  ok(" 1500 ", ""); // trimmed
  ok("0", "");
  ok("1500", "1500"); // min = max
  ok("1500.5", "1500.50");
  ok("9999999999", ""); // 10 integer digits
  ok("", "1.99"); // 2 decimals
  ok("9999999998.99", "9999999999.00"); // exact beyond float precision
  bad("99999999999", "", "min", FORMAT_ERROR); // 11 digits
  bad("1.999", "", "min", FORMAT_ERROR); // 3 decimals
  bad("1500.", "", "min", FORMAT_ERROR);
  bad("1,500", "", "min", FORMAT_ERROR);
  bad("-1", "", "min", FORMAT_ERROR);
  bad("x".repeat(50), "", "min", FORMAT_ERROR); // a long paste
  bad("", "abc", "max", FORMAT_ERROR);
  bad("abc", "abc", "min", FORMAT_ERROR); // min first
  bad("6000", "1500", "max", ORDER_ERROR);
  bad("1500.01", "1500", "max", ORDER_ERROR);
  bad("9999999999.00", "9999999998.99", "max", ORDER_ERROR);
});

test("005 R7: validates on blur, not on each keystroke", () => {
  const validity: boolean[] = [];
  render(
    <form data-testid="form" onSubmit={(e) => e.preventDefault()}>
      <PriceRangeInput
        idPrefix="t"
        onValidityChange={(v) => validity.push(v)}
      />
    </form>
  );
  const min = screen.getByLabelText("Min price");
  const max = screen.getByLabelText("Max price");

  fireEvent.change(min, { target: { value: "1500." } }); // on the way to 1500.50
  expect(screen.queryByText(FORMAT_ERROR)).toBeNull();
  expect(min.getAttribute("aria-invalid")).toBeNull();

  fireEvent.blur(min);
  const error = screen.getByText(FORMAT_ERROR);
  expect(min.getAttribute("aria-invalid")).toBe("true");
  expect(min.getAttribute("aria-describedby")).toBe(error.id);
  expect(validity.at(-1)).toBe(false);

  fireEvent.change(min, { target: { value: "1500.50" } });
  fireEvent.change(max, { target: { value: "1000" } });
  expect(screen.queryByText(ORDER_ERROR)).toBeNull(); // still no check while typing

  fireEvent.submit(screen.getByTestId("form")); // submit validates too
  expect(screen.getByText(ORDER_ERROR)).toBeTruthy();
  expect(max.getAttribute("aria-invalid")).toBe("true");
  expect(min.getAttribute("aria-invalid")).toBeNull();
  expect(validity.at(-1)).toBe(false);

  fireEvent.change(max, { target: { value: "2000" } });
  fireEvent.blur(max);
  expect(screen.queryByText(ORDER_ERROR)).toBeNull();
  expect(screen.queryByText(FORMAT_ERROR)).toBeNull();
  expect(max.getAttribute("aria-invalid")).toBeNull();
  expect(validity.at(-1)).toBe(true);
});
