import AxeBuilder from "@axe-core/playwright";
import {
  type BrowserContext,
  expect,
  type Page,
  test as pw,
} from "@playwright/test";

export const WIDTHS = [
  { name: "phone", width: 375, height: 812 },
  { name: "desktop", width: 1280, height: 800 },
] as const;
export const THEMES = ["light", "dark"] as const;

export const AXE_TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/** axe violations as short strings, so a failure says what and where. */
export async function axeViolations(
  page: Page,
  include?: string,
  skip: string[] = []
): Promise<string[]> {
  let builder = new AxeBuilder({ page }).withTags(AXE_TAGS);
  if (include) builder = builder.include(include);
  if (skip.length) builder = builder.disableRules(skip);
  const { violations } = await builder.analyze();
  return violations.flatMap((v) =>
    v.nodes.map((n) => `${v.id} (${v.impact}): ${n.target.join(" ")}`)
  );
}

/** The 11 mockup states (005 R8), default first. */
export const MOCKUPS = {
  search: ["results", "last-page", "loading", "empty", "error"],
  hotel: ["available", "no-dates", "no-fit", "not-found", "loading", "error"],
} as const;

export const mockupUrl = (page: keyof typeof MOCKUPS, state: string) =>
  `/design/mockups/${page}?state=${state}`;

/** Load a page and wait until its fonts are in, so screenshots and axe see the final text. */
export async function gotoReady(page: Page, url: string) {
  const res = await page.goto(url);
  await page.evaluate(() => document.fonts.ready);
  return res;
}

/**
 * `test` for every spec: it fails when a page in it breaks its own security
 * policy (017 R19). A test that breaks it on purpose empties `violations`.
 */
export const test = pw.extend<{ violations: string[] }>({
  violations: [
    async ({ browser }, provide) => {
      const violations: string[] = [];
      const watch = (context: BrowserContext) =>
        context.on("console", (m) => {
          if (m.text().includes("Content Security Policy"))
            violations.push(m.text());
        });
      browser.on("context", watch);
      await provide(violations);
      browser.off("context", watch);
      expect(violations).toEqual([]);
    },
    { auto: true },
  ],
});

/**
 * `test` for the real stack: every test is its own visitor, with its own
 * X-Real-Ip as Traefik would set it. The API limits sign-ins per address, so
 * without this the tests would share one bucket (spec 021).
 */
export const stackTest = test.extend({
  extraHTTPHeaders: async ({}, provide) => {
    await provide({ "X-Real-Ip": randomAddress() });
  },
});

/** An address in 10.0.0.0/8; a repeat within a run is one in millions. */
export const randomAddress = () =>
  `10.${[0, 0, 0].map(() => Math.floor(Math.random() * 256)).join(".")}`;

/** e2e/otlp-receiver.ts, which takes the place of Tempo on the real stack (spec 014). */
export const OTLP_RECEIVER = "http://localhost:3126";

// ---- Spec 006: the real pages against the fake API (e2e/mock-api.ts) ----

export const MOCK_API = "http://localhost:3124";

/** YYYY-MM-DD for today + n days in UTC. Tests use dates relative to today, never fixed ones. */
export const utcDay = (n: number) => {
  const now = new Date();
  return new Date(
    Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + n)
  )
    .toISOString()
    .slice(0, 10);
};
/** A 2-night stay two weeks out, matching the fixtures' `nights: 2`. */
export const D = () => `checkIn=${utcDay(14)}&checkOut=${utcDay(16)}`;
export const searchUrl = (city: string, extra = "") =>
  `/search?city=${encodeURIComponent(city)}&${D()}&guests=2${extra}`;

type Call = {
  path: string;
  query: Record<string, string>;
  search: string;
  method: string;
  cookie: string;
  email?: string;
  key?: string;
  paymentMethod?: string;
  visitor?: string;
  address?: string;
  body?: unknown;
};
/** The fake API's requests for one city (whole value), path, signed-in email or visitor ID. */
export async function apiCalls(
  filter:
    | { city: string }
    | { path: string }
    | { email: string }
    | { visitor: string }
): Promise<Call[]> {
  const q = new URLSearchParams(filter as Record<string, string>);
  return (await fetch(`${MOCK_API}/__calls?${q}`)).json();
}

/** Interactive elements smaller than 24×24 px, except inline links (WCAG 2.5.8). */
export async function smallTargets(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const sel =
      'a[href], button, input, select, textarea, [role="button"], [tabindex]:not([tabindex="-1"])';
    return [...document.querySelectorAll<HTMLElement>(sel)]
      .filter((el) => {
        const r = el.getBoundingClientRect();
        if (
          r.width === 0 ||
          r.height === 0 ||
          getComputedStyle(el).visibility === "hidden"
        )
          return false;
        if (el.tagName === "A" && el.parentElement?.tagName === "P")
          return false;
        if (el.closest('[aria-hidden="true"]')) return false;
        return r.width < 24 || r.height < 24;
      })
      .map(
        (el) =>
          `${el.tagName.toLowerCase()} "${(el.getAttribute("aria-label") ?? el.textContent ?? "").trim().slice(0, 40)}"`
      );
  });
}

/**
 * The real pages' states for R23 to R25 (006 section 6). `ready` waits for
 * what the state is about; `act` reaches states that need a click.
 */
export type PageState = {
  name: string;
  url: () => string;
  ready: (page: Page) => Promise<void>;
  act?: (page: Page) => Promise<void>;
  /** "commit" for loading states: the streamed document only finishes after the slow API answers. */
  waitUntil?: "commit" | "load";
  /** Axe rules this state can't meet yet, each with its reason where the state is defined. */
  axeSkip?: string[];
};
