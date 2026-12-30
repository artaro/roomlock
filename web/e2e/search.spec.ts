import { expect, type Page } from "@playwright/test";

import {
  apiCalls,
  axeViolations,
  gotoReady,
  MOCK_API,
  searchUrl,
  test,
  THEMES,
  utcDay,
} from "./helpers";

// The home and search pages against the fake API (spec 006).
const DESKTOP = { width: 1280, height: 800 };
const PHONE = { width: 375, height: 812 };
const tag = () => Math.random().toString(36).slice(2, 8);
const heading = (page: Page) => page.getByRole("heading", { level: 1 });
const query = (page: Page) =>
  Object.fromEntries(new URL(page.url()).searchParams);

test.use({ viewport: DESKTOP });

test("006 R5: start state without city or dates makes no API call", async ({
  page,
}) => {
  const city = `Bangkok r5-${tag()}`;
  await page.goto(`/search?city=${encodeURIComponent(city)}&guests=3`);
  await expect(heading(page)).toHaveText("Where to next?");
  await expect(
    page.getByRole("navigation", { name: "Popular cities" })
  ).toBeVisible();
  await expect(page.getByLabel("Where").first()).toHaveValue(city);
  await page.goto(`/search?checkIn=${utcDay(14)}&checkOut=${utcDay(16)}`);
  await expect(heading(page)).toHaveText("Where to next?");
  expect(await apiCalls({ city })).toEqual([]);
  await expect(page).toHaveTitle(/Hotels in Bangkok r5|Search · Roomlock/);
});

test("006 R4: forwards the URL's values to the API", async ({ page }) => {
  const city = `Bangkok r4-${tag()}`;
  await page.goto(
    `/search?city=${encodeURIComponent(" " + city + " ")}&city=Tokyo&checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2&minPrice=1500&maxPrice=&stars=4,5&sort=price_asc&limit=50&minRating=8&cursor=abc`
  );
  await expect(heading(page)).toContainText("hotels in Bangkok");
  const [call] = await apiCalls({ city });
  expect(call.query).toEqual({
    city,
    checkIn: utcDay(14),
    checkOut: utcDay(16),
    guests: "2",
    minPrice: "1500",
    stars: "4,5",
    sort: "price_asc",
  });
});

test("006 R8: results heading, order and card links", async ({ page }) => {
  await page.goto(searchUrl("Lastpage", "&guests=3"), {
    waitUntil: "networkidle",
  });
  await expect(heading(page)).toHaveText("4 hotels in Bangkok");
  const names = page
    .getByRole("list")
    .first()
    .getByRole("heading", { level: 3 });
  await expect(names).toHaveText([
    "Riverside Teak House",
    "The Sukhumvit Loft",
    /^The Chao Phraya/,
    "Silom Garden Inn",
  ]);
  // guests=2 then guests=3: the first value wins (R4), and links carry it.
  const href = `/hotels/1?checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`;
  await expect(
    page.getByRole("link", { name: "Riverside Teak House", exact: true })
  ).toHaveAttribute("href", href);
  await expect(
    page.getByRole("link", { name: "See rooms at Riverside Teak House" })
  ).toHaveAttribute("href", href);
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
  await expect(page).toHaveTitle("Hotels in Lastpage · Roomlock");
});

test("006 R8: heading shows n+ while there is a next page", async ({
  page,
}) => {
  await page.goto(searchUrl(`bangkok r8-${tag()}`), {
    waitUntil: "networkidle",
  });
  await expect(heading(page)).toHaveText("4+ hotels in Bangkok"); // the API's city, not the typed one
  await expect(page.getByTestId("search-announcer")).toHaveText(
    "4+ hotels in Bangkok"
  );
});

test("006 R9: field messages for an invalid search", async ({ page }) => {
  await page.goto(searchUrl("Badtown"), { waitUntil: "networkidle" });
  await expect(heading(page)).toHaveText("Hotels in Badtown");
  await expect(
    page.getByRole("heading", { name: "We couldn't run this search" })
  ).toBeVisible();
  await expect(
    page.getByText("Pick dates from today onwards, for 1 to 30 nights.")
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Clear filters" })).toHaveCount(
    0
  );
  await expect(page.getByText(/checkIn/)).toHaveCount(0); // never a parameter name
  await expect(page.getByLabel("Where").first()).toHaveValue("Badtown");
});

