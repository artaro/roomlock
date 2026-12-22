import { type BrowserContext, expect, type Page, test } from "@playwright/test";

import { apiCalls, utcDay } from "./helpers";

// Spec 011 PRs 2 and 3: Reserve, checkout, the trip page, cancelling and My trips against the fake API
// (e2e/mock-api.ts). The email's first word picks the fake API's behaviour;
// a random tail keeps each test's account, holds and calls its own.
const PASSWORD = "correct horse battery";
const rand = () => Math.random().toString(36).slice(2, 10);
const email = (kind = "user") => `${kind}-${rand()}@example.com`;

const MONTHS = "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split(" ");
/** "23 Dec 2026" for a YYYY-MM-DD string, as the pages write it. */
const dayText = (iso: string) => {
  const [y, m, d] = iso.split("-").map(Number);
  return `${d} ${MONTHS[m - 1]} ${y}`;
};
/** "24 Dec – 27 Dec 2026", or with both years when they differ. */
const stayLabelText = (a: string, b: string) =>
  a.slice(0, 4) === b.slice(0, 4)
    ? `${dayText(a).slice(0, -5)} – ${dayText(b)}`
    : `${dayText(a)} – ${dayText(b)}`;

const CHECK_IN = utcDay(14);
const CHECK_OUT = utcDay(16);
const STAY = `checkIn=${CHECK_IN}&checkOut=${CHECK_OUT}&guests=2`;
const HOTEL = `/hotels/1?${STAY}`;
const CHECKOUT = /\/checkout\/(\d+)$/;
const TRIP = /\/trips\/(\d+)$/;
const ENDED = "Your hold on this room ended.";
const LOST_TOUCH =
  "We lost touch with the payment service, so we don't know yet if you paid. Check My trips before paying again.";

async function signIn(page: Page, kind = "user") {
  const address = email(kind);
  await page.goto("/login");
  await page.getByLabel("Email").fill(address);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
  return address;
}

/** Reserves the Garden Double (฿6,336 for 2 nights) and returns the hold id. */
async function reserve(page: Page, hotel = HOTEL) {
  await page.goto(hotel);
  await page.getByRole("button", { name: "Reserve Garden Double" }).click();
  await expect(page).toHaveURL(CHECKOUT);
  return CHECKOUT.exec(page.url())![1];
}

async function pay(page: Page, card = "Payment succeeds") {
  await page.getByLabel(card).check();
  await page.getByRole("button", { name: /^Pay ฿/ }).click();
}

/** The page's own alerts, not Next's route announcer. */
const alert = (page: Page) => page.getByRole("main").getByRole("alert");

const payKey = (page: Page) =>
  page.locator('input[name="idempotencyKey"]').inputValue();

const bookingCalls = async (address: string) =>
  (await apiCalls({ email: address })).filter(
    (c) => c.path === "/bookings" && c.method === "POST"
  );

/** A second tab in the same browser, signed in as the same guest. */
async function secondTab(context: BrowserContext, url: string) {
  const other = await context.newPage();
  await other.goto(url);
  return other;
}

test.describe("011 R7", () => {
  test("011 R7: booking pages redirect to sign in", async ({
    page,
    context,
  }) => {
    for (const path of ["/checkout/123", "/trips/45", "/trips"]) {
      await page.goto(path);
      await expect(page).toHaveURL(`/login?next=${encodeURIComponent(path)}`);
    }
    // A well-formed cookie the API doesn't know: its 401 redirects too.
    await context.addCookies([
      {
        name: "roomlock_session",
        value: `stale${rand()}`.padEnd(43, "x"),
        domain: "localhost",
        path: "/",
      },
    ]);
    for (const path of ["/checkout/124", "/trips/46", "/trips"]) {
      await page.goto(path);
      await expect(page).toHaveURL(`/login?next=${encodeURIComponent(path)}`);
      await expect(page.getByText("Pay ฿")).toHaveCount(0);
    }
  });
});

