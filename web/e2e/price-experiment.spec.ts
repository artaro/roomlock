import {
  type APIRequestContext,
  type BrowserContext,
  expect,
  type Page,
} from "@playwright/test";

import { apiCalls, randomAddress, test, utcDay } from "./helpers";
import {
  ALLOWED,
  visitorCookies,
  visitorId,
  type VisitorKind,
} from "./visitors";

// Spec 016, PR 2: the visitor's ID, the two prices and the exposure, against
// the fake API. It picks its answer from the visitor's ID (e2e/visitors.ts).
test.use({ viewport: { width: 1280, height: 800 } });

const VISITOR =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
const hotel = (nights = 2, from = 14) =>
  `/hotels/31?checkIn=${utcDay(from)}&checkOut=${utcDay(from + nights)}&guests=2`;
const AVERAGE = /^avg ฿/;
const CONSENT = visitorCookies("").slice(0, 1);
const rooms = (page: Page) => page.locator("[data-slot=room-type-row]");
const cookie = (value: string) => ({
  Cookie: `${ALLOWED}; roomlock_visitor=${value}`,
});

async function visitAs(context: BrowserContext, kind: VisitorKind) {
  const id = visitorId(kind);
  await context.addCookies(visitorCookies(id));
  return id;
}

/** The Set-Cookie line of one response's visitor ID, if it has one. */
async function givenVisitor(
  request: APIRequestContext,
  url: string,
  headers: Record<string, string> = {}
) {
  const lines = (await request.get(url, { headers, maxRedirects: 0 }))
    .headersArray()
    .filter((h) => h.name.toLowerCase() === "set-cookie")
    .map((h) => h.value)
    .filter((v) => v.startsWith("roomlock_visitor="));
  expect(lines.length, url).toBeLessThanOrEqual(1);
  return lines[0] as string | undefined;
}

/** Records this page's own exposures, as sent. */
function watchExposures(page: Page) {
  const sent: unknown[] = [];
  page.on("request", (r) => {
    if (new URL(r.url()).pathname === "/exposures")
      sent.push(r.postDataJSON() as unknown);
  });
  return sent;
}
const recorded = async (visitor: string) =>
  (await apiCalls({ visitor })).filter((c) => c.path.endsWith("/exposures"));

// ---- R1: the visitor's ID ----

test("016 R1: a visitor gets one lasting ID", async ({ playwright, page }) => {
  // Without a cookie jar, so that every request says exactly what it holds.
  const get = async (url: string, headers: Record<string, string> = {}) => {
    const request = await playwright.request.newContext({
      baseURL: test.info().project.use.baseURL,
      userAgent: test.info().project.use.userAgent,
    });
    const line = await givenVisitor(request, url, {
      Cookie: ALLOWED,
      ...headers,
    });
    await request.dispose();
    return line;
  };
  const LINE =
    /^roomlock_visitor=([^;]+); Path=\/; Expires=[^;]+; Max-Age=15552000; HttpOnly; SameSite=lax$/;
  const seen = new Set<string>();
  for (const url of ["/search", "/search?city=Bangkok", "/hotels/1", hotel()]) {
    const line = await get(url);
    expect(line, url).toMatch(LINE);
    const id = LINE.exec(line!)![1];
    expect(id).toMatch(VISITOR);
    seen.add(id);
  }
  expect(seen.size).toBe(4);
  // Other pages set none.
  for (const url of ["/", "/hotels", "/searches", "/login", "/trips"])
    expect(await get(url), url).toBeUndefined();

  const valid = crypto.randomUUID();
  expect(await get(hotel(), cookie(valid))).toBeUndefined();
  const repeated = `${ALLOWED}; roomlock_visitor=x; roomlock_visitor=${valid}`;
  expect(await get(hotel(), { Cookie: repeated })).toBeUndefined();
  const malformed = [
    "",
    "x",
    `${valid}0`,
    `0${valid}`,
    valid.slice(1),
    "A" + valid.slice(1),
    valid.slice(0, 14) + "1" + valid.slice(15), // another UUID version
    valid.slice(0, 19) + "c" + valid.slice(20), // another UUID variant
    valid.replaceAll("-", ""),
    `%${valid.charCodeAt(0).toString(16)}${valid.slice(1)}`, // valid once decoded
    "a".repeat(3000),
  ];
  for (const value of malformed)
    expect(await get(hotel(), cookie(value)), value).toMatch(LINE);

  const https = { "X-Forwarded-Proto": "https" };
  expect(await get(hotel(), https)).toMatch(/; Secure/);
  expect(await get(hotel(), { "X-Forwarded-Proto": "http" })).toMatch(LINE);

  // A first visit: its page, its exposure and its cookie have the same ID.
  await page.context().addCookies(CONSENT);
  await page.goto(hotel());
  const id = (await page.context().cookies()).find(
    (c) => c.name === "roomlock_visitor"
  )!.value;
  expect(await apiCalls({ visitor: id })).toHaveLength(1);
  await page.evaluate(() =>
    fetch("/exposures", {
      method: "POST",
      body: '{"experimentKey":"price-display","variant":"control"}',
    })
  );
  expect(await apiCalls({ visitor: id })).toHaveLength(2);
  // The next pages keep it.
  await page.goto(hotel(3));
  await page.goto("/search");
  const later = (await page.context().cookies()).find(
    (c) => c.name === "roomlock_visitor"
  )!.value;
  expect(later).toBe(id);
});

