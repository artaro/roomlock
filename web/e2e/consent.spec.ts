import { type BrowserContext, expect, type Page } from "@playwright/test";

import { apiCalls, searchUrl, test, utcDay } from "./helpers";
import { ALLOWED, visitorCookies, visitorId } from "./visitors";

// Spec 017, PR 5: nobody gets an ID before they allow it, and everyone can take
// it back. The fake API picks its answer from the visitor's ID (e2e/visitors.ts).
test.use({ viewport: { width: 1280, height: 800 } });

const HOTEL = `/hotels/31?checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`;
const QUESTION = "Can we count your visit?";
const banner = (page: Page) => page.getByRole("region", { name: QUESTION });
const press = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true }).click();
const cookieOf = async (context: BrowserContext, name: string) =>
  (await context.cookies()).find((c) => c.name === name);
const consentOf = async (context: BrowserContext) =>
  (await cookieOf(context, "roomlock_consent"))?.value;
const visitorOf = async (context: BrowserContext) =>
  (await cookieOf(context, "roomlock_visitor"))?.value;
const unlinked = async (visitor: string) =>
  (await apiCalls({ visitor })).filter((c) => c.method === "DELETE").length;

async function signIn(page: Page) {
  const email = `user-${crypto.randomUUID()}@example.com`;
  await page.goto("/login");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill("correct horse battery");
  await press(page, "Sign in");
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
  return email;
}

// ---- R21 ----

/** Cookie headers that allow nothing. */
const NOT_ALLOWED = [
  "",
  "roomlock_consent=",
  "roomlock_consent=no",
  "roomlock_consent=Allow",
  "roomlock_consent=allowed",
  'roomlock_consent="allow"',
  "roomlock_consent=true",
  "xroomlock_consent=allow",
  `${ALLOWED}; ${ALLOWED}`,
  `${ALLOWED}; roomlock_consent=no`,
];

test("017 R21: no ID without consent (page and exposure)", async ({
  playwright,
}) => {
  // Without a cookie jar, so that every request says exactly what it holds.
  const { baseURL, userAgent } = test.info().project.use;
  const visit = async (Cookie: string) => {
    const request = await playwright.request.newContext({ baseURL, userAgent });
    const id = visitorId("treatment");
    const withId = {
      Cookie: [Cookie, `roomlock_visitor=${id}`].filter(Boolean).join("; "),
    };
    const html = await (await request.get(HOTEL, { headers: withId })).text();
    expect(html).toContain("Garden Double");
    const exposure = await request.post("/exposures", {
      headers: withId,
      data: '{"experimentKey":"price-display","variant":"treatment"}',
    });
    // Without an ID: is one made?
    const made = [];
    for (const url of ["/search", HOTEL]) {
      const res = await request.get(url, { headers: { Cookie } });
      made.push(
        res.headersArray().filter((h) => /^set-cookie$/i.test(h.name)).length
      );
    }
    await request.dispose();
    return {
      variant: html.includes(">avg "),
      exposure: exposure.status(),
      sent: (await apiCalls({ visitor: id })).length,
      made,
    };
  };
  for (const Cookie of NOT_ALLOWED)
    expect(await visit(Cookie), Cookie).toEqual({
      variant: false,
      exposure: 400,
      sent: 0,
      made: [0, 0],
    });
  expect(await visit(ALLOWED)).toEqual({
    variant: true,
    exposure: 204,
    sent: 3,
    made: [1, 1],
  });
});

test("017 R21: no ID without consent (one that would be lost)", async ({
  request,
}) => {
  // After a Server Action's redirect, such as signing in, Next.js 15.5 asks for
  // the new page itself, with this header, and drops the answer's cookies.
  const made = async (headers: Record<string, string>) => {
    const res = await request.get(HOTEL, {
      headers: { Cookie: ALLOWED, ...headers },
    });
    return res.headers()["set-cookie"]?.startsWith("roomlock_visitor=");
  };
  expect(await made({ "X-Action-Redirect": HOTEL })).toBeUndefined();
  expect(await made({})).toBe(true);
});