test.describe("011 R8", () => {
  test("011 R8: Reserve holds and opens checkout", async ({ page }) => {
    const address = await signIn(page);
    await page.goto(HOTEL);
    const key = await page
      .locator('form:has(button[aria-label="Reserve Garden Double"])')
      .locator('input[name="idempotencyKey"]')
      .inputValue();
    expect(key).toMatch(/^[\da-f-]{36}$/);
    await page.getByRole("button", { name: "Reserve Garden Double" }).click();
    await expect(page).toHaveURL(CHECKOUT);
    await expect(
      page.getByRole("heading", { name: "Pay for your room" })
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Pay ฿6,336" })
    ).toBeVisible();
    const holds = (await apiCalls({ email: address })).filter(
      (c) => c.path === "/holds"
    );
    expect(holds.map((c) => c.key)).toEqual([key]);
  });

  test("011 R8: Reserve signed out goes to sign in with the stay", async ({
    page,
  }) => {
    await page.goto(HOTEL);
    await page.getByRole("button", { name: "Reserve Garden Double" }).click();
    await expect(page).toHaveURL(`/login?next=${encodeURIComponent(HOTEL)}`);
    // Signing in comes back to the same hotel and stay.
    await page.getByLabel("Email").fill(email());
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page).toHaveURL(HOTEL);
  });

  test("011 R8: Reserve error messages", async ({ page, context }) => {
    const cases: [string, string][] = [
      [
        "full",
        "You already have 5 rooms on hold. Pay for one or wait: holds end by themselves after 10 minutes.",
      ],
      ["toomany", "This room fits fewer guests."],
      ["past", "These dates have passed. Choose new dates."],
      ["holderror", "We couldn't reserve this room. Please try again."],
    ];
    for (const [kind, message] of cases) {
      await context.clearCookies();
      await signIn(page, kind);
      await page.goto(HOTEL);
      await page.getByRole("button", { name: "Reserve Garden Double" }).click();
      await expect(alert(page)).toHaveText(message);
      // The row stays as it was, on the same page.
      await expect(page).toHaveURL(HOTEL);
      await expect(
        page.getByRole("button", { name: "Reserve Garden Double" })
      ).toBeEnabled();
    }
  });

  test("011 R8: taken room shows the notice and sold out", async ({ page }) => {
    await signIn(page, "taken");
    // A check-in day of its own, so only this test's room is sold out: the mock
    // API is shared, and the other tests stay within 32 days.
    const day = 40 + Math.floor(Math.random() * 280);
    const stay = `checkIn=${utcDay(day)}&checkOut=${utcDay(day + 2)}&guests=2`;
    await page.goto(`/hotels/1?${stay}`);
    await page.getByRole("button", { name: "Reserve Garden Double" }).click();
    await expect(page).toHaveURL(`/hotels/1?${stay}&notice=taken`);
    await expect(alert(page)).toHaveText(
      "Someone just took the last room of that type. Choose another room or other dates."
    );
    await expect(
      page.getByRole("button", { name: "Reserve Garden Double" })
    ).toHaveCount(0);
    await expect(page.getByText("Sold out for these dates")).toHaveCount(2);
    // Only exactly one notice=taken shows it.
    for (const q of ["&notice=taken&notice=taken", "&notice=other"]) {
      await page.goto(`/hotels/1?${stay}${q}`);
      await expect(page.getByText("Choose another room")).toHaveCount(0);
    }
  });

  test("011 R8: double submit sends one key", async ({ page }) => {
    const address = await signIn(page);
    await page.goto(HOTEL);
    let sent: { headers: Record<string, string>; body: Buffer } | undefined;
    page.on("request", (r) => {
      if (r.method() === "POST" && r.url().includes("/hotels/1"))
        sent = { headers: r.headers(), body: r.postDataBuffer()! };
    });
    const holdId = await reserve(page);
    // The same form sent again before the page re-renders: same key, same hold.
    const again = await page.request.post(HOTEL, {
      headers: sent!.headers,
      data: sent!.body,
      maxRedirects: 0,
    });
    expect(again.status()).toBe(303);
    expect(again.headers()["x-action-redirect"]).toContain(
      `/checkout/${holdId}`
    );
    const keys = (await apiCalls({ email: address }))
      .filter((c) => c.path === "/holds")
      .map((c) => c.key);
    expect(keys).toHaveLength(2);
    expect(keys[1]).toBe(keys[0]);
  });
});

