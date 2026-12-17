import { expect, type Page } from "@playwright/test";

import { D, type PageState, searchUrl } from "./helpers";

const text = (t: string | RegExp) => async (page: Page) => {
  await expect(page.getByText(t).first()).toBeVisible();
};

/** Home and search states (006 R23). */
export const SEARCH_STATES: PageState[] = [
  { name: "home", url: () => "/", ready: text("Popular cities") },
  {
    name: "search results",
    url: () => searchUrl("Bangkok"),
    ready: text("4+ hotels in Bangkok"),
  },
  {
    name: "search last-page",
    url: () => searchUrl("Lastpage"),
    ready: text("4 hotels in Bangkok"),
  },
  {
    name: "search start",
    url: () => "/search?city=Bangkok",
    ready: text("Where to next?"),
  },
  {
    name: "search loading",
    url: () => searchUrl("Slowtown"),
    waitUntil: "commit",
    ready: async (page) => {
      await expect(
        page.getByRole("status", { name: "Loading hotels" })
      ).toBeVisible();
    },
  },
  {
    name: "search empty",
    url: () => searchUrl("Nowhere"),
    ready: text("No hotels match"),
  },
  {
    name: "search invalid",
    url: () => searchUrl("Badtown"),
    ready: text("We couldn't run this search"),
  },
  {
    name: "search error",
    url: () => searchUrl("Errorville"),
    ready: text("We couldn't load hotels"),
  },
  {
    name: "search load-more-error",
    url: () => searchUrl(`Flaky ${Math.random().toString(36).slice(2)}`),
    ready: text("4+ hotels in Bangkok"),
    act: async (page) => {
      await page.getByRole("button", { name: "Load more" }).click();
      await expect(
        page.getByText("We couldn't load more hotels.")
      ).toBeVisible();
    },
  },
];

/** Hotel states (006 R23). The fake API serves hotel 1 for ids 1–99. */
export const HOTEL_STATES: PageState[] = [
  {
    name: "hotel available",
    url: () => `/hotels/1?${D()}&guests=2`,
    ready: text("Only 2 left"),
  },
  {
    name: "hotel no-dates",
    url: () => "/hotels/1",
    ready: text("Add dates to see prices"),
  },
  {
    name: "hotel no-fit",
    url: () => `/hotels/1?${D()}&guests=5`,
    ready: text("No rooms fit 5 guests. Try fewer guests."),
  },
  {
    name: "hotel stale-link",
    url: () => "/hotels/1?checkIn=2026-01-01&checkOut=2026-01-03&guests=2",
    ready: text("We couldn't use the dates or guests in this link."),
  },
  {
    name: "hotel loading",
    url: () => `/hotels/800?${D()}&guests=2`,
    waitUntil: "commit",
    // Next 15.5 streams metadata: the <title> comes with the hotel's name, after
    // the API answers, so the skeleton has none yet (spec 006 section 7).
    axeSkip: ["document-title"],
    ready: async (page) => {
      await expect(
        page.getByRole("status", { name: "Loading hotel" })
      ).toBeVisible();
    },
  },
  {
    name: "hotel not-found",
    url: () => "/hotels/404",
    // By heading: the streamed <title> has the same text.
    ready: async (page) => {
      await expect(
        page.getByRole("heading", { level: 1, name: "Hotel not found" })
      ).toBeVisible();
    },
  },
  {
    name: "hotel error",
    url: () => "/hotels/500",
    ready: text("We couldn't load this hotel"),
  },
];

// ---- Spec 011: account states (R20, R21) ----

const fillAndSubmit = async (
  page: Page,
  address: string,
  password: string,
  button: string
) => {
  await page.getByLabel("Email").fill(address);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: button }).click();
};
const tail = () => Math.random().toString(36).slice(2, 10);

/** Spec 011 PR 1's states; PRs 2 and 3 add checkout and trips. */
export const ACCOUNT_STATES: PageState[] = [
  {
    name: "login empty",
    url: () => "/login",
    ready: text("New to Roomlock?"),
  },
  {
    name: "login wrong-password",
    url: () => "/login",
    ready: text("New to Roomlock?"),
    act: async (page) => {
      await fillAndSubmit(
        page,
        `user-${tail()}@example.com`,
        "nope",
        "Sign in"
      );
      await expect(page.getByText("Email or password is wrong.")).toBeVisible();
    },
  },
  {
    name: "signup field-errors",
    url: () => "/signup",
    ready: text("Already have an account?"),
    act: async (page) => {
      await fillAndSubmit(page, "nope", "short", "Create account");
      await expect(
        page.getByText("Email must be a valid email address")
      ).toBeVisible();
    },
  },
  {
    name: "header signed-in",
    url: () => "/login",
    ready: text("New to Roomlock?"),
    act: async (page) => {
      await fillAndSubmit(
        page,
        `user-${tail()}@example.com`,
        "correct horse battery",
        "Sign in"
      );
      await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
      await expect(page.getByText("Popular cities")).toBeVisible();
    },
  },
];
