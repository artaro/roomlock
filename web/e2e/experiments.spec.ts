import { expect, type Page } from "@playwright/test";

import { apiCalls, test } from "./helpers";

// Spec 016 PR 3: the admin's list and form against the fake API
// (e2e/mock-api.ts). The email's first word picks its behaviour, and a random
// tail gives each test its own admin, list and calls.
const PASSWORD = "correct horse battery";
const LIST = "/admin/experiments";
const DETAILS = "/admin/experiments/price-display";
const ADMINS_ONLY = "This page is for admins.";
const GENERIC = "Something went wrong on our side. Please try again.";
const email = (kind: string) =>
  `${kind}-${Math.random().toString(36).slice(2, 10)}@example.com`;

const loginFor = (path: string) => `/login?next=${encodeURIComponent(path)}`;

/** Signs in as `address`, whoever was signed in before, and lands on `path`. */
async function signIn(page: Page, address: string, path = LIST) {
  await page.context().clearCookies();
  await page.goto(loginFor(path));
  await page.getByLabel("Email").fill(address);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(path);
}

/** Well formed, but the API answers it with a 401. */
const EXPIRED = [
  {
    name: "roomlock_session",
    value: "x".repeat(43),
    url: "http://localhost:3123",
  },
];

const header = (page: Page) => page.getByRole("banner");
const alert = (page: Page) => page.getByRole("main").getByRole("alert");
const press = (page: Page, name: string) =>
  page.getByRole("button", { name }).click();
const checkButton = (page: Page) =>
  page.getByRole("button", { name: "Check the plan" });
const startButton = (page: Page) =>
  page.getByRole("button", { name: "Start experiment" });

const LABELS = {
  description: "Description",
  share: "Visitors who see the treatment (%)",
  rate: "Usual booking rate (%)",
  rise: "Smallest rise worth finding (points)",
} as const;
type Fields = Partial<Record<keyof typeof LABELS, string>>;

async function fill(page: Page, fields: Fields) {
  for (const [f, v] of Object.entries(fields))
    await page.getByLabel(LABELS[f as keyof typeof LABELS]).fill(v);
}

/** Signs in, checks a plan, and waits until it shows. */
async function toPlan(page: Page, address: string, fields: Fields = {}) {
  await signIn(page, address);
  await fill(page, { description: "First try", ...fields });
  await press(page, "Check the plan");
  await expect(startButton(page)).toBeVisible();
}

/** This admin's calls that would change something, or ask for a plan. */
const posts = async (address: string, path: string) =>
  (await apiCalls({ email: address })).filter(
    (c) => c.method === "POST" && c.path === path
  );