test.describe("011 R9", () => {
  test("011 R9: checkout shows the active hold", async ({ page }) => {
    await signIn(page);
    await reserve(page);
    await expect(
      page.getByRole("link", { name: "Riverside Teak House" })
    ).toHaveAttribute("href", HOTEL);
    await expect(page.getByText("Garden Double")).toBeVisible();
    await expect(page.getByText("Free cancellation")).toBeVisible();
    await expect(page.getByText(/· 2 nights · 2 guests$/)).toBeVisible();
    await expect(page.getByText("฿6,336", { exact: true })).toBeVisible();
    await expect(page.getByRole("timer")).toHaveText(/^(10:00|9:\d\d)$/);
    await expect(
      page.getByRole("radio", { name: "Payment succeeds" })
    ).toBeChecked();
    await expect(
      page.getByRole("button", { name: "Let this room go" })
    ).toBeVisible();
  });

  test("011 R9: expired, released and unknown holds", async ({
    page,
    context,
  }) => {
    for (const [kind, title] of [
      ["lapsed", ENDED],
      ["stale", ENDED],
      ["freed", "You let this room go."],
    ]) {
      await context.clearCookies();
      await signIn(page, kind);
      await reserve(page);
      await expect(page.getByRole("heading", { name: title })).toBeVisible();
      await expect(page.getByText("You weren't charged.")).toBeVisible();
      await expect(
        page.getByRole("link", { name: "Choose dates again" })
      ).toHaveAttribute("href", HOTEL);
      await expect(page.getByRole("button", { name: /^Pay/ })).toHaveCount(0);
    }
    await page.goto("/checkout/999999");
    await expect(
      page.getByRole("heading", { name: "We couldn't find this hold" })
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Back to search" })
    ).toHaveAttribute("href", "/");
    await page.goto("/checkout/500");
    await expect(
      page.getByRole("heading", { name: "We couldn't load this checkout" })
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Try again" })).toHaveAttribute(
      "href",
      "/checkout/500"
    );
  });

  test("011 R9: booked hold redirects to its trip", async ({ page }) => {
    await signIn(page);
    const holdId = await reserve(page);
    await pay(page);
    await expect(page).toHaveURL(TRIP);
    const trip = page.url();
    await page.goto(`/checkout/${holdId}`);
    await expect(page).toHaveURL(trip);
  });

  test("011 R9: bad hold id is not found without a call", async ({ page }) => {
    for (const id of ["abc", "0", "01", "9223372036854775808", "1.5"]) {
      await page.goto(`/checkout/${id}`);
      await expect(page).toHaveURL(`/checkout/${id}`);
      await expect(
        page.getByRole("heading", { name: "Page not found" })
      ).toBeVisible();
    }
    const calls = await apiCalls({ path: "/holds/9223372036854775808" });
    expect(calls).toEqual([]);
    // The largest int64 passes here, and the API's 400 on id is not found too.
    await signIn(page);
    await page.goto("/checkout/9223372036854775807");
    await expect(
      page.getByRole("heading", { name: "Page not found" })
    ).toBeVisible();
  });

  test("011 R9: booked hold lookup failure", async ({ page }) => {
    await signIn(page, "listerror");
    const holdId = await reserve(page);
    await pay(page);
    await expect(page).toHaveURL(TRIP);
    await page.goto(`/checkout/${holdId}`);
    await expect(
      page.getByRole("heading", {
        name: "This hold has already been paid for.",
      })
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Go to My trips" })
    ).toHaveAttribute("href", "/trips");
  });
});

test.describe("011 R10", () => {
  test("011 R10: countdown ignores a wrong browser clock", async ({ page }) => {
    // The visitor's clock is an hour fast; the countdown still starts near 10:00.
    await page.clock.install({ time: new Date(Date.now() + 3_600_000) });
    await signIn(page);
    await reserve(page);
    await expect(page.getByRole("timer")).toHaveText(/^(10:00|9:\d\d)$/);
    await expect(page.getByRole("button", { name: /^Pay/ })).toBeVisible();
  });

  test("011 R10: at zero the form is replaced without a request", async ({
    page,
  }) => {
    await page.clock.install();
    await signIn(page);
    await reserve(page);
    const live = page.locator('[aria-live="polite"]');
    await page.clock.fastForward("05:00");
    await expect(live).toHaveText("5 minutes left to pay");
    await page.clock.fastForward("04:00");
    await expect(live).toHaveText("1 minute left to pay");
    const requests: string[] = [];
    // Link prefetches of the new "Choose dates again" link don't count.
    page.on("request", (r) => {
      if (!r.headers()["next-router-prefetch"]) requests.push(r.url());
    });
    await page.clock.fastForward("01:01");
    await expect(page.getByRole("heading", { name: ENDED })).toBeVisible();
    await expect(live).toHaveText(ENDED);
    await expect(page.getByRole("button", { name: /^Pay/ })).toHaveCount(0);
    await expect(page.getByRole("timer")).toHaveCount(0);
    expect(requests).toEqual([]);
  });
});

