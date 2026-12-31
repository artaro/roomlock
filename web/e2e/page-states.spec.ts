import {
  type Browser,
  type BrowserContext,
  expect,
  type Page,
} from "@playwright/test";

import {
  axeViolations,
  type PageState,
  smallTargets,
  test,
  THEMES,
  WIDTHS,
} from "./helpers";
import {
  ACCOUNT_STATES,
  BOOKING_STATES,
  CONSENT_STATES,
  EXPERIMENT_STATES,
  HOTEL_STATES,
  PRICE_STATES,
  SEARCH_STATES,
} from "./pages";

// Accessibility, layout and screenshots of the real pages (006 R23, R25).
const STATES: PageState[] = [...SEARCH_STATES, ...HOTEL_STATES];

async function open(page: Page, s: PageState) {
  await page.goto(s.url(), { waitUntil: s.waitUntil ?? "load" });
  if (s.waitUntil !== "commit") await page.evaluate(() => document.fonts.ready);
  await s.ready(page);
  await s.act?.(page);
}

/** axe in one state, theme and width, plus a screenshot for Art (CI uploads e2e/screenshots/; not compared). */
async function axeState(
  browser: Browser,
  s: PageState,
  size: (typeof WIDTHS)[number],
  theme: (typeof THEMES)[number]
) {
  const context = await browser.newContext({
    colorScheme: theme,
    viewport: size,
    reducedMotion: "reduce",
    deviceScaleFactor: 2,
  });
  const page = await context.newPage();
  await open(page, s);
  // A client navigation sets the title a moment after the page renders, and axe checks it.
  if (!s.axeSkip?.includes("document-title"))
    await expect(page).toHaveTitle(/\S/);
  expect(await axeViolations(page, undefined, s.axeSkip)).toEqual([]);
  await page.screenshot({
    path: `e2e/screenshots/page-${s.name.replaceAll(" ", "-")}-${size.width}-${theme}.png`,
    fullPage: true,
  });
  await context.close();
}

for (const theme of THEMES) {
  for (const size of WIDTHS) {
    for (const s of STATES) {
      test(`006 R23: no axe violations (${s.name}, ${size.name}, ${theme})`, ({
        browser,
      }) => axeState(browser, s, size, theme));
    }
    // Spec 011 R20: the account and booking pages, checked the same way.
    for (const s of [...ACCOUNT_STATES, ...BOOKING_STATES]) {
      test(`011 R20: no axe violations (${s.name}, ${size.name}, ${theme})`, ({
        browser,
      }) => axeState(browser, s, size, theme));
    }
    for (const s of [...PRICE_STATES, ...EXPERIMENT_STATES]) {
      test(`016 R18: no axe violations (${s.name}, ${size.name}, ${theme})`, ({
        browser,
      }) => axeState(browser, s, size, theme));
    }
    for (const s of CONSENT_STATES) {
      test(`017 R25: no axe violations (${s.name}, ${size.name}, ${theme})`, ({
        browser,
      }) => axeState(browser, s, size, theme));
    }
  }
}

async function noScrollSmallTargets(browser: Browser, states: PageState[]) {
  const context = await browser.newContext({
    viewport: { width: 375, height: 812 },
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  for (const s of states) {
    // Each state starts signed out, as in its own context for axe.
    await context.clearCookies();
    await open(page, s);
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth),
      `${s.name} scrollWidth`
    ).toBeLessThanOrEqual(375);
    expect(await smallTargets(page), s.name).toEqual([]);
  }
  await context.close();
}

test("006 R25: no horizontal scroll and targets at least 24px at 375px", ({
  browser,
}) => noScrollSmallTargets(browser, STATES));

test("011 R21: no horizontal scroll and targets at least 24px at 375px", ({
  browser,
}) => noScrollSmallTargets(browser, [...ACCOUNT_STATES, ...BOOKING_STATES]));

test("016 R18: layout and origins with an exposure", async ({
  browser,
  page,
  baseURL,
}) => {
  await noScrollSmallTargets(browser, PRICE_STATES);
  const paths: string[] = [];
  const elsewhere: string[] = [];
  page.on("request", (r) => {
    const url = new URL(r.url());
    paths.push(url.pathname);
    if (url.protocol !== "data:" && url.origin !== new URL(baseURL!).origin)
      elsewhere.push(r.url());
  });
  for (const s of PRICE_STATES) {
    const exposure = page.waitForRequest("**/exposures");
    await open(page, s);
    await page.getByText("total, 2 nights").last().scrollIntoViewIfNeeded();
    await exposure;
  }
  expect(paths.filter((p) => p === "/exposures")).toHaveLength(2);
  expect(elsewhere).toEqual([]);
});

/** The same, and no request to another origin. */
async function noForeignRequests(
  browser: Browser,
  baseURL: string | undefined,
  states: PageState[]
) {
  const foreign: string[] = [];
  const watch = (context: BrowserContext) =>
    context.on("request", (r) => {
      const url = new URL(r.url());
      if (url.protocol.startsWith("http") && url.origin !== baseURL)
        foreign.push(r.url());
    });
  browser.on("context", watch);
  await noScrollSmallTargets(browser, states);
  browser.off("context", watch);
  expect(foreign).toEqual([]);
}

test("016 R18: layout and origins", ({ browser, baseURL }) =>
  noForeignRequests(browser, baseURL, EXPERIMENT_STATES));

test("017 R25: layout and origins", ({ browser, baseURL }) =>
  noForeignRequests(browser, baseURL, CONSENT_STATES));

// Spec 017 R5: the notice ends every page, in every state.
for (const [name, states] of Object.entries({
  search: SEARCH_STATES,
  hotel: HOTEL_STATES,
  account: ACCOUNT_STATES,
  booking: BOOKING_STATES,
  admin: EXPERIMENT_STATES,
  consent: CONSENT_STATES,
  other: ["/design", "/unknown", "/checkout/x", "/trips/x"].map((url) => ({
    name: url,
    url: () => url,
    ready: async () => {},
  })),
}))
  test(`017 R5: demo notice (${name})`, async ({ browser }) => {
    const context = await browser.newContext();
    const page = await context.newPage();
    for (const s of states) {
      await context.clearCookies();
      await open(page, s);
      // The last thing on the page, below its content.
      const end = await page.evaluate(() => {
        const footer = document.querySelector("body > footer")!;
        // Next.js's own page for an unknown address has no <main>.
        const main = document.querySelector("main, h1")!;
        return {
          text: footer.textContent,
          link: footer.querySelector("a")!.getAttribute("href"),
          below:
            footer.getBoundingClientRect().top >=
            main.getBoundingClientRect().bottom,
        };
      });
      expect(end, s.name).toEqual({
        text: "Roomlock is a portfolio demo. The hotels are invented, and no real money moves. Privacy",
        link: "/privacy",
        below: true,
      });
    }
    await context.close();
  });

test("017 R5: demo notice (sign-up form)", async ({ page }) => {
  await page.goto("/signup");
  await expect(page.getByLabel("Email")).toHaveAccessibleDescription(
    "Use a made-up email. We never send real ones."
  );
  await page.goto("/login");
  await expect(page.getByLabel("Email")).toHaveAccessibleDescription("");
});