test("016 R1: the new ID leaves the other cookies alone", async ({ page }) => {
  await page.context().addCookies(CONSENT);
  await page.goto("/login");
  await page
    .getByLabel("Email")
    .fill(`user-${crypto.randomUUID()}@example.com`);
  await page.getByLabel("Password").fill("correct horse battery");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
  // Its first page with an ID still knows who is signed in.
  await page.goto(hotel());
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
});

test("016 R1: bots get no ID", async ({ request, baseURL }) => {
  for (const agent of [
    "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
    "WhatsApp/2.23.20.0", // only in Next.js's list
    "SomeBOT/1.0",
    "a Crawler",
    "Spider",
    "Mozilla/5.0 HeadlessChrome/140.0.0.0 Safari/537.36",
    "", // no name at all
  ])
    for (const headers of [
      { "User-Agent": agent, Cookie: ALLOWED },
      { "User-Agent": agent, ...cookie("malformed") },
    ])
      expect(
        await givenVisitor(request, hotel(), headers),
        agent
      ).toBeUndefined();
  // Node's own client sends exactly the headers it is given.
  const { get } = await import("node:http");
  const missing = await new Promise<string[] | undefined>((resolve, reject) =>
    get(baseURL + hotel(), { headers: { Cookie: ALLOWED } }, (res) => {
      res.resume();
      resolve(res.headers["set-cookie"]);
    }).on("error", reject)
  );
  expect(missing).toBeUndefined();
});

// ---- R2: which variant ----

test("016 R2: the variant is in the first HTML", async ({ request }) => {
  const html = async (kind: VisitorKind) => {
    const id = visitorId(kind);
    const res = await request.get(hotel(), { headers: cookie(id) });
    // One question to the API, whatever the page does with the answer.
    expect((await apiCalls({ visitor: id })).map((c) => c.path)).toEqual([
      "/experiments/assignments",
    ]);
    return res.text();
  };
  const line = (body: string) => /<div class="([^"]*)">avg /.exec(body)?.[1];
  expect(line(await html("treatment"))).not.toContain("invisible");
  expect(line(await html("control"))).toContain("invisible");
  // Two are running: the first one in the API's order, which says control.
  expect(line(await html("two"))).toContain("invisible");
});