test("006 R9: invalid filter offers Clear filters", async ({ page }) => {
  await page.goto(
    searchUrl("Badfilter", "&minPrice=abc&stars=4&sort=price_desc"),
    { waitUntil: "networkidle" }
  );
  await expect(
    page.getByText(
      "Check the price filter: use amounts like 1500 or 1500.50, with the minimum not above the maximum."
    )
  ).toBeVisible();
  await page.getByRole("link", { name: "Clear filters" }).click();
  await expect(page).toHaveURL(
    `/search?city=Badfilter&checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`
  );
});

test("006 R10: empty state with and without filters", async ({ page }) => {
  await page.goto(searchUrl("Nowhere"), { waitUntil: "networkidle" });
  await expect(
    page.getByRole("heading", { name: "No hotels match" })
  ).toBeVisible();
  await expect(
    page.getByText("Try other dates, or check the city's spelling.")
  ).toBeVisible();
  await expect(
    page.getByRole("navigation", { name: "Popular cities" })
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Clear filters" })).toHaveCount(
    0
  );
  await page.goto(searchUrl("Nowhere", "&stars=5"), {
    waitUntil: "networkidle",
  });
  await expect(
    page.getByText("Try loosening the price or star filters.")
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Clear filters" })
  ).toHaveAttribute(
    "href",
    `/search?city=Nowhere&checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`
  );
});

test("006 R11: error state and Try again shows the skeleton, then results", async ({
  page,
}) => {
  const city = `Onceerror ${tag()}`; // fails once, then answers after 800 ms
  await page.goto(searchUrl(city), { waitUntil: "networkidle" });
  await expect(
    page.getByRole("heading", { name: "We couldn't load hotels" })
  ).toBeVisible();
  await expect(page.getByLabel("Where").first()).toHaveValue(city);
  // Try again re-runs the same request without a full reload, with the skeleton meanwhile.
  let reloaded = false;
  page.on("load", () => (reloaded = true));
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(
    page.getByRole("status", { name: "Loading hotels" })
  ).toBeVisible();
  await expect(heading(page)).toHaveText("4+ hotels in Bangkok");
  expect(await apiCalls({ city })).toHaveLength(2);
  expect(reloaded).toBe(false);
});

test("006 R11: a timeout shows the error state", async ({ page }) => {
  test.setTimeout(30_000);
  await page.goto(searchUrl(`Hangtown ${tag()}`), { waitUntil: "networkidle" }); // the fake API waits 6 s, the client gives up at 4 s
  await expect(
    page.getByRole("heading", { name: "We couldn't load hotels" })
  ).toBeVisible({ timeout: 10_000 });
});

test("006 R12: skeleton shows while results load", async ({ page }) => {
  await page.goto(searchUrl(`Slowtown ${tag()}`), { waitUntil: "commit" });
  await expect(
    page.getByRole("status", { name: "Loading hotels" })
  ).toBeVisible();
  await expect(heading(page)).toHaveText(/^Searching Slowtown/);
  await expect(page.getByLabel("Where").first()).toBeVisible(); // the form is there at once
  await expect(heading(page)).toHaveText("4+ hotels in Bangkok", {
    timeout: 5_000,
  });
  await expect(
    page.getByRole("status", { name: "Loading hotels" })
  ).toHaveCount(0);
});

test("006 R7: a search keeps the current filters", async ({ page }) => {
  await page.goto(
    searchUrl("Bangkok", "&stars=4,5&sort=price_asc&minPrice=1000"),
    { waitUntil: "networkidle" }
  );
  const city = page.getByLabel("Where").first();
  await city.fill("Lastpage");
  await page
    .getByRole("button", { name: "Search", exact: true })
    .first()
    .click();
  await expect(page).toHaveURL(/city=Lastpage/);
  expect(query(page)).toEqual({
    city: "Lastpage",
    checkIn: utcDay(14),
    checkOut: utcDay(16),
    guests: "2",
    minPrice: "1000",
    stars: "4,5",
    sort: "price_asc",
  });
  await expect(heading(page)).toHaveText("4 hotels in Bangkok");
});