test.describe("011 R10 stop", () => {
  test("011 R10: a hold ended by the server stops the countdown", async ({
    page,
    context,
  }) => {
    await page.clock.install();
    await signIn(page);
    const holdId = await reserve(page);
    const other = await secondTab(context, `/checkout/${holdId}`);
    await other.getByRole("button", { name: "Let this room go" }).click();
    await expect(other).toHaveURL(HOTEL);
    await pay(page);
    await expect(page.getByRole("heading", { name: ENDED })).toBeVisible();
    // Nothing more is announced on a checkout that has already ended.
    await page.clock.fastForward("05:00");
    await page.clock.fastForward("05:00");
    await expect(page.locator('[aria-live="polite"]')).toHaveText("");
  });
});

test.describe("011 R12 time up", () => {
  test("011 R12: time running out never hides an unknown payment", async ({
    page,
  }) => {
    // A payment the bank is still answering when the countdown reaches 0.
    await page.clock.install();
    const address = await signIn(page, "slowpay");
    await reserve(page);
    await page.clock.fastForward("09:57");
    await pay(page);
    await expect(page.getByRole("button", { name: "Paying…" })).toBeDisabled();
    await page.clock.fastForward("00:05");
    await expect(page.getByRole("button", { name: "Paying…" })).toBeVisible();
    await expect(page.getByText("You weren't charged.")).toHaveCount(0);
    await expect(page).toHaveURL(TRIP, { timeout: 15_000 });
    expect(await bookingCalls(address)).toHaveLength(1);
  });

  test("011 R12: lost touch stays after the time is up", async ({ page }) => {
    await page.clock.install();
    await signIn(page, "lost");
    await reserve(page);
    await pay(page);
    await expect(alert(page)).toHaveText(LOST_TOUCH);
    await page.clock.fastForward("10:01");
    await expect(
      page.getByRole("heading", { name: "The time to pay is up." })
    ).toBeVisible();
    await expect(alert(page)).toHaveText(LOST_TOUCH);
    await expect(page.getByText("You weren't charged.")).toHaveCount(0);
    await expect(page.getByRole("button", { name: /^Pay/ })).toHaveCount(0);
    await expect(page.locator('[aria-live="polite"]')).not.toHaveText(ENDED);
  });
});

test.describe("011 R11", () => {
  test("011 R11: pay redirects to the trip", async ({ page }) => {
    const address = await signIn(page);
    await reserve(page);
    const key = await payKey(page);
    await pay(page);
    await expect(page).toHaveURL(TRIP);
    await expect(
      page.getByRole("heading", { name: "You're booked" })
    ).toBeVisible();
    const calls = await bookingCalls(address);
    expect(calls.map((c) => [c.key, c.paymentMethod])).toEqual([
      [key, "pm_card_ok"],
    ]);
  });

  test("011 R11: declined shows the message and a new key", async ({
    page,
  }) => {
    const address = await signIn(page);
    await reserve(page);
    const first = await payKey(page);
    await pay(page, "Card declined");
    await expect(alert(page)).toHaveText("The card was declined.");
    await expect(page.getByRole("timer")).toBeVisible();
    const second = await payKey(page);
    expect(second).not.toBe(first);
    await pay(page, "Not enough money");
    await expect(alert(page)).toHaveText("The card has insufficient funds.");
    await pay(page, "Payment succeeds");
    await expect(page).toHaveURL(TRIP);
    const keys = (await bookingCalls(address)).map((c) => c.key);
    expect(keys).toHaveLength(3);
    expect(new Set(keys).size).toBe(3);
  });

  test("011 R11: payment conflicts", async ({ page, context }) => {
    // Too many upcoming trips.
    await signIn(page, "busy");
    await reserve(page);
    await pay(page);
    await expect(alert(page)).toHaveText(
      "You already have 10 upcoming trips, the most one account can have."
    );

    // Let go in another tab, then pay here: the hold is no longer active.
    await context.clearCookies();
    await signIn(page);
    let holdId = await reserve(page);
    const other = await secondTab(context, `/checkout/${holdId}`);
    await other.getByRole("button", { name: "Let this room go" }).click();
    await expect(other).toHaveURL(HOTEL);
    await pay(page);
    await expect(page.getByRole("heading", { name: ENDED })).toBeVisible();

    // Paid in another tab, then pay here: the checkout leads to that trip.
    holdId = await reserve(page);
    await other.goto(`/checkout/${holdId}`);
    await pay(other);
    await expect(other).toHaveURL(TRIP);
    await pay(page);
    await expect(page).toHaveURL(other.url());

    // The same key with another card: the API refuses, and the page says check My trips.
    await reserve(page);
    const first = await payKey(page);
    await pay(page, "Card declined");
    await expect(alert(page)).toHaveText("The card was declined.");
    // Send the next attempt with the first key, as a stale form would.
    const second = await payKey(page);
    await page.route(/\/checkout\//, (route) => {
      const body = route.request().postData();
      if (route.request().method() !== "POST" || !body?.includes(second))
        return route.continue();
      return route.continue({ postData: body.replace(second, first) });
    });
    await pay(page, "Payment succeeds");
    await expect(alert(page)).toHaveText(LOST_TOUCH);
  });

  test("011 R11: only the five test cards are accepted", async ({ page }) => {
    const address = await signIn(page);
    await reserve(page);
    await expect(page.getByRole("radio")).toHaveCount(5);
    await page
      .getByRole("radio", { name: "Payment succeeds" })
      .evaluate((el) => ((el as HTMLInputElement).value = "pm_card_evil"));
    await pay(page);
    await expect(alert(page)).toHaveText(LOST_TOUCH);
    expect(await bookingCalls(address)).toEqual([]);
  });
});