test("016 R2: unchanged page when in doubt", async ({ page, context }) => {
  // Every price is on screen, so an exposure would be sent if one could be.
  await page.setViewportSize({ width: 1280, height: 3000 });
  const layout = () =>
    rooms(page).evaluateAll((rows) =>
      rows.map((r) =>
        // The Reserve key is new on every page.
        r.outerHTML
          .replace(/value="[\da-f-]{36}"/, "")
          .replace(/ id="[^"]*"/g, "")
      )
    );
  const sent = watchExposures(page);
  const open = async (url: string) => {
    await page.goto(url, { waitUntil: "networkidle" });
    await expect(rooms(page)).toHaveCount(4);
    await expect(page.getByText(AVERAGE)).toHaveCount(0);
    return layout();
  };
  await context.addCookies(visitorCookies("x"));
  const today = await open(hotel()); // a visitor without an experiment
  for (const kind of ["other", "lookalike", "broken", "hanging"] as const) {
    await visitAs(context, kind);
    expect(await open(hotel()), kind).toEqual(today);
  }
  // In the treatment, but nothing to average: the API isn't even asked.
  const id = await visitAs(context, "treatment");
  await open(hotel(1));
  await open("/hotels/31?guests=2");
  await open(`/hotels/31?checkIn=${utcDay(16)}&checkOut=abc&guests=2`);
  await open(`/hotels/31?checkIn=${utcDay(16)}&checkOut=${utcDay(14)}`);
  expect(await apiCalls({ visitor: id })).toEqual([]);
  // Dates that the API refuses.
  await open(`/hotels/31?checkIn=${utcDay(-3)}&checkOut=${utcDay(-1)}`);
  // Two IDs are none.
  const other = visitorId("treatment");
  await context.clearCookies();
  await context.setExtraHTTPHeaders({
    Cookie: `${ALLOWED}; roomlock_visitor=${id}x; roomlock_visitor=${other}`,
  });
  expect(await open(hotel())).toEqual(today);
  expect(await apiCalls({ visitor: other })).toEqual([]);
  expect(sent).toEqual([]);
});

// ---- R3: the two prices ----

test("016 R3: both variants take the same space", async ({ browser }) => {
  const measure = async (kind: VisitorKind) => {
    const context = await browser.newContext({ reducedMotion: "reduce" });
    await visitAs(context, kind);
    const page = await context.newPage();
    const boxes: Record<string, unknown> = {};
    for (const nights of [2, 30]) {
      await page.goto(hotel(nights));
      await page.evaluate(() => document.fonts.ready);
      // The page streams its rooms in: until they show, they take no space.
      await expect(rooms(page).first()).toBeVisible();
      // The first room has every perk.
      await expect(rooms(page).first()).toContainText("Breakfast included");
      await expect(rooms(page).first()).toContainText("Free cancellation");
      const averages = page.getByText(AVERAGE);
      await expect(averages).toHaveCount(3); // the fourth room is sold out
      for (const line of await averages.all())
        await expect(line).toBeVisible({ visible: kind === "treatment" });
      // What a screen reader gets.
      const heard = await page.getByRole("main").ariaSnapshot();
      expect(heard.includes("avg ฿")).toBe(kind === "treatment");
      for (const width of [320, 375, 640, 700, 820, 1024, 1280]) {
        await page.setViewportSize({ width, height: 800 });
        boxes[`${nights} nights at ${width}px`] = await rooms(page).evaluateAll(
          (rows) =>
            rows.map((row) =>
              [
                row,
                row.querySelector(".tabular-nums"),
                row.querySelector(".tabular-nums")?.parentElement,
                row.querySelector("button"),
              ].map((e) => e && JSON.stringify(e.getBoundingClientRect()))
            )
        );
      }
    }
    await context.close();
    return boxes;
  };
  const control = await measure("control");
  expect(Object.keys(control)).toHaveLength(14);
  expect(await measure("treatment")).toEqual(control);
});

test("016 R3: the average is under the total", async ({ page, context }) => {
  await visitAs(context, "treatment");
  await page.goto(hotel(30));
  await expect(rooms(page).first()).toContainText(
    "฿6,336total, 30 nightsavg ฿211 a night"
  );
});

// ---- R4: counted once the price is seen ----

/** A window so low that the first price is below it. */
const LOW = { width: 1280, height: 400 };
const firstPrice = (page: Page) =>
  rooms(page).first().locator(".tabular-nums").locator("..");