test("006 R13: chips, prices and sort update the URL on desktop", async ({
  page,
}) => {
  await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
  const side = page.getByRole("complementary");
  await side.getByRole("button", { name: "5 stars" }).click();
  await expect(page).toHaveURL(/stars=5(&|$)/);
  await side.getByRole("button", { name: "4 stars" }).click();
  await expect(page).toHaveURL(/stars=4,5/);
  // Price: applies on blur when valid and changed; an invalid one shows the error and stays.
  await side.getByLabel("Min price").fill("abc");
  await side.getByLabel("Max price").focus();
  await expect(
    side.getByText("Enter an amount like 1500 or 1500.50")
  ).toBeVisible();
  expect(query(page).minPrice).toBeUndefined();
  await side.getByLabel("Min price").fill("1500");
  await side.getByLabel("Min price").press("Enter");
  await expect(page).toHaveURL(/minPrice=1500/);
  // Sort applies at once; "Best rated" is left out of the URL.
  await page.getByRole("combobox", { name: "Sort by" }).click();
  await page.getByRole("option", { name: "Price, high to low" }).click();
  await expect(page).toHaveURL(/sort=price_desc/);
  expect(query(page)).toEqual({
    city: "Bangkok",
    checkIn: utcDay(14),
    checkOut: utcDay(16),
    guests: "2",
    minPrice: "1500",
    stars: "4,5",
    sort: "price_desc",
  });
});

test("006 R13: controls start from the URL", async ({ page }) => {
  await page.goto(
    searchUrl("Bangkok", "&stars=9,4,x&minPrice=1,500&sort=cheapest"),
    { waitUntil: "networkidle" }
  );
  const side = page.getByRole("complementary");
  await expect(side.getByRole("button", { name: "4 stars" })).toHaveAttribute(
    "aria-pressed",
    "true"
  );
  for (const n of [1, 2, 3, 5])
    await expect(
      side.getByRole("button", { name: `${n} stars` })
    ).toHaveAttribute("aria-pressed", "false");
  await expect(side.getByLabel("Min price")).toHaveValue("1,500");
  await expect(page.getByRole("combobox", { name: "Sort by" })).toHaveText(
    /Best rated/
  );
  // A chip toggle writes only what the chips show: the stray 9 and x go.
  await side.getByRole("button", { name: "5 stars" }).click();
  await expect(page).toHaveURL(/stars=4,5/);
  expect(query(page).stars).toBe("4,5");
});

test("006 R13: back restores controls and results", async ({ page }) => {
  await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
  const side = page.getByRole("complementary");
  await side.getByRole("button", { name: "3 stars" }).click();
  await expect(page).toHaveURL(/stars=3/);
  await expect(side.getByRole("button", { name: "3 stars" })).toHaveAttribute(
    "aria-pressed",
    "true"
  );
  await page.goBack();
  await expect(page).not.toHaveURL(/stars=/);
  await expect(side.getByRole("button", { name: "3 stars" })).toHaveAttribute(
    "aria-pressed",
    "false"
  );
  await page.goForward();
  await expect(side.getByRole("button", { name: "3 stars" })).toHaveAttribute(
    "aria-pressed",
    "true"
  );
});

test.describe("on a phone", () => {
  test.use({ viewport: PHONE });

  test("006 R13: the filters sheet applies on Show results and discards on close", async ({
    page,
  }) => {
    await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
    const url = page.url();
    await page.getByRole("button", { name: "Filters" }).click();
    let sheet = page.getByRole("dialog", { name: "Filters" });
    await sheet.getByRole("button", { name: "4 stars" }).click();
    expect(page.url()).toBe(url); // held in the sheet
    await page.keyboard.press("Escape");
    await expect(sheet).toHaveCount(0);
    expect(page.url()).toBe(url); // discarded
    await page.getByRole("button", { name: "Filters" }).click();
    sheet = page.getByRole("dialog", { name: "Filters" });
    await expect(
      sheet.getByRole("button", { name: "4 stars" })
    ).toHaveAttribute("aria-pressed", "false");
    await sheet.getByRole("button", { name: "4 stars" }).click();
    await sheet.getByLabel("Max price").fill("9000");
    await sheet.getByRole("button", { name: "Show results" }).click();
    await expect(sheet).toHaveCount(0);
    await expect(page).toHaveURL(/maxPrice=9000&stars=4/);
  });

  test("006 R13: the filters sheet stays open on an invalid price and closes without navigating when unchanged", async ({
    page,
  }) => {
    await page.goto(searchUrl("Bangkok"), { waitUntil: "networkidle" });
    const url = page.url();
    await page.getByRole("button", { name: "Filters" }).click();
    const sheet = page.getByRole("dialog", { name: "Filters" });
    await sheet.getByLabel("Min price").fill("9000");
    await sheet.getByLabel("Max price").fill("100");
    await sheet.getByRole("button", { name: "Show results" }).click();
    await expect(
      sheet.getByText("Max must not be less than min")
    ).toBeVisible();
    await expect(sheet).toBeVisible();
    expect(page.url()).toBe(url);
    await sheet.getByLabel("Min price").fill("");
    await sheet.getByLabel("Max price").fill("");
    await sheet.getByRole("button", { name: "Show results" }).click();
    await expect(sheet).toHaveCount(0);
    expect(page.url()).toBe(url);
  });
});

