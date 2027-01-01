import { expect, type Page } from "@playwright/test";

import { experimentResults } from "../src/fixtures/experiments";
import { D, type PageState, searchUrl, utcDay } from "./helpers";
import { visitorCookies, visitorId } from "./visitors";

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

const STAY = `checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`;

/** Signs in as a fake-API user of `kind` (e2e/mock-api.ts), then opens `path`. */
const signedIn =
  (kind: string, path: string, then?: (page: Page) => Promise<void>) =>
  async (page: Page) => {
    await fillAndSubmit(
      page,
      `${kind}-${tail()}@example.com`,
      "correct horse battery",
      "Sign in"
    );
    await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
    await page.goto(path);
    await page.evaluate(() => document.fonts.ready);
    await then?.(page);
  };

const reserveRoom = async (page: Page) => {
  await page.getByRole("button", { name: "Reserve Garden Double" }).click();
  await expect(page.getByRole("timer")).toBeVisible();
  // A client navigation sets the title a moment after the page renders, and axe checks it.
  await expect(page).toHaveTitle("Checkout · Roomlock");
};

const payWith = (card: string, message: string) => async (page: Page) => {
  await reserveRoom(page);
  await page.getByLabel(card).check();
  await page.getByRole("button", { name: /^Pay ฿/ }).click();
  await expect(page.getByText(message)).toBeVisible();
};

const fromLogin = { url: () => "/login", ready: text("New to Roomlock?") };

/** Spec 011 PR 2's states: Reserve, checkout and the trip page (R20). */
export const BOOKING_STATES: PageState[] = [
  {
    name: "hotel reserve-error",
    ...fromLogin,
    act: signedIn("full", `/hotels/1?${STAY}`, async (page) => {
      await page.getByRole("button", { name: "Reserve Garden Double" }).click();
      await expect(page.getByText("You already have 5 rooms")).toBeVisible();
    }),
  },
  {
    name: "checkout active",
    ...fromLogin,
    act: signedIn("user", `/hotels/1?${STAY}`, reserveRoom),
  },
  {
    name: "checkout declined",
    ...fromLogin,
    act: signedIn(
      "user",
      `/hotels/1?${STAY}`,
      payWith("Card declined", "The card was declined.")
    ),
  },
  {
    name: "checkout expired",
    ...fromLogin,
    act: signedIn("lapsed", `/hotels/1?${STAY}`, async (page) => {
      await page.getByRole("button", { name: "Reserve Garden Double" }).click();
      await expect(
        page.getByText("Your hold on this room ended.")
      ).toBeVisible();
      await expect(page).toHaveTitle("Checkout · Roomlock");
    }),
  },
  {
    name: "checkout lost-touch",
    ...fromLogin,
    act: signedIn(
      "lost",
      `/hotels/1?${STAY}`,
      payWith("Payment succeeds", "We lost touch with the payment service")
    ),
  },
  {
    name: "trip confirmed",
    ...fromLogin,
    act: signedIn("user", "/trips/501", text("You're booked")),
  },
  {
    name: "trip confirming",
    ...fromLogin,
    act: signedIn("user", "/trips/502", text("Confirming your payment")),
  },
  {
    name: "trip payment-failed",
    ...fromLogin,
    act: signedIn("user", "/trips/503", text("The card was declined.")),
  },
  {
    name: "trip cancelled-refund",
    ...fromLogin,
    act: signedIn("user", "/trips/505", text("is on its way")),
  },
  {
    name: "trip cancel-dialog",
    ...fromLogin,
    act: signedIn("user", "/trips/501", async (page) => {
      await page.getByRole("button", { name: "Cancel booking" }).click();
      await expect(
        page.getByRole("dialog", { name: "Cancel this booking?" })
      ).toBeVisible();
    }),
  },
  {
    name: "trips list",
    ...fromLogin,
    act: signedIn("fifty", "/trips", text("Showing your 50 most recent")),
  },
  {
    name: "trips empty",
    ...fromLogin,
    act: signedIn("user", "/trips", text("No trips yet")),
  },
];

/** The hotel page in one variant of the price experiment (spec 016 section 6.5). */
const inVariant = (variant: "control" | "treatment"): PageState => ({
  name: `hotel price-${variant}`,
  url: () => "/login",
  ready: text("New to Roomlock?"),
  act: async (page) => {
    await page.context().addCookies(visitorCookies(visitorId(variant)));
    await page.goto(`/hotels/1?${STAY}`);
    await page.evaluate(() => document.fonts.ready);
    await expect(page.getByText("Only 2 left")).toBeVisible();
    await expect(page.getByText(/^avg ฿/).first()).toBeVisible({
      visible: variant === "treatment",
    });
  },
});
export const PRICE_STATES = [inVariant("control"), inVariant("treatment")];