/** Scrolls until `part` (0 to 1) of the first price is inside the window. */
async function showPrice(page: Page, part: number) {
  // The page streams its rooms in: until they show, they have no place.
  await expect(firstPrice(page)).toBeVisible();
  await firstPrice(page).evaluate((e, p) => {
    const box = e.getBoundingClientRect();
    window.scrollBy(0, box.top + box.height * p - window.innerHeight);
  }, part);
}
/** An observer that fires now has fired: a new one on the same price answers after it. */
const settle = (page: Page) =>
  firstPrice(page).evaluate(
    (e) =>
      new Promise<void>((done) => {
        new IntersectionObserver((_, observer) => {
          observer.disconnect();
          requestAnimationFrame(() => done());
        }).observe(e);
      })
  );

test("016 R4: counted once the price is seen", async ({ page, context }) => {
  await page.setViewportSize(LOW);
  const id = await visitAs(context, "treatment");
  const sent = watchExposures(page);
  await page.goto(hotel(), { waitUntil: "networkidle" });
  await settle(page);
  expect(sent).toEqual([]);
  await showPrice(page, 0.7);
  await settle(page);
  expect(sent).toEqual([]); // not all of it
  await showPrice(page, 1.2);
  const one = { experimentKey: "price-display", variant: "treatment" };
  await expect.poll(() => sent).toEqual([one]);
  await expect.poll(async () => (await recorded(id)).length).toBe(1);
  // Away and back: still one.
  await page.evaluate(() => window.scrollTo(0, 0));
  await settle(page);
  await showPrice(page, 1.2);
  await settle(page);
  expect(sent).toEqual([one]);

  // Another stay, without a new page load: seen again.
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.getByRole("button", { name: "More guests" }).click();
  await page.getByRole("button", { name: "Update" }).click();
  await expect(page).toHaveURL(/guests=3/);
  await expect(rooms(page)).toHaveCount(4);
  await settle(page);
  expect(sent).toEqual([one]);
  await showPrice(page, 1.2);
  await expect.poll(() => sent).toEqual([one, one]);
});

test("016 R4: the control is counted too", async ({ page, context }) => {
  const id = await visitAs(context, "control");
  const sent = watchExposures(page);
  await page.goto(hotel());
  await showPrice(page, 1.2);
  await expect
    .poll(() => sent)
    .toEqual([{ experimentKey: "price-display", variant: "control" }]);
  await expect.poll(async () => (await recorded(id)).length).toBe(1);
});

test("016 R4: Reserve does not wait", async ({ page, context }) => {
  await page.goto("/login");
  await page
    .getByLabel("Email")
    .fill(`user-${crypto.randomUUID()}@example.com`);
  await page.getByLabel("Password").fill("correct horse battery");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
  const id = await visitAs(context, "slow"); // the API never answers it
  let answered = false;
  page.on("requestfinished", (r) => {
    if (r.url().endsWith("/exposures")) answered = true;
  });
  await page.goto(hotel());
  await showPrice(page, 1.2);
  await expect.poll(async () => (await recorded(id)).length).toBe(1);
  await page.getByRole("button", { name: "Reserve Garden Double" }).click();
  // The web server gives up on the exposure after 4 seconds.
  await expect(page).toHaveURL(/\/checkout\/\d+$/, { timeout: 3000 });
  expect(answered).toBe(false);
});

test("016 R4: a failed exposure stays silent", async ({ page, context }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.clock.install(); // so that a later retry comes at once
  const sent = watchExposures(page);
  await visitAs(context, "unrecorded");
  const answer = page.waitForResponse("**/exposures");
  await page.goto(hotel());
  await showPrice(page, 1.2);
  expect((await answer).status()).toBe(502);
  const before = await page.getByRole("main").ariaSnapshot();
  await page.clock.fastForward("10:00");
  await settle(page);
  expect(sent).toHaveLength(1);

  // One that never arrives.
  await page.route("**/exposures", (route) => route.abort());
  await page.goto(hotel());
  await showPrice(page, 1.2);
  await expect.poll(() => sent.length).toBe(2);
  await page.clock.fastForward("10:00");
  await settle(page);
  expect(sent).toHaveLength(2);
  expect(await page.getByRole("main").ariaSnapshot()).toBe(before);
  expect(errors).toEqual([]);
});