test("017 R21: no ID without consent (booking)", async ({ page, context }) => {
  for (const consent of [undefined, "no", "allow"]) {
    await context.clearCookies();
    const email = await signIn(page);
    await page.goto(HOTEL);
    await press(page, "Reserve Garden Double");
    await expect(page).toHaveURL(/\/checkout\/\d+$/);
    const id = visitorId("treatment");
    const [choice, visitor] = visitorCookies(id);
    await context.addCookies([visitor]);
    if (consent) await context.addCookies([{ ...choice, value: consent }]);
    await page.getByLabel("Payment succeeds").check();
    await page.getByRole("button", { name: /^Pay ฿/ }).click();
    await expect(page).toHaveURL(/\/trips\/\d+$/);
    const paid = (await apiCalls({ email })).filter(
      (c) => c.path === "/bookings" && c.method === "POST"
    );
    expect(paid.map((c) => c.visitor)).toEqual([
      consent === "allow" ? id : undefined,
    ]);
  }
});

// ---- R22 ----

for (const javaScriptEnabled of [true, false])
  test.describe(
    javaScriptEnabled ? "with JavaScript" : "without JavaScript",
    () => {
      test.use({ javaScriptEnabled });
      // A long address, with letters outside ASCII, a repeated and an unknown field.
      const LONG = `/hotels/31?checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2&x=${encodeURIComponent("กรุงเทพ".repeat(12))}&x=2&notice=a%26b`;

      for (const [button, value] of [
        ["Allow", "allow"],
        ["No thanks", "no"],
      ])
        test(`017 R22: ask before counting (${button})`, async ({
          page,
          context,
          baseURL,
        }) => {
          for (const url of [searchUrl("Bangkok"), LONG]) {
            await context.clearCookies();
            await page.goto(url);
            await expect(banner(page)).toBeVisible();
            expect(await context.cookies()).toEqual([]);
            const before = Date.now() / 1000;
            await press(page, button);
            await expect(banner(page)).toHaveCount(0);
            expect(page.url()).toBe(baseURL + url);
            // Only "Allow" gives an ID, with the page that it leads back to.
            const visitor = await visitorOf(context);
            expect(!!visitor).toBe(value === "allow");
            const { expires, ...cookie } = (await cookieOf(
              context,
              "roomlock_consent"
            ))!;
            expect(cookie).toMatchObject({
              value,
              path: "/",
              httpOnly: true,
              sameSite: "Lax",
              secure: false,
            });
            const days = (expires - before) / 86_400;
            expect(days).toBeGreaterThan(179.9);
            expect(days).toBeLessThan(180.1);
            // It stays away, and the ID stays the same.
            await page.goto(HOTEL);
            await expect(page.getByRole("banner")).toBeVisible();
            await expect(banner(page)).toHaveCount(0);
            expect(await visitorOf(context)).toBe(visitor);
          }
        });
    }
  );

test("017 R22: ask before counting (in the page, both sides equal)", async ({
  page,
}) => {
  for (const url of [searchUrl("Bangkok"), HOTEL])
    for (const width of [320, 375, 640, 1280]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(url);
      const [header, box, main] = await Promise.all(
        [page.getByRole("banner"), banner(page), page.getByRole("main")].map(
          async (l) => (await l.boundingBox())!
        )
      );
      expect(box.y).toBe(header.y + header.height);
      expect(main.y).toBe(box.y + box.height);
      const looks = await banner(page)
        .getByRole("button")
        .evaluateAll((buttons) =>
          (buttons as HTMLElement[]).map((b) => ({
            name: b.textContent,
            size: [b.offsetWidth, b.offsetHeight],
            look: [b.className, getComputedStyle(b).cssText],
          }))
        );
      expect(looks.map((b) => b.name)).toEqual(["Allow", "No thanks"]);
      expect(looks[0].size).toEqual(looks[1].size);
      expect(looks[0].look).toEqual(looks[1].look);
      await expect(
        banner(page).getByRole("link", { name: "Privacy" })
      ).toHaveAttribute("href", "/privacy");
    }
});