// ---- Spec 016: the admin's experiments (R18, section 6.5) ----

const checkPlan = (description: string) => async (page: Page) => {
  await page.getByLabel("Description").fill(description);
  await page.getByRole("button", { name: "Check the plan" }).click();
};

export const EXPERIMENT_STATES: PageState[] = [
  {
    name: "experiments empty",
    ...fromLogin,
    act: signedIn("admin", "/admin/experiments", text("No experiments yet")),
  },
  {
    name: "experiments list",
    ...fromLogin,
    act: signedIn("adminmixed", "/admin/experiments", text("sim-aa-check")),
  },
  {
    name: "experiments field-errors",
    ...fromLogin,
    act: signedIn("admin", "/admin/experiments", async (page) => {
      await page.getByLabel("Usual booking rate (%)").fill("99");
      await checkPlan("")(page);
      await text("Write 1 to 200 characters, without line breaks.")(page);
    }),
  },
  {
    name: "experiments plan",
    ...fromLogin,
    act: signedIn("admin", "/admin/experiments", async (page) => {
      // The longest word a description can be.
      await checkPlan("x".repeat(200))(page);
      await text("This needs 3,841 visitors")(page);
    }),
  },
  {
    name: "experiments running-already",
    ...fromLogin,
    act: signedIn("adminrunning", "/admin/experiments", async (page) => {
      await checkPlan("Second try")(page);
      await page.getByRole("button", { name: "Start experiment" }).click();
      await text("The price experiment is already running.")(page);
    }),
  },
  {
    name: "experiments guest",
    ...fromLogin,
    act: signedIn(
      "user",
      "/admin/experiments",
      text("This page is for admins.")
    ),
  },
  {
    name: "experiments error",
    ...fromLogin,
    act: signedIn(
      "adminlisterror",
      "/admin/experiments",
      text("We couldn't load the experiments")
    ),
  },
  {
    name: "experiment long-name",
    ...fromLogin,
    act: signedIn("admin", "/admin/experiments", async (page) => {
      await checkPlan("x".repeat(200))(page);
      await page.getByRole("button", { name: "Start experiment" }).click();
      await page.waitForURL("/admin/experiments/price-display");
      await text("No result yet")(page);
    }),
  },
  {
    name: "experiment stop-dialog",
    ...fromLogin,
    act: signedIn(
      "adminresults",
      "/admin/experiments/collecting",
      async (page) => {
        await page.getByRole("button", { name: "Stop", exact: true }).click();
        await expect(
          page.getByRole("dialog", { name: "Stop this experiment?" })
        ).toBeVisible();
      }
    ),
  },
  {
    name: "experiment error",
    ...fromLogin,
    act: signedIn(
      "adminlisterror",
      "/admin/experiments/price-display",
      text("We couldn't load this experiment")
    ),
  },
  // Each row of 6.4's table, and what can come with it.
  ...[
    ...Object.keys(experimentResults).filter((k) => !k.startsWith("sim-")),
    "sim-better",
  ].map((key) => ({
    name: `experiment ${key}`,
    ...fromLogin,
    act: signedIn(
      "adminresults",
      `/admin/experiments/${key}`,
      text(`Average price, ${key}`)
    ),
  })),
];

// ---- Spec 017: consent (R25, section 6.6) ----

const PRIVACY = { url: () => "/privacy", ready: text("What we keep") };

export const CONSENT_STATES: PageState[] = [
  {
    name: "consent search",
    url: () => searchUrl("Bangkok"),
    ready: text("Can we count your visit?"),
  },
  {
    name: "consent hotel",
    url: () => `/hotels/1?${D()}&guests=2`,
    ready: text("Can we count your visit?"),
  },
  {
    name: "privacy off",
    ...PRIVACY,
    act: text("Your visits don't count in our design tests."),
  },
  {
    name: "privacy on",
    ...PRIVACY,
    act: async (page) => {
      await page.getByRole("button", { name: "Count my visits" }).click();
      await text("Your visits count in our design tests.")(page);
    },
  },
  {
    name: "privacy id-left",
    ...PRIVACY,
    act: async (page) => {
      await page.context().addCookies(visitorCookies(visitorId("stuck")));
      await page.reload();
      await page
        .getByRole("button", { name: "Stop counting my visits" })
        .click();
      await text("We couldn't remove your ID. Please try again.")(page);
    },
  },
];