test.describe("011 R12", () => {
  test("011 R12: pay retries once with the same key", async ({ page }) => {
    // The first answer is lost after the booking was made; the retry finds it.
    const address = await signIn(page, "flaky");
    await reserve(page);
    const key = await payKey(page);
    await pay(page);
    await expect(page).toHaveURL(TRIP);
    await expect(
      page.getByRole("heading", { name: "You're booked" })
    ).toBeVisible();
    expect((await bookingCalls(address)).map((c) => c.key)).toEqual([key, key]);
  });

  test("011 R12: a 6 second payment is not cut off", async ({ page }) => {
    // Longer than API_TIMEOUT_MS (4 s in these tests), shorter than 10 s.
    const address = await signIn(page, "slowpay");
    await reserve(page);
    await pay(page);
    await expect(page.getByRole("button", { name: "Paying…" })).toBeDisabled();
    await expect(page).toHaveURL(TRIP, { timeout: 15_000 });
    expect(await bookingCalls(address)).toHaveLength(1);
  });

  test("011 R12: lost touch keeps the key", async ({ page }) => {
    const address = await signIn(page, "lost");
    await reserve(page);
    const key = await payKey(page);
    await pay(page);
    await expect(alert(page)).toHaveText(LOST_TOUCH);
    await expect(
      alert(page).getByRole("link", { name: "My trips" })
    ).toHaveAttribute("href", "/trips");
    expect(await payKey(page)).toBe(key);
    await pay(page);
    // The message is already there, so wait for the second attempt's calls.
    await expect
      .poll(async () => (await bookingCalls(address)).map((c) => c.key))
      .toEqual([key, key, key, key]);
    await expect(page.getByRole("button", { name: /^Pay ฿/ })).toBeEnabled();
    await expect(alert(page)).toHaveText(LOST_TOUCH);
    await expect(page.getByText(/failed|didn't go through/)).toHaveCount(0);
  });
});

test.describe("011 R12 card", () => {
  test("011 R12: a retry keeps the chosen card with the key", async ({
    page,
  }) => {
    const address = await signIn(page, "lost");
    await reserve(page);
    await pay(page, "Bank answers too late");
    await expect(alert(page)).toHaveText(LOST_TOUCH);
    await expect(
      page.getByRole("radio", { name: "Bank answers too late" })
    ).toBeChecked();
    await page.getByRole("button", { name: /^Pay ฿/ }).click();
    await expect.poll(async () => (await bookingCalls(address)).length).toBe(4);
    const calls = await bookingCalls(address);
    expect(new Set(calls.map((c) => c.key)).size).toBe(1);
    expect(new Set(calls.map((c) => c.paymentMethod))).toEqual(
      new Set(["pm_card_timeout"])
    );
  });
});

test.describe("011 R13", () => {
  test("011 R13: let the room go returns to the hotel", async ({ page }) => {
    await signIn(page);
    const holdId = await reserve(page);
    await page.getByRole("button", { name: "Let this room go" }).click();
    await expect(page).toHaveURL(HOTEL);
    await page.goto(`/checkout/${holdId}`);
    await expect(
      page.getByRole("heading", { name: "You let this room go." })
    ).toBeVisible();
  });

  test("011 R13: release conflicts", async ({ page, context }) => {
    await signIn(page, "releaseerror");
    await reserve(page);
    await page.getByRole("button", { name: "Let this room go" }).click();
    await expect(alert(page)).toHaveText(
      "We couldn't let the room go. Please try again."
    );
    await expect(page.getByRole("button", { name: /^Pay/ })).toBeVisible();

    await context.clearCookies();
    await signIn(page);
    // Already let go in another tab: back to the hotel all the same.
    let holdId = await reserve(page);
    const other = await secondTab(context, `/checkout/${holdId}`);
    await other.getByRole("button", { name: "Let this room go" }).click();
    await expect(other).toHaveURL(HOTEL);
    await page.getByRole("button", { name: "Let this room go" }).click();
    await expect(page).toHaveURL(HOTEL);
    // Paid in another tab: the checkout leads to the trip.
    holdId = await reserve(page);
    await other.goto(`/checkout/${holdId}`);
    await pay(other);
    await expect(other).toHaveURL(TRIP);
    await page.getByRole("button", { name: "Let this room go" }).click();
    await expect(page).toHaveURL(other.url());
  });
});

test.describe("011 R14", () => {
  test("011 R14: trip states", async ({ page }) => {
    await signIn(page);
    const states: [number, string, string, string | null][] = [
      [501, "Confirmed", "You're booked", null],
      [
        502,
        "Confirming payment",
        "Confirming your payment",
        "The bank hasn't answered yet. This usually takes under a minute, and you won't be charged twice.",
      ],
      [
        503,
        "Payment failed",
        "Your payment didn't go through",
        "The card was declined.",
      ],
      [
        504,
        "Payment failed",
        "Your payment didn't go through",
        "The payment could not be completed. No money was taken.",
      ],
      [
        505,
        "Cancelled",
        "Booking cancelled",
        "Your refund of ฿6,336 is on its way.",
      ],
      [506, "Cancelled", "Booking cancelled", "Refunded ฿6,336."],
      [
        507,
        "Cancelled",
        "Booking cancelled",
        "No refund: this room didn't have free cancellation.",
      ],
    ];
    for (const [id, badge, heading, line] of states) {
      await page.goto(`/trips/${id}`);
      await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
      const hotel = page.getByRole("link", { name: "Riverside Teak House" });
      await expect(hotel).toHaveAttribute("href", "/hotels/1");
      // The badge sits next to the hotel name.
      await expect(hotel.locator("xpath=..")).toContainText(badge);
      if (line) await expect(page.getByText(line)).toBeVisible();
    }
    await page.goto("/trips/503");
    await expect(
      page.getByRole("link", { name: "Choose dates again" })
    ).toHaveAttribute(
      "href",
      `/hotels/1?checkIn=${utcDay(30)}&checkOut=${utcDay(32)}&guests=2`
    );
    // A free stay cancelled without a refund says nothing about money.
    await page.goto("/trips/508");
    await expect(page.getByText(/refund/i)).toHaveCount(0);
    await page.goto("/trips/404404");
    await expect(
      page.getByRole("heading", { name: "We couldn't find this trip" })
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Go to My trips" })
    ).toHaveAttribute("href", "/trips");
    await page.goto("/trips/500");
    await expect(
      page.getByRole("heading", { name: "We couldn't load this trip" })
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Try again" })).toHaveAttribute(
      "href",
      "/trips/500"
    );
  });

  test("011 R14: pending polls until confirmed", async ({ page }) => {
    // The fake bank answers after 5 s; the page refreshes every 3 s.
    const address = await signIn(page);
    await reserve(page);
    await pay(page, "Bank answers too late");
    await expect(page).toHaveURL(TRIP);
    await expect(
      page.getByRole("heading", { name: "Confirming your payment" })
    ).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "You're booked" })
    ).toBeVisible({ timeout: 15_000 });
    const id = TRIP.exec(page.url())![1];
    const polls = async () =>
      (await apiCalls({ email: address })).filter(
        (c) => c.path === `/bookings/${id}`
      ).length;
    // It polled, and the confirmed page has no poller left to poll again.
    expect(await polls()).toBeGreaterThanOrEqual(2);
    await expect(page.getByRole("status")).toHaveCount(0);
  });

  test("011 R14: polling stops after six minutes", async ({ page }) => {
    await page.clock.install();
    const address = await signIn(page);
    await page.goto("/trips/502");
    await expect(
      page.getByRole("heading", { name: "Confirming your payment" })
    ).toBeVisible();
    const polls = async () =>
      (await apiCalls({ email: address })).filter(
        (c) => c.path === "/bookings/502"
      ).length;
    await page.clock.runFor("00:03");
    await expect.poll(polls).toBe(2);
    await page.clock.runFor("06:00");
    await expect(
      page.getByText(
        "This is taking longer than usual. Check My trips later; you won't be charged twice."
      )
    ).toBeVisible();
    // The first render, then every 3 s to 60 s (20) and every 15 s to 345 s (19).
    await expect.poll(polls).toBe(40);
    // Five more minutes add nothing: no timer is left.
    await page.clock.runFor("05:00");
    await expect(page.getByRole("button", { name: "Sign out" })).toBeVisible();
    expect(await polls()).toBe(40);
  });

  test("011 R14: bad trip id is not found without a call", async ({ page }) => {
    for (const id of ["abc", "0", "9223372036854775808"]) {
      await page.goto(`/trips/${id}`);
      await expect(page).toHaveURL(`/trips/${id}`);
      await expect(
        page.getByRole("heading", { name: "Page not found" })
      ).toBeVisible();
    }
    expect(await apiCalls({ path: "/bookings/9223372036854775808" })).toEqual(
      []
    );
    await signIn(page);
    await page.goto("/trips/9223372036854775807");
    await expect(
      page.getByRole("heading", { name: "Page not found" })
    ).toBeVisible();
  });
});

