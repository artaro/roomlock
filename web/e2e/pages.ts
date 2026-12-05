import { expect, type Page } from "@playwright/test";
import { searchUrl, type PageState } from "./helpers";

const text = (t: string | RegExp) => async (page: Page) => {
  await expect(page.getByText(t).first()).toBeVisible();
};

/** Home and search states (006 R23). PR 3 adds the hotel's. */
export const SEARCH_STATES: PageState[] = [
  { name: "home", url: () => "/", ready: text("Popular cities") },
  { name: "search results", url: () => searchUrl("Bangkok"), ready: text("4+ hotels in Bangkok") },
  { name: "search last-page", url: () => searchUrl("Lastpage"), ready: text("4 hotels in Bangkok") },
  { name: "search start", url: () => "/search?city=Bangkok", ready: text("Where to next?") },
  {
    name: "search loading",
    url: () => searchUrl("Slowtown"),
    waitUntil: "commit",
    ready: async (page) => {
      await expect(page.getByRole("status", { name: "Loading hotels" })).toBeVisible();
    },
  },
  { name: "search empty", url: () => searchUrl("Nowhere"), ready: text("No hotels match") },
  { name: "search invalid", url: () => searchUrl("Badtown"), ready: text("We couldn't run this search") },
  { name: "search error", url: () => searchUrl("Errorville"), ready: text("We couldn't load hotels") },
  {
    name: "search load-more-error",
    url: () => searchUrl(`Flaky ${Math.random().toString(36).slice(2)}`),
    ready: text("4+ hotels in Bangkok"),
    act: async (page) => {
      await page.getByRole("button", { name: "Load more" }).click();
      await expect(page.getByText("We couldn't load more hotels.")).toBeVisible();
    },
  },
];
