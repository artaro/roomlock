import { expect } from "@playwright/test";

import { test } from "./helpers";

test("005 R13: sort select works with the keyboard", async ({ page }) => {
  await page.goto("/design#select");
  const trigger = page.locator("#sort");
  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("listbox")).toBeVisible();
  // Radix moves focus to the selected option once the menu is positioned.
  await expect(page.getByRole("option", { name: "Best rated" })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(
    page.getByRole("option", { name: "Price, low to high" })
  ).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("listbox")).toBeHidden();
  await expect(trigger).toHaveText(/Price, low to high/);
  await expect(trigger).toBeFocused();
  await page.keyboard.press("Space");
  await expect(page.getByRole("listbox")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
});

test("005 R13: star chips toggle with the keyboard", async ({ page }) => {
  await page.goto("/design#toggle-chip");
  const chips = page
    .locator("#toggle-chip")
    .locator("xpath=..")
    .getByRole("button");
  const four = chips.filter({ hasText: "4 stars" });
  await four.focus();
  await expect(four).toHaveAttribute("aria-pressed", "false");
  await page.keyboard.press("Space");
  await expect(four).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("Enter");
  await expect(four).toHaveAttribute("aria-pressed", "false");
  // Tab reaches each enabled chip in order; the focus ring is visible.
  await chips.filter({ hasText: "5 stars" }).focus();
  await page.keyboard.press("Tab");
  await expect(four).toBeFocused();
  const ring = await four.evaluate((el) => getComputedStyle(el).boxShadow);
  expect(ring).not.toBe("none");
});

test("005 R14: controls are 44px tall", async ({ page }) => {
  await page.goto("/design");
  const controls = {
    "Button default": page
      .getByRole("button", { name: "Search", exact: true })
      .first(),
    Input: page.locator("#in-default"),
    "Select trigger": page.locator("#sort"),
    "DateRangePicker trigger": page.locator("#drp-0"),
    GuestsStepper: page
      .getByRole("group", { name: "Guests", exact: true })
      .first(),
  };
  for (const [name, el] of Object.entries(controls)) {
    const box = await el.boundingBox();
    expect(box?.height, name).toBeGreaterThanOrEqual(44);
  }
});