test("017 R22: ask before counting (only where visitors count)", async ({
  page,
  playwright,
}) => {
  const { baseURL, userAgent } = test.info().project.use;
  const asks = async (url: string, headers: Record<string, string> = {}) => {
    const request = await playwright.request.newContext({ baseURL, userAgent });
    const html = await (await request.get(url, { headers })).text();
    await request.dispose();
    expect(html, url).toContain("</header>");
    return html.includes(QUESTION);
  };
  for (const url of ["/search", "/hotels/31", "/hotels/404"])
    expect(await asks(url), url).toBe(true);
  // A browser can't choose what the middleware tells the page.
  const forged = { "X-Roomlock-Counted-Page": "/search" };
  for (const url of ["/", "/login", "/privacy", "/design/mockups/search"]) {
    expect(await asks(url), url).toBe(false);
    expect(await asks(url, forged), url).toBe(false);
  }
  expect(await asks("/search", { "User-Agent": "SomeBot/1.0" })).toBe(false);
  // An ID from before the banner existed: still asked.
  const old = { Cookie: `roomlock_visitor=${visitorId("control")}` };
  expect(await asks("/search", old)).toBe(true);
  // Any other value is no choice yet.
  for (const Cookie of NOT_ALLOWED.filter((c) => c !== "roomlock_consent=no"))
    expect(await asks("/search", { Cookie }), Cookie).toBe(true);

  // Also not on a page that the browser kept from before the choice.
  await page.goto(searchUrl("Bangkok"));
  await expect(banner(page)).toBeVisible();
  await page
    .getByRole("link", { name: /^See rooms at / })
    .first()
    .click();
  await expect(page).toHaveURL(/\/hotels\//);
  await press(page, "No thanks");
  await expect(banner(page)).toHaveCount(0);
  // The first step back is the same hotel, from before the button's page load.
  await page.goBack();
  await expect(page.getByText("Garden Double").first()).toBeVisible();
  await expect(page).toHaveURL(/\/hotels\//);
  await expect(banner(page)).toHaveCount(0);
  await page.goBack();
  await expect(page).toHaveURL(/\/search/);
  await expect(page.getByText("hotels in Bangkok").first()).toBeVisible();
  await expect(banner(page)).toHaveCount(0);
});

test("017 R22: ask before counting (another site, a broken form)", async ({
  request,
  baseURL,
}) => {
  const FORM = { consent: "allow", page: "/search?city=Bangkok" };
  const type = "application/x-www-form-urlencoded";
  const send = async (
    data: string | Record<string, string>,
    headers: Record<string, string> = {}
  ) => {
    const res = await request.post("/consent", {
      headers: { Origin: baseURL!, "Content-Type": type, ...headers },
      data: new URLSearchParams(data).toString(),
      maxRedirects: 0,
    });
    const set = res.headersArray().filter((h) => /^set-cookie$/i.test(h.name));
    return {
      status: res.status(),
      to: res.headers()["location"],
      set: set.map((h) => h.value),
    };
  };
  const refused = (status: number) => ({ status, to: undefined, set: [] });
  const LINE =
    /^roomlock_consent=allow; Path=\/; Expires=[^;]+; Max-Age=15552000;( Secure;)? HttpOnly; SameSite=lax$/;

  const own = await send(FORM);
  expect(own).toEqual({
    status: 303,
    to: FORM.page,
    set: [expect.stringMatching(LINE)],
  });
  expect(own.set[0]).not.toContain("Secure");
  const https = await send(FORM, { "X-Forwarded-Proto": "https" });
  expect(https.set[0]).toMatch(/; Secure/);

  for (const Origin of [
    "https://evil.example",
    `${baseURL}.evil.example`,
    `https://evil.example/?${new URL(baseURL!).host}`,
    "null",
    "",
  ])
    expect(await send(FORM, { Origin }), Origin).toEqual(refused(403));

  for (const broken of [
    "",
    "page=%2Fsearch",
    "consent=",
    "consent=Allow",
    "consent=allow&consent=allow",
    "consent=allow&consent=no",
  ])
    expect(await send(broken), broken).toEqual(refused(400));
  expect(await send(FORM, { "Content-Type": "text/plain" })).toEqual(
    refused(400)
  );
  expect(await send({ ...FORM, x: "x".repeat(17_000) })).toEqual(refused(413));

  // It leads only to a page that shows the banner, and otherwise to /privacy.
  for (const page of ["/search", "/hotels/31?x=%E0%B8%81"])
    expect((await send({ ...FORM, page })).to, page).toBe(page);
  for (const page of [
    "",
    "//evil.example/search",
    "/\\evil.example",
    "https://evil.example/search",
    "/searching",
    "/login",
    "/search?x=\r\nSet-Cookie: a=b",
    "/hotels/ก",
  ])
    expect((await send({ ...FORM, page })).to, page).toBe("/privacy");
  expect((await send("consent=allow&page=/search&page=/search")).to).toBe(
    "/privacy"
  );
});

// ---- R23 ----

const ON = "Your visits count in our design tests.";
const OFF = "Your visits don't count in our design tests.";
const LEFT = "Your visits don't count, but our records still have your ID.";

for (const javaScriptEnabled of [true, false])
  test.describe(javaScriptEnabled ? "JavaScript on" : "JavaScript off", () => {
    test.use({ javaScriptEnabled });

    test("017 R23: change your mind", async ({ page, context }) => {
      await page.goto("/privacy");
      await expect(page.getByText(OFF)).toBeVisible();
      await press(page, "Count my visits");
      await expect(page.getByText(ON)).toBeVisible();
      expect(await consentOf(context)).toBe("allow");
      expect(await visitorOf(context)).toBeUndefined();

      // Off again, with an ID.
      const id = visitorId("treatment");
      await context.addCookies(visitorCookies(id));
      await page.reload();
      await expect(page.getByText(ON)).toBeVisible();
      expect(await page.content()).not.toContain(id);
      await press(page, "Stop counting my visits");
      await expect(page.getByText(OFF)).toBeVisible();
      expect(await consentOf(context)).toBe("no");
      expect(await visitorOf(context)).toBeUndefined();
      expect(await unlinked(id)).toBe(1);

      // An ID without a choice, from before the banner existed.
      const old = visitorId("control");
      await context.clearCookies();
      await context.addCookies([visitorCookies(old)[1]]);
      await page.reload();
      await expect(page.getByText(LEFT)).toBeVisible();
      expect(await page.content()).not.toContain(old);
      await press(page, "Remove my ID");
      await expect(page.getByText(OFF)).toBeVisible();
      expect(await consentOf(context)).toBe("no");
      expect(await visitorOf(context)).toBeUndefined();
      expect(await unlinked(old)).toBe(1);
    });

    test("017 R23: change your mind (the API fails, then works)", async ({
      page,
      context,
    }) => {
      const failed = page.getByText("We couldn't remove your ID.");
      const id = visitorId("stuck");
      await context.addCookies(visitorCookies(id));
      await page.goto("/privacy");
      await press(page, "Stop counting my visits");
      await expect(failed).toBeVisible();
      await expect(page.getByText(LEFT)).toBeVisible();
      // The choice holds, and the ID is still there to be removed.
      expect(await consentOf(context)).toBe("no");
      expect(await visitorOf(context)).toBe(id);
      await press(page, "Remove my ID");
      await expect(page.getByText(OFF)).toBeVisible();
      await expect(failed).toHaveCount(0);
      expect(await visitorOf(context)).toBeUndefined();
      expect(await unlinked(id)).toBe(2);
    });

    test("017 R23: change your mind (in the banner, with an ID)", async ({
      page,
      context,
    }) => {
      for (const kind of ["treatment", "stuck"] as const) {
        const id = visitorId(kind);
        await context.clearCookies();
        await context.addCookies([visitorCookies(id)[1]]);
        await page.goto(HOTEL);
        await press(page, "No thanks");
        await expect(banner(page)).toHaveCount(0);
        expect(await consentOf(context)).toBe("no");
        expect(await unlinked(id)).toBe(1);
        // When it failed, the site no longer uses the ID, and /privacy says so.
        const left = kind === "stuck";
        expect(await visitorOf(context)).toBe(left ? id : undefined);
        await page.goto("/privacy");
        await expect(page.getByText(left ? LEFT : OFF)).toBeVisible();
      }
    });
  });

test("017 R23: change your mind (what the page says)", async ({ page }) => {
  await page.goto("/privacy");
  const main = page.getByRole("main");
  for (const [what, howLong] of [
    ["Your account", "Until the site closes"],
    ["Your bookings", "Until the site closes"],
    ["keeps you signed in", "7 days"],
    ["a random ID in a cookie", "180 days"],
    ["Encrypted backups", "31 days"],
    ["The old database", "7 days"],
    ["Your internet address", "Only in memory"],
  ])
    await expect(
      main.locator("dl > div").filter({ hasText: what })
    ).toContainText(howLong);
  await expect(main).toContainText("They keep their time");
  // Nothing to complain about without an ID.
  await page.goto("/privacy?notice=failed");
  await expect(page.getByText(OFF)).toBeVisible();
  await expect(page.getByText("We couldn't remove your ID.")).toHaveCount(0);
});

test("017 R23: change your mind (several IDs)", async ({
  request,
  baseURL,
}) => {
  // Only an edited browser has them. All are unlinked, none twice.
  const [one, two] = [visitorId("control"), visitorId("treatment")];
  const res = await request.post("/consent", {
    headers: {
      Origin: baseURL!,
      Cookie: `roomlock_visitor=${one}; roomlock_visitor=${two}; roomlock_visitor=${one}; roomlock_visitor=x`,
    },
    form: { consent: "no" },
    maxRedirects: 0,
  });
  expect(res.status()).toBe(303);
  expect(res.headers()["location"]).toBe("/privacy");
  expect([await unlinked(one), await unlinked(two)]).toEqual([1, 1]);
});

test("017 R23: change your mind (more IDs than one press removes)", async ({
  request,
  baseURL,
}) => {
  const ids = Array.from({ length: 6 }, () => visitorId("control"));
  const res = await request.post("/consent", {
    headers: {
      Origin: baseURL!,
      Cookie: ids.map((id) => `roomlock_visitor=${id}`).join("; "),
    },
    form: { consent: "no" },
    maxRedirects: 0,
  });
  // One is left in the records, so the cookie stays and /privacy says so.
  expect(res.headers()["location"]).toBe("/privacy?notice=failed");
  expect(res.headers()["set-cookie"]).not.toContain("roomlock_visitor");
  expect(await Promise.all(ids.map(unlinked))).toEqual([1, 1, 1, 1, 1, 0]);
});

test("017 R23: change your mind (several IDs, one fails)", async ({
  request,
  baseURL,
}) => {
  const [works, fails] = [visitorId("control"), visitorId("stuck")];
  const headers = {
    Origin: baseURL!,
    Cookie: `roomlock_visitor=${works}; roomlock_visitor=${fails}`,
  };
  const stop = async () => {
    const res = await request.post("/consent", {
      headers,
      form: { consent: "no" },
      maxRedirects: 0,
    });
    const names = res
      .headersArray()
      .filter((h) => /^set-cookie$/i.test(h.name))
      .map((h) => h.value.split(";")[0])
      .sort();
    return [res.headers()["location"], ...names];
  };
  // The cookie stays until every ID is gone, and trying again repeats both.
  expect(await stop()).toEqual([
    "/privacy?notice=failed",
    "roomlock_consent=no",
  ]);
  expect(await stop()).toEqual([
    "/privacy",
    "roomlock_consent=no",
    "roomlock_visitor=",
  ]);
  expect([await unlinked(works), await unlinked(fails)]).toEqual([2, 2]);
});
