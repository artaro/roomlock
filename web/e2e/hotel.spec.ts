import { expect, type Page, test } from "@playwright/test";

import { apiCalls, MOCK_API, utcDay } from "./helpers";

// The hotel page against the fake API (spec 006 R15–R21). The fake API
// serves hotel 1's fixture for any id from 1 to 99, so each test takes its
// own id and reads only its own calls.
test.use({ viewport: { width: 1280, height: 800 } });

const stay = (guests = 2) =>
  `checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=${guests}`;
const go = (page: Page, url: string) =>
  page.goto(url, { waitUntil: "networkidle" });
const update = (page: Page) => page.getByRole("button", { name: "Update" });

test("006 R15: hotel page renders the API's hotel with one API call", async ({
  page,
}) => {
  await go(page, `/hotels/21?${stay()}`);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Riverside Teak House"
  );
  // Rooms in the API's order, with the badge by the name and the price by Reserve.
  await expect(
    page
      .getByRole("region", { name: "Rooms" })
      .getByRole("heading", { level: 3 })
  ).toHaveText([
    "Garden Double",
    "River View Deluxe",
    "City Twin",
    "Family Suite",
  ]);
  await expect(page.getByText("Only 2 left")).toBeVisible();
  await expect(page.getByText("Sold out for these dates")).toBeVisible();
  // The page and its <title> share one call.
  expect(await apiCalls({ path: "/hotels/21" })).toHaveLength(1);
});

test("006 R15: title is the hotel name", async ({ page }) => {
  await go(page, `/hotels/22?${stay()}`);
  await expect(page).toHaveTitle("Riverside Teak House · Roomlock");
});

test("006 R15: the bar starts from the URL", async ({ page }) => {
  await go(
    page,
    `/hotels/23?checkIn=2027-03-05&checkOut=2027-03-08&guests=3&guests=9`
  );
  await expect(page.getByRole("button", { name: /^Dates/ })).toHaveText(
    /Fri 5 Mar – Mon 8 Mar · 3 nights/
  );
  await expect(page.getByRole("group", { name: "Guests" })).toContainText(
    "3 guests"
  ); // first value wins
  await go(page, "/hotels/23?guests=abc");
  await expect(page.getByRole("group", { name: "Guests" })).toContainText(
    "1 guest"
  );
  await expect(page.getByRole("button", { name: /^Dates/ })).toHaveText(
    /Add dates/
  );
});

test("006 R16: unknown or malformed hotel id shows not found with noindex", async ({
  page,
}) => {
  for (const id of ["abc", "007", "+1", "0", "1.5"]) {
    const res = await page.goto(`/hotels/${encodeURIComponent(id)}`);
    expect(res?.status(), id).toBe(200); // streamed, so 200 (section 7)
    await expect(
      page.getByRole("heading", { level: 1, name: "Hotel not found" }),
      id
    ).toBeVisible();
    await expect(page.locator('meta[name="robots"]').first()).toHaveAttribute(
      "content",
      /noindex/
    );
    expect(await apiCalls({ path: `/hotels/${id}` }), id).toEqual([]); // never asked the API
  }
  for (const id of ["404", "9223372036854775808"]) {
    await page.goto(`/hotels/${id}`);
    await expect(
      page.getByRole("heading", { level: 1, name: "Hotel not found" }),
      id
    ).toBeVisible();
    expect(
      (await apiCalls({ path: `/hotels/${id}` })).length,
      id
    ).toBeGreaterThan(0);
  }
  await expect(page).toHaveTitle("Hotel not found · Roomlock");
  await page.getByRole("link", { name: "Back to search" }).click();
  await expect(page).toHaveURL("/");
});

test("006 R17: stale dates fall back to no dates with a notice", async ({
  page,
}) => {
  await go(page, "/hotels/24?checkIn=2026-01-01&checkOut=2026-01-03&guests=4");
  await expect(
    page.getByText(
      "We couldn't use the dates or guests in this link. Choose them again to see prices."
    )
  ).toBeVisible();
  await expect(page.getByText("Add dates to see prices").first()).toBeVisible();
  await expect(page.getByRole("button", { name: /^Dates/ })).toHaveText(
    /Add dates/
  );
  await expect(page.getByRole("group", { name: "Guests" })).toContainText(
    "1 guest"
  );
  const calls = await apiCalls({ path: "/hotels/24" });
  expect(calls.map((c) => c.query)).toEqual([
    { checkIn: "2026-01-01", checkOut: "2026-01-03", guests: "4" },
    {},
  ]);
});

