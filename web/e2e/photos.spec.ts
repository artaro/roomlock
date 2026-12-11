import { expect, type Page, test } from "@playwright/test";

import { axeViolations, searchUrl, THEMES, utcDay } from "./helpers";

// Spec 020: photos and perk badges on the real pages, against the fake API.
// Its fixtures give hotel 1 and its rooms photos and perks (020 R17).

const hotelUrl = (id: number) =>
  `/hotels/${id}?checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`;
const FC = "Free cancellation";
const BF = "Breakfast included";
const PERKS = "[data-slot=perk-badges]";
const BADGES = `${PERKS} [data-slot=badge]`;
const PHOTO = "[data-slot=hotel-photo]";
const ROW = "[data-slot=room-type-row]";
const SIZES = [
  { width: 375, height: 812 },
  { width: 1280, height: 800 },
];

/** Scroll through the page so every lazy image is requested, then wait for all of them. */
async function loadAllImages(page: Page) {
  await page.evaluate(async () => {
    for (let y = 0; y < document.body.scrollHeight; y += 400) {
      window.scrollTo(0, y);
      await new Promise((r) => setTimeout(r, 50));
    }
    window.scrollTo(0, 0);
  });
  await expect
    .poll(() =>
      page.evaluate(() =>
        [...document.images].every((i) => i.complete && i.naturalWidth > 0)
      )
    )
    .toBe(true);
}

/** Boxes of everything that would move if a photo pushed the layout. */
const boxes = (page: Page) =>
  page.evaluate(() =>
    [
      ...document.querySelectorAll(
        "main li, [data-slot=room-type-row], [data-slot=hotel-photo], h1, h3, main button, main a"
      ),
    ].map((el) => {
      const r = el.getBoundingClientRect();
      return `${el.tagName} ${Math.round(r.x)},${Math.round(r.y + window.scrollY)} ${Math.round(r.width)}x${Math.round(r.height)}`;
    })
  );

for (const size of SIZES) {
  for (const url of [searchUrl("Bangkok"), hotelUrl(31)]) {
    test(`020 R11: images don't move the layout (${url.split("?")[0]}, ${size.width})`, async ({
      browser,
    }) => {
      const open = async (blockPhotos: boolean) => {
        const context = await browser.newContext({ viewport: size });
        const page = await context.newPage();
        if (blockPhotos) await page.route("**/photos/**", (r) => r.abort());
        await page.goto(url, { waitUntil: "networkidle" });
        await page.evaluate(() => document.fonts.ready);
        if (!blockPhotos) await loadAllImages(page);
        return { context, page };
      };
      const blocked = await open(true);
      const loaded = await open(false);
      expect(
        await loaded.page.locator("[data-slot=hotel-photo] img").count()
      ).toBeGreaterThan(0);
      expect(await boxes(loaded.page)).toEqual(await boxes(blocked.page));
      await blocked.context.close();
      await loaded.context.close();
    });
  }
}

// Desktop, at a pixel ratio of 1 (R12); R11 and R16 open their own contexts.
test.use({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1 });

test("020 R12: cards load lazily and the hero eagerly", async ({ page }) => {
  await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
  const cards = page.locator("main li [data-slot=hotel-photo] img");
  expect(await cards.count()).toBeGreaterThan(0);
  for (const loading of await cards.evaluateAll((is) =>
    is.map((i) => i.getAttribute("loading"))
  ))
    expect(loading).toBe("lazy");

  await page.goto(hotelUrl(32), { waitUntil: "networkidle" });
  const hero = page.locator("main > [data-slot=hotel-photo] img");
  await expect(hero).toHaveAttribute("loading", "eager");
  await expect(hero).toHaveAttribute("fetchpriority", "high");
  const rows = page.locator("[data-slot=room-type-row] img");
  await expect(rows).toHaveCount(4);
  for (const loading of await rows.evaluateAll((is) =>
    is.map((i) => i.getAttribute("loading"))
  ))
    expect(loading).toBe("lazy");
});

test("020 R12: desktop search requests only small photos", async ({ page }) => {
  const photos: string[] = [];
  page.on("request", (r) => {
    if (new URL(r.url()).pathname.startsWith("/photos/"))
      photos.push(new URL(r.url()).pathname);
  });
  await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
  await loadAllImages(page);
  expect(photos.length).toBeGreaterThan(0);
  expect(photos.filter((p) => !p.endsWith("-640.webp"))).toEqual([]);
});

test("020 R13: a missing photo shows the placeholder", async ({ page }) => {
  // Every photo answers 404, including the server-rendered hero, which can
  // fail before React is ready to hear about it.
  await page.route("**/photos/**", (r) => r.fulfill({ status: 404, body: "" }));
  for (const url of [searchUrl("Bangkok"), hotelUrl(33)]) {
    await page.goto(url, { waitUntil: "networkidle" });
    await loadAllImages(page).catch(() => {}); // they never load: that is the point
    const slots = page.locator(PHOTO);
    expect(await slots.count()).toBeGreaterThan(0);
    await expect(page.locator("[data-slot=hotel-photo] img")).toHaveCount(0);
    for (const slot of await slots.all())
      await expect(slot.locator("svg")).toBeVisible();
  }
});