test.describe("016 R10", () => {
  test("016 R10: admins only", async ({ page, context }) => {
    for (const path of [LIST, DETAILS]) {
      await context.clearCookies();
      await page.goto(path);
      await expect(page).toHaveURL(loginFor(path));
      // A guest comes back to the page, and to no data.
      const guest = email("user");
      await signIn(page, guest, path);
      await expect(
        page.getByRole("heading", { level: 1, name: ADMINS_ONLY })
      ).toBeVisible();
      await expect(checkButton(page)).toHaveCount(0);
      await expect(page.getByText("No experiments yet")).toHaveCount(0);
      // An expired session goes to sign in too, though its cookie is well formed.
      await context.clearCookies();
      await context.addCookies(EXPIRED);
      await page.goto(path);
      await expect(page).toHaveURL(loginFor(path));
    }
  });

  test("016 R10: a bad key is not found without a call", async ({ page }) => {
    const admin = email("admin");
    await signIn(page, admin);
    for (const key of ["Price-display", "ab", "x".repeat(51), "a%2Fb", "1ab"]) {
      await page.goto(`${LIST}/${key}`);
      await expect(
        page.getByRole("heading", { level: 1, name: "Page not found" })
      ).toBeVisible();
    }
    const results = (await apiCalls({ email: admin })).filter((c) =>
      c.path.endsWith("/results")
    );
    expect(results).toEqual([]);
    // Well formed but unknown: the API decides.
    await page.goto(`${LIST}/unknown-key`);
    await expect(
      page.getByRole("heading", { name: "We couldn't find this experiment" })
    ).toBeVisible();
  });

  for (const step of ["Check the plan", "Start experiment"])
    test(`016 R10: admins only (${step})`, async ({
      page,
      context,
      browser,
    }) => {
      const other = await browser.newContext({
        baseURL: "http://localhost:3123",
      });
      const guest = email("user");
      await signIn(await other.newPage(), guest);
      // Someone else's session, none, and one that expired under the open form.
      const guestCookies = await other.cookies();
      for (const cookies of [guestCookies, [], EXPIRED]) {
        const admin = email("admin");
        if (step === "Start experiment") await toPlan(page, admin);
        else {
          await signIn(page, admin);
          await fill(page, { description: "First try" });
        }
        await context.clearCookies();
        await context.addCookies(cookies);
        await press(page, step);
        if (cookies === guestCookies) {
          await expect(
            page.getByRole("heading", { level: 1, name: ADMINS_ONLY })
          ).toBeVisible();
          await expect(startButton(page)).toHaveCount(0);
        } else await expect(page).toHaveURL(loginFor(LIST));
        expect(await posts(admin, LIST)).toEqual([]);
      }
      // As the guest, only the API said no: the list for a start, the plan for a check.
      expect((await apiCalls({ email: guest })).length).toBeGreaterThan(1);
      expect(await posts(guest, LIST)).toEqual([]);
      await other.close();
    });

  test("016 R10: the header links to Experiments for admins only", async ({
    page,
    context,
  }) => {
    const link = header(page).getByRole("link", { name: "Experiments" });
    await page.goto("/");
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toBeVisible();
    await expect(link).toHaveCount(0);
    await signIn(page, email("user"), "/");
    await expect(
      header(page).getByRole("link", { name: "My trips" })
    ).toBeVisible();
    await expect(link).toHaveCount(0);
    await context.clearCookies();
    await signIn(page, email("admin"), "/");
    await expect(link).toHaveAttribute("href", LIST);
  });

  test("016 R10: no-store and noindex", async ({ page }) => {
    for (const kind of ["adminmixed", "user"]) {
      await page.context().clearCookies();
      await signIn(page, email(kind));
      for (const path of [LIST, DETAILS]) {
        const res = await page.goto(path);
        expect(res!.headers()["cache-control"], path).toContain("no-store");
        await expect(page.locator('meta[name="robots"]')).toHaveAttribute(
          "content",
          /noindex/
        );
      }
    }
  });
});

test.describe("016 R11", () => {
  test("016 R11: list of experiments", async ({ page }) => {
    await signIn(page, email("adminmixed"));
    const rows = page.getByRole("main").getByRole("listitem");
    // The API's order, and the start day in UTC whatever the browser's zone is.
    await expect(rows).toHaveText([
      "Average price per night, second tryRunningprice-display-2Started 29 Dec 2026 (UTC)Planned visitors: 3,841 control, 3,841 treatment",
      "No difference, 20,000 invented visitorsSimulatedStoppedsim-aa-checkStarted 20 Dec 2026 (UTC)Planned visitors: 1,204 control, 10,836 treatment",
      "Average price per night under the totalStoppedprice-displayStarted 1 Dec 2026 (UTC)Planned visitors: 3,841 control, 3,841 treatment",
    ]);
    await expect(page.getByText("No experiments yet")).toHaveCount(0);
    await rows
      .nth(1)
      .getByRole("link", { name: "No difference, 20,000 invented visitors" })
      .click();
    await expect(page).toHaveURL(`${LIST}/sim-aa-check`);
    await expect(
      page.getByRole("heading", { level: 1, name: "No difference" })
    ).toBeVisible();
  });

  test("016 R11: no experiments yet", async ({ page }) => {
    await signIn(page, email("admin"));
    await expect(page.getByText("No experiments yet")).toBeVisible();
    await expect(checkButton(page)).toBeVisible();
  });

  test("016 R11: a failed list can be tried again", async ({ page }) => {
    // Its first list fails: the one after signing in.
    await signIn(page, email("adminonce"));
    await expect(alert(page)).toContainText("We couldn't load the experiments");
    await expect(checkButton(page)).toHaveCount(0);
    await page.getByRole("link", { name: "Try again" }).click();
    await expect(page.getByText("No experiments yet")).toBeVisible();
  });
});