test.describe("011 R18", () => {
  test("011 R18: booking pages are no-store and never show the token", async ({
    page,
    context,
  }) => {
    const seen: string[] = [];
    page.on("console", (m) => seen.push(m.text()));
    page.on("response", async (r) => {
      const type = r.request().resourceType();
      if (type === "document" || type === "fetch")
        seen.push(r.url(), await r.text().catch(() => ""));
    });
    await signIn(page);
    const token = (await context.cookies()).find(
      (c) => c.name === "roomlock_session"
    )!.value;
    const holdId = await reserve(page);
    await pay(page, "Card declined");
    await expect(alert(page)).toHaveText("The card was declined.");
    await pay(page);
    await expect(page).toHaveURL(TRIP);
    await page.goto("/trips");
    await expect(page.getByRole("heading", { name: "My trips" })).toBeVisible();
    for (const path of [`/checkout/${holdId}`, "/trips/501", "/trips"]) {
      const res = await page.request.get(path, { maxRedirects: 0 });
      expect(res.headers()["cache-control"], path).toContain("no-store");
    }
    expect(seen.length).toBeGreaterThan(6);
    expect(seen.filter((s) => s.includes(token))).toEqual([]);
  });
});

test.describe("011 R21", () => {
  test("011 R21: booking pages make no request to another origin", async ({
    page,
    baseURL,
  }) => {
    const foreign: string[] = [];
    page.on("request", (r) => {
      const url = new URL(r.url());
      if (
        url.protocol.startsWith("http") &&
        url.origin !== new URL(baseURL!).origin
      )
        foreign.push(r.url());
    });
    await signIn(page);
    await reserve(page);
    await pay(page, "Bank answers too late");
    await expect(
      page.getByRole("heading", { name: "You're booked" })
    ).toBeVisible({ timeout: 15_000 });
    for (const id of [503, 505]) await page.goto(`/trips/${id}`);
    await page.goto("/trips");
    await expect(page.getByRole("main").getByRole("listitem")).toHaveCount(1);
    expect(foreign).toEqual([]);
  });
});

