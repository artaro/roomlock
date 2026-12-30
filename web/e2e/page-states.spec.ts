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

test("016 R18: layout and origins", async ({ browser, baseURL }) => {
  const foreign: string[] = [];
  const watch = (context: BrowserContext) =>
    context.on("request", (r) => {
      const url = new URL(r.url());
      if (url.protocol.startsWith("http") && url.origin !== baseURL)
        foreign.push(r.url());
    });
  browser.on("context", watch);
  await noScrollSmallTargets(browser, EXPERIMENT_STATES);
  browser.off("context", watch);
  expect(foreign).toEqual([]);
});
