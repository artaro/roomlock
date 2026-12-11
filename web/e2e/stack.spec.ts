import { expect, type Locator, type Page, test } from "@playwright/test";

import { utcDay } from "./helpers";

// Spec 006 R27: the pages against the real Go API on the R27 seed
// (-hotels-per-city 50 -days 30). Run with playwright.stack.config.ts.
const go = (page: Page, url: string) =>
  page.goto(url, { waitUntil: "networkidle" });
const results = (page: Page) =>
  page
    .locator("main ul > li")
    .filter({ has: page.getByRole("link", { name: /^See rooms at / }) });
/** "฿6,336.50" → 6336.5 */
const baht = (s: string) => Number(s.replace(/[^\d.]/g, ""));
const prices = (scope: Locator) => scope.getByText(/^฿[\d,]+(\.\d+)?$/);

test("006 R27: popular cities have hotels", async ({ page }) => {
  await go(page, "/");
  const links = page
    .getByRole("navigation", { name: "Popular cities" })
    .getByRole("link");
  const hrefs = await links.evaluateAll((as) =>
    as.map((a) => a.getAttribute("href")!)
  );
  expect(hrefs).toHaveLength(6);
  for (const href of hrefs) {
    await go(page, href);
    const city = new URL(href, "http://x").searchParams.get("city")!;
    await expect(page.getByRole("heading", { level: 1 }), href).toHaveText(
      new RegExp(` hotels? in ${city}$`)
    );
    expect(await results(page).count(), href).toBeGreaterThan(0);
  }
});

test("006 R27: hotel page price matches the search card", async ({ page }) => {
  await go(
    page,
    `/search?city=Bangkok&checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`
  );
  const cards = results(page);
  expect(await cards.count()).toBeGreaterThanOrEqual(3);
  const first3 = [];
  for (let i = 0; i < 3; i++) {
    const card = cards.nth(i);
    first3.push({
      href: (await card
        .getByRole("link", { name: /^See rooms at / })
        .getAttribute("href"))!,
      from: (await prices(card).textContent())!,
    });
  }
  for (const { href, from } of first3) {
    await go(page, href);
    const rooms = prices(page.getByRole("region", { name: "Rooms" }));
    const texts = await rooms.allTextContents();
    expect(texts.length, href).toBeGreaterThan(0);
    const lowest = texts.reduce((a, b) => (baht(b) < baht(a) ? b : a));
    expect(lowest, href).toBe(from); // 004 R10: "from" is the cheapest available room, formatted the same way
  }
});

test("006 R27: Load more shows each hotel once", async ({ page }) => {
  await go(
    page,
    `/search?city=Bangkok&checkIn=${utcDay(7)}&checkOut=${utcDay(10)}&guests=2`
  );
  const more = page.getByRole("button", { name: "Load more" });
  let presses = 0;
  while (await more.isVisible()) {
    const before = await results(page).count();
    await more.click();
    await expect.poll(() => results(page).count()).toBeGreaterThan(before);
    presses++;
  }
  expect(presses).toBeGreaterThanOrEqual(2);
  const hrefs = await results(page)
    .getByRole("link", { name: /^See rooms at / })
    .evaluateAll((as) => as.map((a) => a.getAttribute("href")!));
  const ids = hrefs.map((h) => h.match(/^\/hotels\/(\d+)/)![1]);
  expect(new Set(ids).size).toBe(ids.length);
  await expect(
    page.getByRole("heading", {
      level: 1,
      name: `${ids.length} hotels in Bangkok`,
    })
  ).toBeVisible();
});

test("006 R27: the real API's 400 is shown as a dates message", async ({
  page,
}) => {
  await go(
    page,
    `/search?city=Bangkok&checkIn=${utcDay(-1)}&checkOut=${utcDay(1)}&guests=2`
  );
  await expect(
    page.getByRole("heading", { name: "We couldn't run this search" })
  ).toBeVisible();
  await expect(
    page.getByText("Pick dates from today onwards, for 1 to 30 nights.")
  ).toBeVisible();
});

// Spec 020 R19: a card's perks are those of the first room on its hotel page.
test("020 R19: card perks match the hotel page's first room", async ({
  page,
}) => {
  const perks = async (scope: Locator) => {
    const badges = scope.locator("[data-slot=perk-badges] [data-slot=badge]");
    return (await badges.allTextContents()).map((t) => t.trim());
  };
  await go(
    page,
    `/search?city=Bangkok&checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`
  );
  const cards = results(page);
  expect(await cards.count()).toBeGreaterThanOrEqual(5);
  const first5 = [];
  for (let i = 0; i < 5; i++) {
    const card = cards.nth(i);
    first5.push({
      href: (await card
        .getByRole("link", { name: /^See rooms at / })
        .getAttribute("href"))!,
      perks: await perks(card),
    });
  }
  for (const { href, perks: onCard } of first5) {
    await go(page, href);
    const firstRoom = page.locator("[data-slot=room-type-row]").first();
    expect(await perks(firstRoom), href).toEqual(onCard);
  }
});