// ---- R5 and R6: POST /exposures ----

const SHOWN = '{"experimentKey":"price-display","variant":"treatment"}';

test("016 R5: exposure answers", async ({ request }) => {
  const post = async (
    kind: VisitorKind,
    data = SHOWN,
    headers?: Record<string, string>
  ) => {
    const id = visitorId(kind);
    const res = await request.post("/exposures", {
      data,
      headers: headers ?? cookie(id),
    });
    expect(await res.text()).toBe("");
    return {
      status: res.status(),
      calls: (await apiCalls({ visitor: id })).map((c) => c.path),
    };
  };
  const ASKED = "/experiments/assignments";
  const TOLD = "/experiments/price-display/exposures";

  // The body, before anything else.
  const shown = (key: unknown, variant: unknown = "treatment") =>
    JSON.stringify({ experimentKey: key, variant });
  const padded = (bytes: number) => SHOWN.padEnd(bytes, " ");
  for (const body of [
    "",
    "{",
    "null",
    "[]",
    '"price-display"',
    "{}",
    '{"experimentKey":"price-display"}',
    '{"variant":"treatment"}',
    shown("photo-size"),
    shown("price-display-1"),
    shown("price-display-02"),
    shown("price-display\n"),
    shown(["price-display"]),
    shown("price-display", "Treatment"),
    shown("price-display", null),
    padded(1025),
  ])
    expect(await post("treatment", body), body.slice(0, 80)).toEqual({
      status: 400,
      calls: [],
    });
  // Then the visitor.
  const valid = `roomlock_visitor=${visitorId("treatment")}`;
  for (const Cookie of [
    ALLOWED,
    `${ALLOWED}; roomlock_visitor=x`,
    `${ALLOWED}; ${valid}; ${valid}`,
  ])
    expect((await post("treatment", SHOWN, { Cookie })).status, Cookie).toBe(
      400
    );

  const recordedAnswer = { status: 204, calls: [ASKED, TOLD] };
  expect(await post("treatment")).toEqual(recordedAnswer);
  expect(await post("treatment", padded(1024))).toEqual(recordedAnswer);
  const extra = '{"experimentKey":"price-display","variant":"treatment","x":1}';
  expect(await post("treatment", extra)).toEqual(recordedAnswer);

  expect(await post("broken")).toEqual({ status: 502, calls: [ASKED] });
  // Not what this visitor gets now: another variant, key or no experiment.
  for (const kind of ["control", "two", "other"] as const)
    expect(await post(kind), kind).toEqual({ status: 409, calls: [ASKED] });
  // The second of two running ones.
  const second = shown("price-display-2");
  expect(await post("two", second)).toEqual({ status: 409, calls: [ASKED] });

  for (const [kind, status] of [
    ["limited", 429],
    ["gone", 409],
    ["stopped", 409],
    ["unrecorded", 502],
    ["slow", 502],
  ] as const)
    expect(await post(kind), kind).toEqual({ status, calls: [ASKED, TOLD] });
});

test("016 R5: a body without a length is refused", async ({ baseURL }) => {
  const id = visitorId("treatment");
  // A stream has no Content-Length.
  const res = await fetch(`${baseURL}/exposures`, {
    method: "POST",
    headers: cookie(id),
    body: new Blob([SHOWN]).stream(),
    duplex: "half",
  } as RequestInit);
  expect(res.status).toBe(400);
  expect(await apiCalls({ visitor: id })).toEqual([]);
});

test("016 R6: the address reaches the API", async ({ request }) => {
  const id = visitorId("treatment");
  const address = randomAddress();
  await request.get(hotel(), {
    headers: { ...cookie(id), "X-Real-Ip": address },
  });
  await request.post("/exposures", {
    data: SHOWN,
    headers: {
      ...cookie(id),
      "X-Real-Ip": address,
      "X-Forwarded-For": "198.51.100.1",
    },
  });
  const calls = await apiCalls({ visitor: id });
  expect(calls.map((c) => c.address)).toEqual([undefined, undefined, address]);
});

