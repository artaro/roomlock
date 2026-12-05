import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";

import { GuestsStepper } from "@/components/roomlock/guests-stepper";
import { GUESTS_MAX, GUESTS_MIN } from "@/lib/limits";

import { loadOpenApi } from "./openapi";

afterEach(cleanup);

type Param = {
  name: string;
  schema: { minimum: number; maximum: number; default: number };
};

test("005 R6: guests limits match the OpenAPI contract", () => {
  const doc = loadOpenApi();
  for (const path of ["/hotels", "/hotels/{id}"]) {
    const guests = (doc.paths[path].get.parameters as Param[]).find(
      (p) => p.name === "guests"
    )!;
    expect(guests, path).toBeDefined();
    expect(guests.schema.minimum, path).toBe(GUESTS_MIN);
    expect(guests.schema.maximum, path).toBe(GUESTS_MAX);
  }
});

test("005 R6: stepper buttons disable at the limits", () => {
  render(<GuestsStepper value={9} />);
  const plus = screen.getByRole("button", { name: "More guests" });
  const minus = screen.getByRole("button", { name: "Fewer guests" });
  expect(plus.getAttribute("aria-disabled")).toBeNull();
  fireEvent.click(plus);
  expect(screen.getByText("10 guests")).toBeTruthy();
  expect(plus.getAttribute("aria-disabled")).toBe("true");
  expect(plus.hasAttribute("disabled")).toBe(false); // stays focusable
  fireEvent.click(plus); // ignored
  expect(screen.getByText("10 guests")).toBeTruthy();
  cleanup();

  render(<GuestsStepper />);
  expect(screen.getByText("1 guest")).toBeTruthy(); // default 1, singular
  const min = screen.getByRole("button", { name: "Fewer guests" });
  expect(min.getAttribute("aria-disabled")).toBe("true");
  fireEvent.click(min);
  expect(screen.getByText("1 guest")).toBeTruthy();
  expect(minus).toBeTruthy();
});
