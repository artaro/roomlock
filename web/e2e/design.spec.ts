import { expect, test } from "@playwright/test";

import { axeViolations, THEMES, WIDTHS } from "./helpers";

const SECTIONS = [
  "tokens",
  "type",
  "button",
  "badge",
  "input",
  "checkbox",
  "toggle-chip",
  "select",
  "popover",
  "calendar",
  "card",
  "skeleton",
  "alert",
  "sheet",
  "date-range-picker",
  "guests-stepper",
  "price-range-input",
  "search-form",
  "search-summary",
  "filters-panel",
  "hotel-card",
  "hotel-photo",
  "room-type-row",
  "price-rating",
  "states",
];

test("005 R4: design page shows every component section", async ({ page }) => {
  await page.goto("/design");
  for (const id of SECTIONS) {
    const heading = page.locator(`h2#${id}`);
    await expect(heading, `section #${id}`).toBeVisible();
  }
  await page.goto("/design#calendar");
  await expect(page.locator("h2#calendar")).toBeInViewport();
});

test("005 R3: theme follows prefers-color-scheme", async ({ browser }) => {
  const bg: Record<string, string> = {};
  for (const colorScheme of THEMES) {
    const context = await browser.newContext({ colorScheme });
    const page = await context.newPage();
    await page.goto("/design");
    bg[colorScheme] = await page.evaluate(
      () => getComputedStyle(document.body).backgroundColor
    );
    await context.close();
  }
  expect(bg.light).not.toEqual(bg.dark);
  // No script picks the theme: the page has no inline script touching it, and
  // the first paint already has the right background (pure CSS).
  const context = await browser.newContext({
    colorScheme: "dark",
    javaScriptEnabled: false,
  });
  const page = await context.newPage();
  await page.goto("/design");
  expect(
    await page.evaluate(() => getComputedStyle(document.body).backgroundColor)
  ).toEqual(bg.dark);
  await context.close();
});

for (const theme of THEMES) {
  for (const size of WIDTHS) {
    test(`005 R12: no axe violations (/design, ${size.name}, ${theme})`, async ({
      browser,
    }) => {
      const context = await browser.newContext({
        colorScheme: theme,
        viewport: size,
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      await page.goto("/design");
      await page.locator("h2#states").waitFor();
      expect(await axeViolations(page)).toEqual([]);
      await context.close();
    });
  }
}

test("005 R15: no request leaves the origin", async ({ page, baseURL }) => {
  const foreign: string[] = [];
  page.on("request", (r) => {
    const url = new URL(r.url());
    if (
      (url.protocol === "http:" || url.protocol === "https:") &&
      url.origin !== new URL(baseURL!).origin
    )
      foreign.push(r.url());
  });
  await page.goto("/design", { waitUntil: "networkidle" });
  await page.getByRole("button", { name: "Open popover" }).click();
  expect(foreign).toEqual([]);
  // The baht sign comes from the bundled Noto Sans Thai, not a system font:
  // the page shows "฿", so the browser must have loaded a face of that family.
  // (document.fonts.check() would also pass with no such face at all.)
  const loaded = await page.evaluate(async () => {
    await document.fonts.ready;
    return [...document.fonts]
      .filter((f) => f.status === "loaded")
      .map((f) => f.family.replace(/"/g, ""));
  });
  expect(loaded).toContain("Noto Sans Thai Variable");
});