test("006 R14: Load more appends, moves focus and hides on the last page", async ({
  page,
}) => {
  await page.goto(searchUrl(`Bangkok r14-${tag()}`), {
    waitUntil: "networkidle",
  });
  const more = page.getByRole("button", { name: "Load more" });
  await more.click();
  await expect(heading(page)).toHaveText("8+ hotels in Bangkok");
  await expect(
    page.getByRole("link", { name: "Lumpini Park View", exact: true })
  ).toBeFocused();
  await expect(page.getByTestId("search-announcer")).toHaveText(
    "8+ hotels in Bangkok"
  );
  await more.click();
  await expect(heading(page)).toHaveText("10 hotels in Bangkok");
  await expect(
    page.getByRole("link", { name: "Chinatown Lanterns", exact: true })
  ).toBeFocused();
  await expect(more).toHaveCount(0);
  const ids = await page
    .getByRole("link", { name: /^See rooms at / })
    .evaluateAll((as) => as.map((a) => a.getAttribute("href")!.split("?")[0]));
  expect(new Set(ids).size).toBe(10);
});

test("006 R14: a double click loads one page", async ({ page }) => {
  const city = `Bangkok dbl-${tag()}`;
  await page.goto(searchUrl(city), { waitUntil: "networkidle" });
  await page.getByRole("button", { name: "Load more" }).dblclick();
  await expect(heading(page)).toHaveText("8+ hotels in Bangkok");
  expect(
    (await apiCalls({ city }))
      .filter((c) => c.query.cursor)
      .map((c) => c.query.cursor)
  ).toEqual(["p2"]);
});

test("006 R14: a failed Load more keeps results and retries", async ({
  page,
}) => {
  const city = `Flaky ${tag()}`;
  await page.goto(searchUrl(city), { waitUntil: "networkidle" });
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(page.getByText("We couldn't load more hotels.")).toBeVisible();
  await expect(heading(page)).toHaveText("4+ hotels in Bangkok"); // the shown hotels stay
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(heading(page)).toHaveText("8+ hotels in Bangkok");
  expect((await apiCalls({ city })).map((c) => c.query.cursor ?? null)).toEqual(
    [null, "p2", "p2"]
  );
});

test("006 R6: a browser west of UTC shows the URL's dates", async ({
  browser,
}) => {
  const context = await browser.newContext({
    timezoneId: "America/Los_Angeles",
    viewport: DESKTOP,
  });
  const page = await context.newPage();
  await page.goto(
    "/search?city=Bangkok&checkIn=2027-03-05&checkOut=2027-03-08&guests=2"
  );
  await expect(page.getByRole("button", { name: /^Dates/ }).first()).toHaveText(
    /Fri 5 Mar – Mon 8 Mar · 3 nights/
  );
  await context.close();
});