const cancelCalls = async (address: string, id: number | string) =>
  (await apiCalls({ email: address })).filter(
    (c) => c.path === `/bookings/${id}/cancel`
  );

test.describe("011 R15", () => {
  test("011 R15: cancel with refund", async ({ page }) => {
    await signIn(page);
    await page.goto("/trips/501");
    await expect(
      page.getByText(
        `Free cancellation until 23:59 UTC on ${dayText(utcDay(29))}.`
      )
    ).toBeVisible();
    await page.getByRole("button", { name: "Cancel booking" }).click();
    const dialog = page.getByRole("dialog", { name: "Cancel this booking?" });
    await expect(dialog).toContainText("You'll get ฿6,336 back.");
    await dialog.getByRole("button", { name: "Cancel booking" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "Booking cancelled" })
    ).toBeVisible();
    await expect(
      page.getByText("Your refund of ฿6,336 is on its way.")
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Cancel booking" })
    ).toHaveCount(0);

    // No free cancellation: the dialog says no money comes back.
    await page.goto("/trips/510");
    await expect(
      page.getByText("This room doesn't have free cancellation.")
    ).toBeVisible();
    await page.getByRole("button", { name: "Cancel booking" }).click();
    await expect(page.getByRole("dialog")).toContainText(
      "You won't get money back for this room."
    );
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Cancel booking" })
      .click();
    await expect(
      page.getByText("No refund: this room didn't have free cancellation.")
    ).toBeVisible();
  });

  test("011 R15: cancel dialog keeps the booking", async ({ page }) => {
    const address = await signIn(page);
    await page.goto("/trips/501");
    const open = page.getByRole("button", { name: "Cancel booking" });
    await open.click();
    await page.getByRole("button", { name: "Keep booking" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(open).toBeFocused();
    await open.click();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "You're booked" })
    ).toBeVisible();
    expect(await cancelCalls(address, 501)).toEqual([]);
  });

  test("011 R15: no cancel on check-in day", async ({ page }) => {
    await signIn(page);
    await page.goto("/trips/509");
    await expect(
      page.getByText(
        "Check-in day has come, so this booking can't be cancelled."
      )
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Cancel booking" })
    ).toHaveCount(0);
  });

  test("011 R15: cancel conflicts", async ({ page, context }) => {
    const inDialog = async (kind: string, message: string) => {
      await context.clearCookies();
      await signIn(page, kind);
      await page.goto("/trips/501");
      await page.getByRole("button", { name: "Cancel booking" }).click();
      const dialog = page.getByRole("dialog");
      await dialog.getByRole("button", { name: "Cancel booking" }).click();
      await expect(dialog.getByRole("alert")).toHaveText(message);
      // Not shown as cancelled before the API says so.
      await dialog.getByRole("button", { name: "Keep booking" }).click();
      await expect(
        page.getByRole("heading", { name: "You're booked" })
      ).toBeVisible();
    };
    await inDialog(
      "closed",
      "Check-in day has come, so this booking can't be cancelled."
    );
    await inDialog(
      "cancelerror",
      "We couldn't cancel this booking. Please try again."
    );

    // Not cancellable any more: the page is rendered again and shows why.
    await context.clearCookies();
    await signIn(page, "notcancellable");
    await page.goto("/trips/501");
    await page.getByRole("button", { name: "Cancel booking" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Cancel booking" })
      .click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "You're booked" })
    ).toBeVisible();

    // A lost answer is retried once, at once: cancelling twice is harmless.
    await context.clearCookies();
    const address = await signIn(page, "flakycancel");
    await page.goto("/trips/501");
    await page.getByRole("button", { name: "Cancel booking" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Cancel booking" })
      .click();
    await expect(
      page.getByRole("heading", { name: "Booking cancelled" })
    ).toBeVisible();
    expect(await cancelCalls(address, 501)).toHaveLength(2);
  });
});

