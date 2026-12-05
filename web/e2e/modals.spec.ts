import { expect, type Page, test } from "@playwright/test";

import { axeViolations, gotoReady, mockupUrl, THEMES } from "./helpers";

const DESKTOP = { width: 1280, height: 800 };
const PHONE = { width: 375, height: 812 };

const datesTrigger = (page: Page) =>
  page.getByRole("button", { name: /Fri 15 Jan – Sun 17 Jan/ }).first();

/** Each modal: how to open it, what to wait for, and what axe scans (005 R12). */
const MODALS = [
  {
    name: "date range picker",
    viewport: DESKTOP,
    open: async (page: Page) => {
      await datesTrigger(page).click();
      await expect(page.getByRole("grid")).toBeVisible(); // lazy-loaded (R5g)
    },
  },
  {
    name: "sort select",
    viewport: DESKTOP,
    include: "[role=listbox]", // Radix Select aria-hides the page without making it inert
    open: async (page: Page) => {
      await page.getByRole("combobox", { name: "Sort by" }).click();
      await expect(page.getByRole("listbox")).toBeVisible();
    },
  },
  {
    name: "filters sheet",
    viewport: PHONE,
    open: async (page: Page) => {
      await page.getByRole("button", { name: "Filters" }).click();
      await expect(page.getByRole("dialog", { name: "Filters" })).toBeVisible();
    },
  },
  {
    name: "search sheet",
    viewport: PHONE,
    open: async (page: Page) => {
      await page.getByRole("button", { name: /Edit search/ }).click();
      await expect(
        page.getByRole("dialog", { name: "Edit search" })
      ).toBeVisible();
    },
  },
];

for (const theme of THEMES) {
  for (const m of MODALS) {
    test(`005 R12: no axe violations with a modal open (${m.name}, ${theme})`, async ({
      browser,
    }) => {
      const context = await browser.newContext({
        colorScheme: theme,
        viewport: m.viewport,
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      await gotoReady(page, mockupUrl("search", "results"));
      await m.open(page);
      expect(await axeViolations(page, m.include)).toEqual([]);
      await context.close();
    });
  }
}

test("005 R5: calendar code loads only when the picker opens", async ({
  page,
}) => {
  await page.setViewportSize(DESKTOP);
  const chunks: string[] = [];
  page.on("request", (r) => {
    if (/\/_next\/static\/chunks\/.*\.js/.test(r.url())) chunks.push(r.url());
  });
  await page.goto(mockupUrl("search", "results"), { waitUntil: "networkidle" });
  await expect(page.getByRole("grid")).toHaveCount(0);
  const before = chunks.length;
  await datesTrigger(page).click();
  await expect(page.getByRole("grid")).toBeVisible();
  expect(chunks.length, "a new JS chunk after opening").toBeGreaterThan(before);
});

test("005 R13: date range picker works with the keyboard", async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  await gotoReady(page, mockupUrl("search", "results"));
  const trigger = datesTrigger(page);
  await trigger.focus();
  await page.keyboard.press("Enter");
  // Focus lands on the selected check-in once the calendar loads.
  const focused = page.locator(":focus");
  await expect(focused).toHaveAttribute(
    "aria-label",
    /^15 January 2027, Friday, selected/
  );
  const ring = await focused.evaluate(
    (el) => getComputedStyle(el).boxShadow + getComputedStyle(el).outlineStyle
  );
  expect(ring).not.toBe("nonenone");
  await page.keyboard.press("ArrowRight");
  await expect(focused).toHaveAttribute("aria-label", /^16 January 2027/);
  await page.keyboard.press("PageDown");
  await expect(focused).toHaveAttribute("aria-label", /^16 February 2027/);
  await page.keyboard.press("PageUp");
  await expect(focused).toHaveAttribute("aria-label", /^16 January 2027/);
  // A full range: Enter starts a new one, then Enter again picks the check-out.
  await page.keyboard.press("Enter");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("grid")).toHaveCount(0);
  const newTrigger = page
    .getByRole("button", { name: /Sat 16 Jan – Mon 18 Jan · 2 nights/ })
    .first();
  await expect(newTrigger).toBeFocused();

  // The mockup's fixed stay stays pickable after its dates pass (pinned earliest).
  await page.clock.install({ time: new Date("2027-03-01T12:00:00Z") });
  await gotoReady(page, mockupUrl("search", "results"));
  await datesTrigger(page).focus();
  await page.keyboard.press("Enter");
  await expect(focused).toHaveAttribute(
    "aria-label",
    /^15 January 2027, Friday, selected/
  );
  await page.keyboard.press("Escape");

  // Empty: focus goes to the earliest check-in (the later of local and UTC today).
  await gotoReady(page, mockupUrl("hotel", "no-dates"));
  const empty = page.getByRole("button", { name: "Dates Add dates" });
  await empty.focus();
  await page.keyboard.press("Enter");
  const day = await page.evaluate(() => {
    const now = new Date();
    const local = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    const utc = new Date(
      now.getUTCFullYear(),
      now.getUTCMonth(),
      now.getUTCDate()
    );
    return (local > utc ? local : utc).getDate();
  });
  await expect(focused).toHaveAttribute("aria-label", new RegExp(`^${day} `));
  await page.keyboard.press("Escape");
  await expect(empty).toBeFocused();
});

test("005 R13: guests stepper works with the keyboard and keeps focus at the limit", async ({
  page,
}) => {
  await gotoReady(page, mockupUrl("hotel", "available"));
  const group = page.getByRole("group", { name: "Guests" });
  const minus = group.getByRole("button", { name: "Fewer guests" });
  const plus = group.getByRole("button", { name: "More guests" });
  const live = group.locator("[aria-live=polite]");
  await minus.focus();
  await page.keyboard.press("Tab");
  await expect(plus).toBeFocused();
  for (let i = 2; i < 10; i++)
    await page.keyboard.press(i % 2 ? "Space" : "Enter");
  await expect(live).toHaveText("10 guests");
  await expect(plus).toHaveAttribute("aria-disabled", "true");
  await expect(plus).toBeFocused();
  await page.keyboard.press("Enter"); // ignored at the limit
  await expect(live).toHaveText("10 guests");
  await expect(plus).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(minus).toBeFocused();
  await page.keyboard.press("Space");
  await expect(live).toHaveText("9 guests");
});

test("005 R13: sheets focus their panel, trap focus and restore it", async ({
  page,
}) => {
  await page.setViewportSize(PHONE);
  await gotoReady(page, mockupUrl("search", "results"));
  for (const [triggerName, title] of [
    ["Filters", "Filters"],
    [/Edit search/, "Edit search"],
  ] as const) {
    const trigger = page.getByRole("button", { name: triggerName });
    await trigger.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: title });
    await expect(dialog).toBeVisible();
    await expect(dialog).toBeFocused(); // the panel, not its first field
    for (let i = 0; i < 25; i++) {
      await page.keyboard.press("Tab");
      expect(
        await dialog.evaluate((d) => d.contains(document.activeElement)),
        `${title}: Tab ${i + 1}`
      ).toBe(true);
    }
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
  }
});