test("020 R14: room rows show perks and keep the price edge", async ({
  page,
}) => {
  const rows = page.locator(ROW);
  const perks = (i: number) => rows.nth(i).locator(BADGES);
  // Without dates (004 R5) the rows show the same perks.
  await page.goto("/hotels/34?guests=2", { waitUntil: "networkidle" });
  await expect(rows.getByText("Add dates to see prices")).toHaveCount(4);
  await expect(perks(0)).toHaveText([FC, BF]);
  await expect(perks(1)).toHaveText([BF]);
  await expect(perks(2)).toHaveCount(0);
  await expect(perks(3)).toHaveText([FC]);

  await page.goto(hotelUrl(34), { waitUntil: "networkidle" });
  await expect(perks(0)).toHaveText([FC, BF]);
  await expect(perks(1)).toHaveText([BF]);
  await expect(perks(2)).toHaveCount(0); // neither perk: no badge
  await expect(rows.nth(2).locator(PERKS)).toHaveCount(0);
  await expect(perks(3)).toHaveText([FC]); // sold out, still shown
  // Greyed with the row, by colour rather than opacity.
  const soldOut = perks(3).first();
  expect(await soldOut.evaluate((e) => getComputedStyle(e).opacity)).toBe("1");
  expect(await soldOut.evaluate((e) => e.className)).toContain(
    "text-muted-foreground"
  );
  // On the guests line, under the name: "Only N left" stays by the name.
  for (const i of [0, 1, 3]) {
    const guests = rows.nth(i).getByText(/^Up to \d+ guests?$/);
    const badges = rows.nth(i).locator(PERKS);
    const g = (await guests.boundingBox())!;
    const b = (await badges.boundingBox())!;
    expect(Math.abs(g.y + g.height / 2 - (b.y + b.height / 2))).toBeLessThan(
      g.height
    );
  }
  const onlyLeft = rows.nth(1).getByText("Only 2 left");
  const name = rows.nth(1).getByRole("heading", { level: 3 });
  expect((await onlyLeft.boundingBox())!.y).toBeLessThan(
    (await name.boundingBox())!.y + (await name.boundingBox())!.height
  );
  // Two badges, one or none: the price and Reserve end at the same right edge.
  const right = async (i: number) => {
    const r = (await rows
      .nth(i)
      .getByRole("button", { name: /^Reserve/ })
      .boundingBox())!;
    return Math.round(r.x + r.width);
  };
  expect(await right(0)).toBe(await right(1));
  expect(await right(2)).toBe(await right(0));
});

test("020 R15: cards show the from room's perks above the price", async ({
  page,
}) => {
  await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
  const cards = page.locator("main li");
  const perks = (i: number) => cards.nth(i).locator(BADGES);
  // Fixtures: both; breakfast only; cancellation only; none.
  await expect(perks(0)).toHaveText([FC, BF]);
  await expect(perks(1)).toHaveText([BF]);
  await expect(perks(2)).toHaveText([FC]);
  await expect(perks(3)).toHaveCount(0);
  const priceRight = async (i: number) => {
    const p = (await cards
      .nth(i)
      .getByText(/^฿[\d,]+/)
      .boundingBox())!;
    return Math.round(p.x + p.width);
  };
  for (const i of [0, 1, 2]) {
    const badges = (await cards.nth(i).locator(PERKS).boundingBox())!;
    const from = (await cards
      .nth(i)
      .getByText("from", { exact: true })
      .boundingBox())!;
    expect(badges.y + badges.height).toBeLessThanOrEqual(from.y + 1); // directly above "from"
    expect(Math.round(badges.x + badges.width)).toBe(await priceRight(i)); // right-aligned with it
    expect(await priceRight(i)).toBe(await priceRight(3)); // the price never moves
  }
});

test("020 R17: design page shows photo states and perks", async ({ page }) => {
  await page.goto("/design", { waitUntil: "networkidle" });
  const section = page.getByRole("region", { name: "HotelPhoto" });
  const figures = section.locator("figure");
  await expect(figures).toHaveCount(3);
  await section.scrollIntoViewIfNeeded(); // the images are lazy
  await expect(figures.nth(0).locator("img")).toHaveJSProperty(
    "complete",
    true
  );
  expect(
    await figures
      .nth(0)
      .locator("img")
      .evaluate((i: HTMLImageElement) => i.naturalWidth)
  ).toBeGreaterThan(0);
  await expect(figures.nth(1).locator("img")).toHaveCount(0);
  await expect(figures.nth(2).locator("img")).toHaveCount(0); // the 404 fell back
  await expect(figures.nth(2).locator("svg")).toBeVisible();
  await expect(section.locator(PERKS).first()).toContainText(FC);
});

for (const theme of THEMES) {
  test(`020 R16: perk badges meet contrast in both themes (${theme})`, async ({
    browser,
  }) => {
    const context = await browser.newContext({
      colorScheme: theme,
      viewport: { width: 1280, height: 800 },
      reducedMotion: "reduce",
    });
    const page = await context.newPage();
    for (const url of ["/design", hotelUrl(35), searchUrl("Bangkok")]) {
      await page.goto(url, { waitUntil: "networkidle" });
      await page.evaluate(() => document.fonts.ready);
      expect(await page.locator(PERKS).count()).toBeGreaterThan(0);
      expect(await axeViolations(page, PERKS), url).toEqual([]);
    }
    await context.close();
  });
}
