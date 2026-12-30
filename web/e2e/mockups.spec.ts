import { expect } from "@playwright/test";

import {
  axeViolations,
  gotoReady,
  MOCKUPS,
  mockupUrl,
  test,
  THEMES,
  WIDTHS,
} from "./helpers";

const ALL = Object.entries(MOCKUPS).flatMap(([page, states]) =>
  states.map((state) => ({ page: page as keyof typeof MOCKUPS, state }))
);

test("005 R8: every mockup state renders with status 200", async ({ page }) => {
  expect(ALL).toHaveLength(11);
  for (const { page: p, state } of ALL) {
    const res = await page.goto(mockupUrl(p, state));
    expect(res?.status(), `${p} ${state}`).toBe(200);
    await expect(page.locator("main"), `${p} ${state}`).toHaveAttribute(
      "data-state",
      state
    );
    await expect(page.locator('meta[name="robots"]')).toHaveAttribute(
      "content",
      /noindex/
    );
  }
  // Spot checks that each state shows what it is for.
  await page.goto(mockupUrl("search", "results"));
  await expect(page.getByRole("button", { name: "Load more" })).toBeVisible();
  await page.goto(mockupUrl("search", "last-page"));
  await expect(
    page.getByRole("heading", { name: "4 stays in Bangkok" })
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
  await page.goto(mockupUrl("search", "empty"));
  await expect(page.getByText("No hotels match")).toBeVisible();
  await page.goto(mockupUrl("search", "error"));
  await expect(page.getByRole("button", { name: "Try again" })).toBeVisible();
  await page.goto(mockupUrl("hotel", "no-dates"));
  await expect(page.getByText("Add dates to see prices").first()).toBeVisible();
  await page.goto(mockupUrl("hotel", "no-fit"));
  await expect(
    page.getByText("No rooms fit 6 guests. Try fewer guests.")
  ).toBeVisible();
  await page.goto(mockupUrl("hotel", "not-found"));
  await expect(page.getByText("Hotel not found").first()).toBeVisible();
});

test("005 R8: unknown, empty, wrong-case and repeated state values", async ({
  page,
}) => {
  const cases: [string, string][] = [
    ["/design/mockups/search", "results"],
    ["/design/mockups/search?state=", "results"],
    ["/design/mockups/search?state=nope", "results"],
    ["/design/mockups/search?state=Empty", "results"],
    ["/design/mockups/search?state=%20empty", "results"],
    ["/design/mockups/search?state=empty&state=error", "empty"],
    ["/design/mockups/search?state=bogus&state=empty", "results"],
    ["/design/mockups/hotel?state=NOT-FOUND", "available"],
    ["/design/mockups/hotel?state=" + "x".repeat(500), "available"],
    ["/design/mockups/hotel?state=not-found&state=available", "not-found"],
  ];
  for (const [url, state] of cases) {
    const res = await page.goto(url);
    expect(res?.status(), url).toBe(200);
    await expect(page.locator("main"), url).toHaveAttribute(
      "data-state",
      state
    );
  }
});

for (const theme of THEMES) {
  for (const size of WIDTHS) {
    for (const { page: p, state } of ALL) {
      test(`005 R12: no axe violations (${p} ${state}, ${size.name}, ${theme})`, async ({
        browser,
      }) => {
        const context = await browser.newContext({
          colorScheme: theme,
          viewport: size,
          reducedMotion: "reduce",
          deviceScaleFactor: 2,
        });
        const page = await context.newPage();
        await gotoReady(page, mockupUrl(p, state));
        expect(await axeViolations(page)).toEqual([]);
        // Review artifact for Art (CI uploads e2e/screenshots/); not compared.
        await page.screenshot({
          path: `e2e/screenshots/${p}-${state}-${size.width}-${theme}.png`,
          fullPage: true,
        });
        await context.close();
      });
    }
  }
}

test("005 R14: no horizontal scroll and targets at least 24px at 375px", async ({
  browser,
}) => {
  const context = await browser.newContext({
    viewport: { width: 375, height: 812 },
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  for (const { page: p, state } of ALL) {
    await gotoReady(page, mockupUrl(p, state));
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
      `${p} ${state} scrollWidth`
    ).toBeLessThanOrEqual(375);
    const small = await page.evaluate(() => {
      const sel =
        'a[href], button, input, select, textarea, [role="button"], [tabindex]:not([tabindex="-1"])';
      return [...document.querySelectorAll<HTMLElement>(sel)]
        .filter((el) => {
          const r = el.getBoundingClientRect();
          const style = getComputedStyle(el);
          // Skip hidden ones, and links inside a sentence (WCAG 2.5.8's inline exception).
          if (r.width === 0 || r.height === 0 || style.visibility === "hidden")
            return false;
          if (el.tagName === "A" && el.parentElement?.tagName === "P")
            return false;
          if (el.closest('[aria-hidden="true"]')) return false; // e.g. Radix Select's hidden native select
          return r.width < 24 || r.height < 24;
        })
        .map(
          (el) =>
            `${el.tagName.toLowerCase()} "${(el.getAttribute("aria-label") ?? el.textContent ?? "").trim().slice(0, 40)}" ${Math.round(el.getBoundingClientRect().width)}x${Math.round(el.getBoundingClientRect().height)}`
        );
    });
    expect(small, `${p} ${state}`).toEqual([]);
  }
  await context.close();
});

test("005 R15: no request leaves the origin (mockups)", async ({
  page,
  baseURL,
}) => {
  const foreign: string[] = [];
  page.on("request", (r) => {
    const url = new URL(r.url());
    if (
      (url.protocol === "http:" || url.protocol === "https:") &&
      url.origin !== new URL(baseURL!).origin
    )
      foreign.push(r.url());
  });
  for (const { page: p, state } of ALL)
    await page.goto(mockupUrl(p, state), { waitUntil: "networkidle" });
  // Opening the picker loads the calendar chunk: still same-origin.
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(mockupUrl("search", "results"), { waitUntil: "networkidle" });
  await page
    .getByRole("button", { name: /15 Jan/ })
    .first()
    .click();
  await expect(page.getByRole("grid")).toBeVisible();
  expect(foreign).toEqual([]);
});