test.describe("011 R16", () => {
  test("011 R16: My trips lists in API order", async ({ page }) => {
    await signIn(page);
    await reserve(page);
    await pay(page);
    await expect(page).toHaveURL(TRIP);
    const first = TRIP.exec(page.url())![1];
    await reserve(
      page,
      `/hotels/1?checkIn=${utcDay(20)}&checkOut=${utcDay(22)}&guests=2`
    );
    await pay(page, "Card declined");
    await expect(alert(page)).toHaveText("The card was declined.");
    await pay(page, "Bank answers too late");
    await expect(page).toHaveURL(TRIP);
    const second = TRIP.exec(page.url())![1];
    await page.goto("/trips");
    const rows = page.getByRole("main").getByRole("listitem");
    // Newest first: the pending one, the declined one, then the first booking.
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(0).getByRole("link")).toHaveAttribute(
      "href",
      `/trips/${second}`
    );
    await expect(rows.nth(2).getByRole("link")).toHaveAttribute(
      "href",
      `/trips/${first}`
    );
    await expect(rows.nth(0)).toContainText("Confirming payment");
    await expect(rows.nth(1)).toContainText("Payment failed");
    await expect(rows.nth(2)).toContainText("Confirmed");
    await expect(rows.nth(2)).toContainText(
      `Riverside Teak HouseConfirmedGarden Double${stayLabelText(CHECK_IN, CHECK_OUT)} · 2 nights · 2 guests฿6,336`
    );
    await expect(page.getByText("Showing your 50")).toHaveCount(0);
  });

  test("011 R16: empty My trips", async ({ page }) => {
    await signIn(page);
    await page.goto("/trips");
    await expect(
      page.getByRole("heading", { name: "No trips yet" })
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Find a room" })
    ).toHaveAttribute("href", "/");
  });

  test("011 R16: fifty bookings note", async ({ page }) => {
    await signIn(page, "fifty");
    await page.goto("/trips");
    await expect(page.getByRole("main").getByRole("listitem")).toHaveCount(50);
    await expect(
      page.getByText("Showing your 50 most recent bookings.")
    ).toBeVisible();
  });

  test("011 R16: My trips error and sign in", async ({ page }) => {
    await page.goto("/trips");
    await expect(page).toHaveURL("/login?next=%2Ftrips");
    await signIn(page, "listerror");
    await page.goto("/trips");
    await expect(
      page.getByRole("heading", { name: "We couldn't load your trips" })
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "Try again" })).toHaveAttribute(
      "href",
      "/trips"
    );
  });
});
