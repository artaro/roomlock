import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

export const WIDTHS = [
  { name: "phone", width: 375, height: 812 },
  { name: "desktop", width: 1280, height: 800 },
] as const;
export const THEMES = ["light", "dark"] as const;

export const AXE_TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/** axe violations as short strings, so a failure says what and where. */
export async function axeViolations(page: Page, include?: string): Promise<string[]> {
  let builder = new AxeBuilder({ page }).withTags(AXE_TAGS);
  if (include) builder = builder.include(include);
  const { violations } = await builder.analyze();
  return violations.flatMap((v) => v.nodes.map((n) => `${v.id} (${v.impact}): ${n.target.join(" ")}`));
}

/** The 11 mockup states (005 R8), default first. */
export const MOCKUPS = {
  search: ["results", "last-page", "loading", "empty", "error"],
  hotel: ["available", "no-dates", "no-fit", "not-found", "loading", "error"],
} as const;

export const mockupUrl = (page: keyof typeof MOCKUPS, state: string) => `/design/mockups/${page}?state=${state}`;

/** Load a page and wait until its fonts are in, so screenshots and axe see the final text. */
export async function gotoReady(page: Page, url: string) {
  const res = await page.goto(url);
  await page.evaluate(() => document.fonts.ready);
  return res;
}