// ---- R7: the booking ----

test("016 R7: a booking carries the visitor", async ({ page, context }) => {
  // A link's prefetch would give the visitor an ID again.
  await page.route("**/*", (route) =>
    route.request().headers()["next-router-prefetch"]
      ? route.abort()
      : route.fallback()
  );
  const book = async (guest: string, visitors: string[]) => {
    await context.clearCookies();
    const email = `${guest}-${crypto.randomUUID()}@example.com`;
    await page.goto("/login");
    await page.getByLabel("Email").fill(email);
    await page.getByLabel("Password").fill("correct horse battery");
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
    await page.goto(hotel());
    await page.getByRole("button", { name: "Reserve Garden Double" }).click();
    await expect(page).toHaveURL(/\/checkout\/\d+$/);
    // The paths make a repeated cookie: a browser keeps one for each.
    await context.clearCookies({ name: "roomlock_visitor" });
    await context.addCookies(CONSENT);
    await context.addCookies(
      visitors.map((value, i) => ({
        name: "roomlock_visitor",
        value,
        domain: "localhost",
        path: ["/", "/checkout"][i],
      }))
    );
    await page.getByLabel("Payment succeeds").check();
    await page.getByRole("button", { name: /^Pay ฿/ }).click();
    await expect(page).toHaveURL(/\/trips\/\d+$/);
    return (await apiCalls({ email }))
      .filter((c) => c.path === "/bookings" && c.method === "POST")
      .map((c) => c.visitor);
  };
  const id = visitorId("treatment");
  expect(await book("user", [id])).toEqual([id]);
  expect(await book("flaky", [id])).toEqual([id, id]); // the retried payment
  expect(await book("user", [])).toEqual([undefined]);
  expect(await book("user", ["x"])).toEqual([undefined]);
  expect(await book("user", [id, visitorId("control")])).toEqual([undefined]);
});

// ---- R8 and R9 ----

test("016 R8: the visitor ID stays private", async ({ page, context }) => {
  // Every body and URL of a visit: HTML, RSC payloads and scripts.
  const bodies: Promise<string>[] = [];
  const headers: Promise<string>[] = [];
  page.on("response", (r) => {
    bodies.push(
      r.text().then(
        (t) => r.url() + t,
        () => r.url()
      )
    );
    headers.push(
      r.allHeaders().then(
        (h) => JSON.stringify(h),
        () => ""
      )
    );
  });
  const visit = async () => {
    await page.goto(hotel(), { waitUntil: "networkidle" });
    await showPrice(page, 1.2);
    await page.getByRole("link", { name: "Back to results" }).click();
    await expect(page).toHaveURL(/\/search/);
    await page.goBack();
    await page.getByRole("button", { name: "More guests" }).click();
    await page.getByRole("button", { name: "Update" }).click();
    await expect(page).toHaveURL(/guests=3/);
    await page.waitForLoadState("networkidle");
  };
  await context.addCookies(CONSENT);
  await visit(); // a new visitor
  const made = (await context.cookies()).find(
    (c) => c.name === "roomlock_visitor"
  )!.value;
  const id = await visitAs(context, "treatment");
  await visit();
  const all = (await Promise.all(bodies)).join("\n");
  expect(all).toContain("avg ");
  for (const secret of [made, id]) expect(all.includes(secret)).toBe(false);
  // Only the first answer's Set-Cookie has it, and no script can read that.
  const told = (await Promise.all(headers)).filter((h) => h.includes(made));
  expect(told).toHaveLength(1);
  expect(told[0].split(made)).toHaveLength(2);
  expect(await page.evaluate(() => document.cookie)).not.toContain(
    "roomlock_visitor"
  );
});

test("016 R9: a hanging assignment does not hold the page", async ({
  request,
}) => {
  for (let i = 0; i < 3; i++) {
    const start = Date.now();
    const res = await request.get(hotel(), {
      headers: cookie(visitorId("hanging")),
    });
    expect(await res.text()).toContain("Garden Double");
    expect(Date.now() - start).toBeLessThan(1000);
  }
});
