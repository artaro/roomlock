import { expect, type Locator, type Page } from "@playwright/test";

import { randomAddress, stackTest as test, utcDay } from "./helpers";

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

// Spec 011 R19 and R24: booking on the real stack. Each test signs up its own
// guest and books a stay no other test uses (its own hotel and dates, 20 to 22
// days ahead in UTC), so parallel tests don't take each other's rooms.
const PASSWORD = "correct horse battery";
const rand = () => Math.random().toString(36).slice(2, 10);

async function signUp(page: Page) {
  const email = `stack-${rand()}@example.com`;
  await go(page, "/signup");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
  return email;
}

/**
 * Opens the `nth` Bangkok hotel for the stay, Reserves its first room and
 * returns that row's total as the hotel page showed it just before Reserve.
 */
async function reserveFirstRoom(
  page: Page,
  nth: number,
  checkIn: number,
  checkOut: number
) {
  const stay = `checkIn=${utcDay(checkIn)}&checkOut=${utcDay(checkOut)}&guests=2`;
  await go(page, `/search?city=Bangkok&${stay}`);
  const href = await results(page)
    .nth(nth)
    .getByRole("link", { name: /^See rooms at / })
    .getAttribute("href");
  await go(page, href!);
  const row = page
    .locator("[data-slot=room-type-row]")
    .filter({ has: page.getByRole("button", { name: /^Reserve / }) })
    .first();
  const total = (await prices(row).first().textContent())!;
  await row.getByRole("button", { name: /^Reserve / }).click();
  await expect(page).toHaveURL(/\/checkout\/\d+$/);
  await expect(page.getByText("total")).toBeVisible();
  return total;
}

/** The stay card's total on the checkout or trip page. */
const stayTotal = (page: Page) =>
  page
    .getByRole("main")
    .getByText(/^฿[\d,]+(\.\d+)?$/)
    .first();

async function pay(page: Page, card: string) {
  await page.getByLabel(card).check();
  await page.getByRole("button", { name: /^Pay ฿/ }).click();
}

test("011 R19: totals agree from hotel to trip", async ({ page }) => {
  await signUp(page);
  const rowTotal = await reserveFirstRoom(page, 0, 20, 22);
  await expect(stayTotal(page)).toHaveText(rowTotal);
  await pay(page, "Payment succeeds");
  await expect(
    page.getByRole("heading", { name: "You're booked" })
  ).toBeVisible({ timeout: 15_000 });
  await expect(stayTotal(page)).toHaveText(rowTotal);
});

test("011 R19: My trips row matches the trip page", async ({ page }) => {
  await signUp(page);
  await reserveFirstRoom(page, 1, 20, 21);
  await pay(page, "Payment succeeds");
  await expect(
    page.getByRole("heading", { name: "You're booked" })
  ).toBeVisible({ timeout: 15_000 });
  const tripUrl = new URL(page.url()).pathname;
  const summary = page.locator("[data-slot=card]").first();
  const hotel = (await summary.getByRole("link").first().textContent())!;
  const room = (await summary.locator("p.font-semibold").textContent())!;
  const stay = (await summary
    .locator("p.text-muted-foreground")
    .textContent())!;
  const total = (await stayTotal(page).textContent())!;

  await go(page, "/trips");
  const rows = page.getByRole("main").getByRole("listitem");
  await expect(rows).toHaveCount(1);
  const link = rows.first().getByRole("link");
  await expect(link).toHaveAttribute("href", tripUrl);
  await expect(link).toContainText(hotel);
  await expect(link).toContainText("Confirmed");
  await expect(link).toContainText(room);
  await expect(link).toContainText(stay);
  await expect(link).toContainText(total);
});