test("006 R22: home shows the form, cities and design link", async ({
  page,
}) => {
  await page.goto("/", { waitUntil: "networkidle" });
  await expect(page).toHaveTitle("Roomlock: find a room");
  await expect(heading(page)).toHaveText("Find a room");
  await expect(page.getByLabel("Where").first()).toHaveValue("");
  await expect(page.getByText("2 guests")).toBeVisible();
  await expect(
    page.getByRole("link", { name: "See the design system" })
  ).toHaveAttribute("href", "/design");
  await expect(page.getByRole("link", { name: "Roomlock" })).toHaveAttribute(
    "href",
    "/"
  );
  const cities = page
    .getByRole("navigation", { name: "Popular cities" })
    .getByRole("link");
  await expect(cities).toHaveText([
    "Bangkok",
    "Chiang Mai",
    "Phuket",
    "Singapore",
    "Tokyo",
    "Seoul",
  ]);
  // A search from the home page.
  await page.getByLabel("Where").first().fill("Lastpage");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.getByText("Add your dates")).toBeVisible();
});

test("006 R22: popular city dates follow the clock, not the build", async ({
  page,
}) => {
  await page.goto("/", { waitUntil: "networkidle" });
  const href = await page
    .getByRole("link", { name: "Chiang Mai" })
    .getAttribute("href");
  expect(href).toBe(
    `/search?city=Chiang+Mai&checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`
  );
});

test("006 R2: the browser never calls the API", async ({ page }) => {
  const toApi: string[] = [];
  page.on("request", (r) => {
    if (r.url().startsWith(MOCK_API)) toApi.push(r.url());
  });
  await page.goto(searchUrl(`Bangkok r2-${tag()}`), {
    waitUntil: "networkidle",
  });
  await page
    .getByRole("complementary")
    .getByRole("button", { name: "4 stars" })
    .click();
  await expect(page).toHaveURL(/stars=4/);
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(heading(page)).toHaveText("8+ hotels in Bangkok");
  await page
    .getByRole("link", { name: "Riverside Teak House", exact: true })
    .click();
  await page.waitForLoadState("networkidle");
  expect(toApi).toEqual([]);
});

test("006 R24: no request leaves the origin", async ({ page, baseURL }) => {
  const foreign: string[] = [];
  page.on("request", (r) => {
    const url = new URL(r.url());
    if (
      (url.protocol === "http:" || url.protocol === "https:") &&
      url.origin !== new URL(baseURL!).origin
    )
      foreign.push(r.url());
  });
  for (const url of [
    "/",
    searchUrl("Bangkok"),
    `/hotels/1?checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`,
    searchUrl("Nowhere"),
    searchUrl("Errorville"),
  ]) {
    await page.goto(url, { waitUntil: "networkidle" });
    // Bring the lazy photos in too: they must come from this origin (020 R18).
    await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
    await page.waitForLoadState("networkidle");
  }
  await page
    .getByRole("button", { name: /^Dates/ })
    .first()
    .click();
  await expect(page.getByRole("grid")).toBeVisible();
  expect(foreign).toEqual([]);
});

/** Each modal on the real /search (006 R23, as 005 R12). */
const MODALS = [
  {
    name: "date range picker",
    viewport: DESKTOP,
    open: async (p: Page) => {
      await p
        .getByRole("button", { name: /^Dates/ })
        .first()
        .click();
      await expect(p.getByRole("grid")).toBeVisible();
    },
  },
  {
    name: "sort select",
    viewport: DESKTOP,
    include: "[role=listbox]",
    open: async (p: Page) => {
      await p.getByRole("combobox", { name: "Sort by" }).click();
      await expect(p.getByRole("listbox")).toBeVisible();
    },
  },
  {
    name: "filters sheet",
    viewport: PHONE,
    open: async (p: Page) => {
      await p.getByRole("button", { name: "Filters" }).click();
      await expect(p.getByRole("dialog", { name: "Filters" })).toBeVisible();
    },
  },
  {
    name: "search sheet",
    viewport: PHONE,
    open: async (p: Page) => {
      await p.getByRole("button", { name: /Edit search/ }).click();
      await expect(
        p.getByRole("dialog", { name: "Edit search" })
      ).toBeVisible();
    },
  },
];
for (const theme of THEMES) {
  for (const m of MODALS) {
    test(`006 R23: no axe violations with a modal open (${m.name}, ${theme})`, async ({
      browser,
    }) => {
      const context = await browser.newContext({
        colorScheme: theme,
        viewport: m.viewport,
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      await gotoReady(page, searchUrl("Bangkok"));
      await expect(heading(page)).toHaveText("4+ hotels in Bangkok");
      await m.open(page);
      expect(await axeViolations(page, m.include)).toEqual([]);
      await context.close();
    });
  }
}