test.describe("016 R12", () => {
  for (const javaScriptEnabled of [true, false])
    test.describe(javaScriptEnabled ? "with JavaScript" : "without", () => {
      test.use({ javaScriptEnabled });

      test("016 R12: plan before start", async ({ page }) => {
        const admin = email("admin");
        await signIn(page, admin);
        await expect(page.getByLabel(LABELS.share)).toHaveValue("50");
        await expect(page.getByLabel(LABELS.rate)).toHaveValue("10");
        await expect(page.getByLabel(LABELS.rise)).toHaveValue("2");
        await expect(startButton(page)).toHaveCount(0);
        await fill(page, {
          description: "  First try ",
          share: "33",
          rate: "2.5",
          rise: "0.29",
        });
        await press(page, "Check the plan");
        await expect(
          page.getByText(
            "This needs 3,841 visitors in the control and 3,841 in the treatment."
          )
        ).toBeVisible();
        await expect(
          page.getByText("It can't be changed after it starts, only stopped.")
        ).toBeVisible();
        await expect(page.getByRole("definition")).toHaveText([
          "First try",
          "33%",
          "2.5%",
          "0.29 points",
        ]);
        const input = {
          description: "First try",
          treatmentPercent: 33,
          baselineBps: 250,
          minimumEffectBps: 29,
        };
        const plans = await posts(admin, `${LIST}/plan`);
        expect(plans.map((c) => c.body)).toEqual([
          { key: "price-display", ...input },
        ]);
        expect(await posts(admin, LIST)).toEqual([]);

        // Change keeps what was typed, and takes Start away until the next check.
        await press(page, "Change");
        await expect(page.getByLabel(LABELS.rate)).toHaveValue("2.5");
        await expect(startButton(page)).toHaveCount(0);
        await fill(page, { rate: "3" });
        await press(page, "Check the plan");
        await press(page, "Start experiment");
        await expect(page).toHaveURL(DETAILS);
        const created = await posts(admin, LIST);
        expect(created.map((c) => c.body)).toEqual([
          { key: "price-display", ...input, baselineBps: 300 },
        ]);
      });

      test("016 R12: field texts", async ({ page }) => {
        const admin = email("admin");
        await signIn(page, admin);
        const described = async (texts: Fields) => {
          for (const [f, label] of Object.entries(LABELS)) {
            const text = texts[f as keyof typeof LABELS];
            const input = page.getByLabel(label);
            await expect(input).toHaveAccessibleDescription(text ?? "");
            if (text)
              await expect(input).toHaveAttribute("aria-invalid", "true");
            else await expect(input).not.toHaveAttribute("aria-invalid");
          }
        };
        const ok = { description: "x", share: "50", rate: "10", rise: "2" };
        const TEXTS = {
          description: "Write 1 to 200 characters, without line breaks.",
          share: "Enter a whole number from 10 to 90.",
          rate: "Enter a rate from 0.1 to 90, with at most two decimals.",
          rise: "Enter 0.1 to 50 points, with at most two decimals.",
        };
        const cases: [Fields, Fields][] = [
          [
            { description: "x".repeat(201) },
            { description: TEXTS.description },
          ],
          [{ share: "10.5" }, { share: TEXTS.share }],
          [{ rate: "90.01" }, { rate: TEXTS.rate }],
          [{ rise: "0.09" }, { rise: TEXTS.rise }],
          [
            { rate: "60", rise: "40" },
            {
              rise: "The usual rate and the rise can't add up to more than 99%.",
            },
          ],
          [{ description: " ", share: "9", rate: "", rise: "2.555" }, TEXTS],
        ];
        for (const [typed, texts] of cases) {
          await fill(page, { ...ok, ...typed });
          await press(page, "Check the plan");
          await described(texts);
          // What was typed is still there.
          for (const [f, v] of Object.entries(typed))
            await expect(
              page.getByLabel(LABELS[f as keyof typeof LABELS])
            ).toHaveValue(v);
        }
        expect(await posts(admin, `${LIST}/plan`)).toEqual([]);
      });
    });

  test("016 R12: each field exactly once", async ({ page }) => {
    const admin = email("admin");
    await signIn(page, admin);
    for (const name of [
      "description",
      "treatmentPercent",
      "baselineBps",
      "minimumEffectBps",
    ])
      for (const change of ["repeat", "remove"] as const) {
        await page.reload();
        await fill(page, { description: "First try" });
        await page.locator(`input[name=${name}]`).evaluate((el, how) => {
          if (how === "repeat") el.after(el.cloneNode());
          else el.removeAttribute("name");
        }, change);
        await press(page, "Check the plan");
        await expect(alert(page)).toHaveText(GENERIC);
      }
    expect(await posts(admin, `${LIST}/plan`)).toEqual([]);
  });

  test("016 R12: the API refuses or fails a plan", async ({ page }) => {
    for (const kind of ["adminplanerror", "adminbadkey"]) {
      await signIn(page, email(kind));
      await fill(page, { description: "First try", rate: "7" });
      await press(page, "Check the plan");
      await expect(alert(page)).toHaveText(GENERIC);
      await expect(page.getByLabel(LABELS.rate)).toHaveValue("7");
      await expect(startButton(page)).toHaveCount(0);
    }
    await signIn(page, email("adminrefused"));
    await fill(page, { description: "First try" });
    await press(page, "Check the plan");
    await expect(page.getByLabel(LABELS.rate)).toHaveAccessibleDescription(
      "Enter a rate from 0.1 to 90, with at most two decimals."
    );
    await expect(startButton(page)).toHaveCount(0);
  });

  test("016 R12: the focus follows the step", async ({ page }) => {
    await signIn(page, email("admin"));
    await fill(page, { description: "First try" });
    // To the first wrong field, wherever Enter was pressed.
    await fill(page, { rate: "x", rise: "x" });
    await page.getByLabel(LABELS.rise).press("Enter");
    await expect(page.getByLabel(LABELS.rate)).toBeFocused();
    await fill(page, { rate: "10", rise: "2" });
    await page.getByLabel(LABELS.rise).press("Enter");
    await expect(page.getByRole("heading", { name: "The plan" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(startButton(page)).toBeFocused();
    await press(page, "Change");
    await expect(
      page.getByRole("heading", { name: "Start a price experiment" })
    ).toBeFocused();
    // A new page leaves the focus alone.
    await page.reload();
    await expect(checkButton(page)).toBeVisible();
    await expect(page.locator(":focus")).toHaveCount(0);
  });
});

test.describe("016 R13", () => {
  test("016 R13: start under the next key", async ({ page }) => {
    const admin = email("adminused");
    await toPlan(page, admin);
    // Two presses at once start one experiment.
    await startButton(page).dblclick();
    await expect(page).toHaveURL(`${LIST}/price-display-3`);
    await expect(
      page.getByRole("heading", { level: 1, name: "First try" })
    ).toBeVisible();
    const created = await posts(admin, LIST);
    expect(created.map((c) => (c.body as { key: string }).key)).toEqual([
      "price-display-3",
    ]);
    // Back shows the new one, not the list from before.
    await page.goBack();
    await expect(page.getByRole("link", { name: "First try" })).toBeVisible();
    await page.goForward();
    await header(page).getByRole("link", { name: "Experiments" }).click();
    await expect(page.getByRole("link", { name: "First try" })).toBeVisible();
  });

  const RUNNING =
    "The price experiment is already running. Stop it before you start another.";
  const UNKNOWN =
    "We don't know if it started. Reload the page before you try again.";
  for (const [kind, text, creates] of [
    ["adminrunning", RUNNING, 0],
    ["adminlater", GENERIC, 0], // the list fails
    ["admintaken", "Someone just started this experiment. Reload the page.", 1],
    ["admincreateerror", UNKNOWN, 1],
    ["adminhang", UNKNOWN, 1], // no answer within API_TIMEOUT_MS, and no retry
  ] as const)
    test(`016 R13: start under the next key (${kind})`, async ({ page }) => {
      const admin = email(kind);
      await toPlan(page, admin);
      await press(page, "Start experiment");
      await expect(alert(page)).toHaveText(text, { timeout: 10_000 });
      await expect(page).toHaveURL(LIST);
      // The plan is still there, for another try.
      await expect(startButton(page)).toBeEnabled();
      await expect(page.getByText("This needs 3,841 visitors")).toBeVisible();
      expect(await posts(admin, LIST)).toHaveLength(creates);
    });
});

test.describe("016 R17", () => {
  test("016 R17: simulated is labelled", async ({ page }) => {
    await signIn(page, email("adminmixed"));
    const badge = page.getByText("Simulated", { exact: true });
    await expect(badge).toHaveCount(1);
    await expect(
      page.getByRole("listitem").filter({ has: badge })
    ).toContainText("sim-aa-check");
    await page.goto(`${LIST}/sim-aa-check`);
    await expect(badge).toBeVisible();
    await page.goto(DETAILS);
    await expect(page.getByText("Stopped", { exact: true })).toBeVisible();
    await expect(badge).toHaveCount(0);
  });
});