test("011 R24: book and cancel on the real stack", async ({ page }) => {
  await signUp(page);
  const rowTotal = await reserveFirstRoom(page, 2, 21, 22);
  await expect(stayTotal(page)).toHaveText(rowTotal);
  await pay(page, "Payment succeeds");
  await expect(
    page.getByRole("heading", { name: "You're booked" })
  ).toBeVisible({ timeout: 15_000 });
  await expect(stayTotal(page)).toHaveText(rowTotal);
  const tripUrl = new URL(page.url()).pathname;

  await go(page, "/trips");
  const first = page.getByRole("main").getByRole("listitem").first();
  await expect(first.getByRole("link")).toHaveAttribute("href", tripUrl);
  await expect(first).toContainText(rowTotal);
  await first.getByRole("link").click();
  await expect(page).toHaveURL(tripUrl);

  await page.getByRole("button", { name: "Cancel booking" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Cancel booking" })
    .click();
  await expect(
    page.getByRole("heading", { name: "Booking cancelled" })
  ).toBeVisible();
  await expect(page.getByText("Cancelled", { exact: true })).toBeVisible();
  // The fake bank may already have paid the refund back, or not yet.
  await expect(
    page.getByText(/^(Refunded ฿|Your refund of ฿|No refund: )/)
  ).toBeVisible();
});

test("011 R24: declined then paid on the real stack", async ({ page }) => {
  await signUp(page);
  await reserveFirstRoom(page, 3, 20, 22);
  const checkout = page.url();
  await pay(page, "Card declined");
  await expect(page.getByRole("main").getByRole("alert")).toHaveText(
    "The card was declined."
  );
  await expect(page).toHaveURL(checkout);
  await pay(page, "Payment succeeds");
  await expect(
    page.getByRole("heading", { name: "You're booked" })
  ).toBeVisible({ timeout: 15_000 });
});

test("011 R24: sign in returns to My trips", async ({ page }) => {
  const email = await signUp(page);
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
  await go(page, "/trips");
  await expect(page).toHaveURL("/login?next=%2Ftrips");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL("/trips");
  await expect(
    page.getByRole("heading", { name: "No trips yet" })
  ).toBeVisible();
});

// Spec 021: the real API's sign-in limit, 10 in a burst for each address. Both
// tests finish their 11 attempts long before the first token comes back (1 min).
const WRONG = "Email or password is wrong.";
const TOO_MANY =
  "Too many attempts from your network. Wait a few minutes, then try again.";

test("021 R8: the sign-in action sent to another page is still limited", async ({
  page,
  request,
}) => {
  await go(page, "/login");
  // Capture the browser's own Server Action POST without sending it...
  let sent: { headers: Record<string, string>; body: Buffer } | undefined;
  await page.route("**/login", async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    sent = {
      headers: route.request().headers(),
      body: route.request().postDataBuffer()!,
    };
    await route.abort();
  });
  await page.getByLabel("Email").fill(`nobody-${rand()}@example.com`);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect.poll(() => sent).toBeDefined();
  expect(sent!.headers["next-action"]).toBeTruthy();
  // ...then send it to "/", which doesn't own the action.
  const signIn = async (address: string) => {
    const res = await request.post("/", {
      headers: { ...sent!.headers, "x-real-ip": address },
      data: sent!.body,
    });
    return res.text();
  };
  const [one, two] = [randomAddress(), randomAddress()];
  for (let i = 1; i <= 10; i++)
    expect(await signIn(one), `attempt ${i}`).toContain(WRONG);
  expect(await signIn(one), "attempt 11").toContain(TOO_MANY);
  expect(await signIn(two), "another address").toContain(WRONG);
});

test.describe("without JavaScript", () => {
  test.use({ javaScriptEnabled: false });

  test("021 R8: forms posted before JavaScript loads are limited", async ({
    page,
  }) => {
    const email = `nobody-${rand()}@example.com`;
    await page.goto("/login");
    const alert = page.getByRole("main").getByRole("alert");
    for (let i = 1; i <= 11; i++) {
      await page.getByLabel("Email").fill(email);
      await page.getByLabel("Password").fill(PASSWORD);
      await page.getByRole("button", { name: "Sign in" }).click();
      await expect(alert, `attempt ${i}`).toHaveText(
        i <= 10 ? WRONG : TOO_MANY
      );
    }
    await expect(page.getByLabel("Email")).toHaveValue(email);
    await expect(page.getByLabel("Password")).toHaveValue("");
  });
});