test("006 R18: hotel error state and Try again", async ({ page }) => {
  await go(page, "/hotels/500");
  await expect(
    page.getByRole("heading", { name: "We couldn't load this hotel" })
  ).toBeVisible();
  const before = (await apiCalls({ path: "/hotels/500" })).length;
  let reloaded = false;
  page.on("load", () => (reloaded = true));
  await page.getByRole("button", { name: "Try again" }).click();
  await expect
    .poll(async () => (await apiCalls({ path: "/hotels/500" })).length)
    .toBeGreaterThan(before);
  await expect(
    page.getByRole("heading", { name: "We couldn't load this hotel" })
  ).toBeVisible();
  expect(reloaded).toBe(false);
});

test("006 R19: Update is disabled until dates or guests change", async ({
  page,
}) => {
  await go(page, `/hotels/25?${stay()}`);
  await expect(update(page)).toHaveAttribute("aria-disabled", "true");
  const url = page.url();
  await update(page).click({ force: true }); // Playwright treats aria-disabled as disabled
  expect(page.url()).toBe(url); // ignored
  await page.getByRole("button", { name: "More guests" }).click();
  await expect(update(page)).not.toHaveAttribute("aria-disabled");
  await update(page).click();
  await expect(page).toHaveURL(`/hotels/25?${stay(3)}`);
  await expect(update(page)).toHaveAttribute("aria-disabled", "true");
});

test("006 R19: Update without a check-out asks for it", async ({ page }) => {
  await go(page, "/hotels/26");
  await page.getByRole("button", { name: /^Dates/ }).click();
  await expect(page.getByRole("grid")).toBeVisible();
  await page
    .getByRole("grid")
    .getByRole("button", { disabled: false })
    .nth(10)
    .click(); // a check-in only
  await page.keyboard.press("Escape");
  await update(page).click();
  await expect(page.getByText("Add your check-out date")).toBeVisible();
  await expect(page.getByRole("button", { name: /^Dates/ })).toHaveAttribute(
    "aria-invalid",
    "true"
  );
  await expect(page).toHaveURL("/hotels/26");
});

test("006 R19: back restores the bar", async ({ page }) => {
  await go(page, `/hotels/27?${stay()}`);
  await page.getByRole("button", { name: "More guests" }).click();
  await expect(update(page)).not.toHaveAttribute("aria-disabled");
  await update(page).click();
  await expect(page).toHaveURL(/guests=3/);
  await expect(update(page)).toHaveAttribute("aria-disabled", "true"); // the new page's bar
  await page.goBack();
  await expect(page).toHaveURL(/guests=2/);
  await expect(page.getByRole("group", { name: "Guests" })).toContainText(
    "2 guests"
  );
});

test("006 R20: Back to results and View on map links", async ({ page }) => {
  await go(page, `/hotels/28?${stay()}`);
  await expect(
    page.getByRole("link", { name: "Back to results" })
  ).toHaveAttribute("href", `/search?city=Bangkok&${stay()}`);
  const map = page.getByRole("link", {
    name: "View on map (opens in a new tab)",
  });
  await expect(map).toHaveAttribute(
    "href",
    "https://www.openstreetmap.org/?mlat=13.7389&mlon=100.4931#map=16/13.7389/100.4931"
  );
  await expect(map).toHaveAttribute("target", "_blank");
  await expect(map).toHaveAttribute("rel", "noopener noreferrer");
  // No coordinates (the no-fit fixture), no map link.
  await go(page, `/hotels/28?${stay(5)}`);
  await expect(page.getByRole("link", { name: /View on map/ })).toHaveCount(0);
});

test("006 R20: Back to results after a stale link opens the start state", async ({
  page,
}) => {
  await go(page, "/hotels/29?checkIn=2026-01-01&checkOut=2026-01-03&guests=2");
  await expect(
    page.getByRole("link", { name: "Back to results" })
  ).toHaveAttribute("href", "/search?city=Bangkok&guests=1");
});

test("006 R21: Reserve opens the booking note", async ({ page }) => {
  const toApi: string[] = [];
  page.on(
    "request",
    (r) => r.url().startsWith(MOCK_API) && toApi.push(r.url())
  );
  await go(page, `/hotels/30?${stay()}`);
  const before = (await apiCalls({ path: "/hotels/30" })).length;
  await page.getByRole("button", { name: "Reserve Garden Double" }).click();
  await expect(page.getByRole("dialog")).toHaveText(
    "Booking opens in a later release."
  );
  expect(await apiCalls({ path: "/hotels/30" })).toHaveLength(before);
  expect(toApi).toEqual([]);
});
