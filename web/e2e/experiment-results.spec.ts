import { expect, type Page } from "@playwright/test";

import { experimentResults } from "../src/fixtures/experiments";
import {
  ADMINS_ONLY,
  email,
  EXPIRED,
  GENERIC,
  LIST,
  loginFor,
  signIn,
} from "./admins";
import { apiCalls, test } from "./helpers";

// Spec 016 PR 4: an experiment's result and Stop, against the fake API. Its
// admin "adminresults" has one experiment for each state, named by its key.
const at = (key: string) => `${LIST}/${key}`;
const main = (page: Page) => page.getByRole("main");
const card = (page: Page) => main(page).locator("[data-slot=card]");
const chart = (page: Page) => page.locator("[data-slot=interval-chart]");
const dialog = (page: Page) => page.getByRole("dialog");
const stopButton = (page: Page) =>
  page.getByRole("button", { name: "Stop", exact: true });
const badge = (page: Page, name: string) =>
  main(page).locator("[data-slot=badge]").getByText(name, { exact: true });

const PEEK =
  "We don't show which variant is ahead: stopping on a lucky day is how A/B tests go wrong.";
const WARNING = "The split looks wrong. Check for a bug that loses visitors.";
const RUNNING =
  "Visitors still see both variants. Stop it when you have decided.";
const INVENTED =
  "These visitors are invented. This tests the method and says nothing about Roomlock's guests.";
const HINT =
  "The p-value and the interval disagree, so this is a hint and not proof.";
const EQUAL =
  "This doesn't show that both are equal. This experiment can't tell them apart.";
const planned = (n: string) => `${n}, 3,841 planned`;
const FULL = [planned("4,459 visitors"), planned("4,541 visitors")];

/** Section 6.4's table: the headline, the lines under it, and each variant's lines. */
const STATES: Record<
  string,
  { title: string; lines: string[]; variants: string[]; rest: string[] }
> = {
  "no-visitors": {
    title: "No result yet",
    lines: [PEEK],
    variants: [planned("0 visitors"), planned("0 visitors")],
    rest: ["Booked, both variants together: 0"],
  },
  collecting: {
    title: "No result yet",
    lines: [PEEK],
    variants: [planned("2,459 visitors"), planned("1 visitor")],
    rest: ["Booked, both variants together: 294"],
  },
  "split-warning": {
    title: "No result yet",
    lines: [PEEK, WARNING],
    variants: [planned("2,459 visitors"), planned("2,101 visitors")],
    rest: ["Booked, both variants together: 280"],
  },
  // A p-value of exactly 0.001 isn't under it.
  "split-unlucky": {
    title: "No result yet",
    lines: [PEEK],
    variants: [planned("2,459 visitors"), planned("2,230 visitors")],
    rest: ["Booked, both variants together: 280"],
  },
  waiting: {
    title: "Result on 14 Dec 2026, 04:27 UTC",
    lines: [
      "Enough visitors have come. The last ones still have time to book.",
    ],
    variants: FULL,
    rest: ["Booked, both variants together: 511"],
  },
  "stopped-early": {
    title: "Stopped before there was a result",
    lines: [
      "This experiment can't give one any more. Start another to get an answer.",
    ],
    variants: [planned("2,459 visitors"), planned("2,431 visitors")],
    rest: ["Booked, both variants together: 294"],
  },
  "split-broken": {
    title: "No result: the split is broken",
    lines: [
      "One variant lost visitors, so its rate would mislead. Find the bug, then start again.",
      RUNNING,
    ],
    variants: FULL,
    rest: ["Booked, both variants together: 607"],
  },
  better: {
    title: "The treatment did better",
    lines: [RUNNING],
    variants: [
      `6.82%262 of the first 3,841 booked${FULL[0]}`,
      `9.19%353 of the first 3,841 booked${FULL[1]}`,
    ],
    rest: [
      "Difference+2.37 points, 95% interval +1.16 to +3.58",
      "P-value0.0001",
    ],
  },
  worse: {
    title: "The treatment did worse",
    lines: [RUNNING],
    variants: [
      `10.00%384 of the first 3,841 booked${FULL[0]}`,
      `6.77%260 of the first 3,841 booked${FULL[1]}`,
    ],
    rest: [
      "Difference−3.23 points, 95% interval −4.46 to −2.00",
      "P-valueunder 0.0001",
    ],
  },
  "no-difference": {
    title: "No clear difference",
    lines: [EQUAL, RUNNING],
    variants: [
      `10.00%384 of the first 3,841 booked${FULL[0]}`,
      `10.41%400 of the first 3,841 booked${FULL[1]}`,
    ],
    rest: [
      "Difference+0.42 points, 95% interval −0.94 to +1.77",
      "P-value0.5464",
    ],
  },
  "borderline-better": {
    title: "The treatment did better",
    lines: [HINT, RUNNING],
    variants: [
      "10.00%1,869 of the first 18,691 booked20,000 visitors, 18,691 planned",
      "11.41%237 of the first 2,077 booked2,222 visitors, 2,077 planned",
    ],
    rest: [
      "Difference+1.41 points, 95% interval −0.02 to +2.84",
      "P-value0.0433",
    ],
  },
  "borderline-none": {
    title: "No clear difference",
    lines: [HINT, EQUAL, RUNNING],
    variants: [
      "10.00%1,869 of the first 18,691 booked20,000 visitors, 18,691 planned",
      "8.76%182 of the first 2,077 booked2,222 visitors, 2,077 planned",
    ],
    rest: [
      "Difference−1.24 points, 95% interval −2.47 to 0.00",
      "P-value0.0512",
    ],
  },
  "nobody-booked": {
    title: "No clear difference",
    lines: [EQUAL, RUNNING],
    variants: [
      `0.00%0 of the first 3,841 booked${FULL[0]}`,
      `0.00%0 of the first 3,841 booked${FULL[1]}`,
    ],
    rest: [
      "Difference0.00 points",
      "P-value1.0000",
      "No interval: nobody booked, or everybody did.",
    ],
  },
};
const CHART = /(Treatment worse0Treatment better)?$/;

/** The whole card as text, so that nothing else can be on it. */
async function expectCard(page: Page, key: string, simulated: boolean) {
  const s = STATES[key];
  const borderline = s.lines.includes(HINT);
  // A simulated experiment is always stopped, and says that it is invented
  // after its headline's own line.
  const own = s.lines.filter((l) => l !== RUNNING && l !== WARNING);
  const text = [
    simulated ? `Simulated: ${s.title}` : s.title,
    borderline ? "Borderline" : "",
    ...own,
    simulated ? INVENTED : "",
    !simulated && s.lines.includes(RUNNING) ? RUNNING : "",
    s.lines.includes(WARNING) ? WARNING : "",
    `Control${s.variants[0]}`,
    `Treatment${s.variants[1]}`,
    ...s.rest,
  ].join("");
  await expect(card(page)).toHaveCount(1);
  await expect
    .poll(async () => (await card(page).textContent())!.replace(CHART, ""), key)
    .toBe(text);
}

test("016 R15: one headline per verdict", async ({ page }) => {
  // Every state of the fixtures is in the table above.
  expect(
    Object.keys(experimentResults).filter((k) => !k.startsWith("sim-"))
  ).toEqual(Object.keys(STATES));
  await signIn(page, email("adminresults"));
  for (const [key, s] of Object.entries(STATES)) {
    await page.goto(at(key));
    await expect(main(page).getByRole("heading", { level: 2 })).toHaveText(
      s.title
    );
    await expectCard(page, key, false);
  }
});

test("016 R15: nothing to peek at", async ({ page }) => {
  await signIn(page, email("adminresults"));
  for (const key of [
    "no-visitors",
    "collecting",
    "split-warning",
    "waiting",
    "stopped-early",
    "split-broken",
  ]) {
    // The whole answer: also what the browser gets and doesn't show.
    const html = await (await page.goto(at(key)))!.text();
    expect(html, key).toContain("both variants together");
    expect(html, key).not.toMatch(/\d\.\d\d%|95%|p-?value|interval|points/i);
    await expect(chart(page)).toHaveCount(0);
  }
});

test("016 R16: the chart shows the interval against 0", async ({ page }) => {
  await signIn(page, email("adminresults"));
  const middle = async (part: string) => {
    const box = (await chart(page).locator(part).boundingBox())!;
    return box.x + box.width / 2;
  };
  for (const [key, side] of [
    ["better", 1],
    ["worse", -1],
  ] as const) {
    await page.goto(at(key));
    const whole = (await chart(page).boundingBox())!;
    const zero = await middle("line >> nth=0");
    const [low, high] = [
      await middle("line >> nth=2"),
      await middle("line >> nth=3"),
    ];
    const point = await middle("circle");
    expect(zero).toBeCloseTo(whole.x + whole.width / 2, 0);
    expect(Math.sign(point - zero)).toBe(side);
    expect(low).toBeLessThan(point);
    expect(high).toBeGreaterThan(point);
    // The whole interval is on one side of 0, and on the card.
    expect(Math.sign(low - zero)).toBe(side);
    expect(Math.sign(high - zero)).toBe(side);
    expect(low).toBeGreaterThan(whole.x);
    expect(high).toBeLessThan(whole.x + whole.width);
    // To scale: 0.0116 to 0.0358, or -0.0446 to -0.02.
    const near = side === 1 ? low : high;
    const far = side === 1 ? high : low;
    expect((near - zero) / (far - zero)).toBeCloseTo(
      side === 1 ? 0.0115660251 / 0.0358174688 : 0.02 / 0.0446,
      1
    );
    await expect(chart(page)).toHaveAttribute("aria-hidden", "true");
  }
  await page.goto(at("nobody-booked"));
  await expect(card(page)).toBeVisible();
  await expect(chart(page)).toHaveCount(0);
});

test("016 R17: simulated is labelled for every verdict", async ({ page }) => {
  await signIn(page, email("adminresults"));
  const rows = main(page).getByRole("listitem");
  await expect(rows).toHaveCount(Object.keys(experimentResults).length);
  for (const key of Object.keys(STATES))
    for (const simulated of [true, false])
      await expect(
        rows
          .filter({
            has: page.getByText(simulated ? `sim-${key}` : key, {
              exact: true,
            }),
          })
          .locator("[data-slot=badge]")
          .getByText("Simulated", { exact: true })
      ).toHaveCount(simulated ? 1 : 0);
  for (const key of Object.keys(STATES)) {
    await page.goto(at(`sim-${key}`));
    await expect(badge(page, "Simulated")).toBeVisible();
    await expectCard(page, key, true);
  }
});

// ---- R14: Stop ----

const stopsOf = async (admin: string) =>
  (await apiCalls({ email: admin })).filter((c) => c.path.endsWith("/stop"));

test("016 R14: stop asks first", async ({ page }) => {
  const admin = email("adminresults");
  await signIn(page, admin);
  for (const [key, text, after] of [
    [
      "collecting",
      "You won't get a result, now or later.",
      "Stopped before there was a result",
    ],
    // Enough visitors, but no verdict yet: a stop still loses it.
    [
      "waiting",
      "You won't get a result, now or later.",
      "Stopped before there was a result",
    ],
    [
      "better",
      "The result stays. Everyone sees the control again.",
      "The treatment did better",
    ],
    [
      "split-broken",
      "The result stays. Everyone sees the control again.",
      "No result: the split is broken",
    ],
  ]) {
    const before = (await stopsOf(admin)).length;
    await page.goto(at(key));
    // Closed by the button, then by Escape: nothing is sent.
    for (const close of [
      () => page.getByRole("button", { name: "Keep it running" }).click(),
      () => page.keyboard.press("Escape"),
    ]) {
      await stopButton(page).click();
      await expect(dialog(page)).toContainText(text);
      await close();
      await expect(dialog(page)).toHaveCount(0);
      await expect(stopButton(page)).toBeFocused();
    }
    expect(await stopsOf(admin)).toHaveLength(before);
    await expect(badge(page, "Running")).toBeVisible();

    await stopButton(page).click();
    await page.getByRole("button", { name: "Stop experiment" }).dblclick();
    await expect(badge(page, "Stopped")).toBeVisible();
    await expect(dialog(page)).toHaveCount(0);
    await expect(stopButton(page)).toHaveCount(0);
    const heading = page.getByRole("heading", { level: 2, name: after });
    await expect(heading).toBeVisible();
    await expect(heading).toBeFocused();
    await expect(page.getByText(RUNNING)).toHaveCount(0);
    const calls = (await stopsOf(admin)).slice(before);
    expect(calls.map((c) => c.path)).toEqual([`${at(key)}/stop`]);
  }
  // One that is already stopped has nothing to stop.
  await page.goto(at("stopped-early"));
  await expect(badge(page, "Stopped")).toBeVisible();
  await expect(stopButton(page)).toHaveCount(0);
});

test("016 R14: stop asks first (no answer once)", async ({ page }) => {
  const admin = email("adminstoponce");
  await signIn(page, admin, at("collecting"));
  await stopButton(page).click();
  await page.getByRole("button", { name: "Stop experiment" }).click();
  // Until the API answers, it isn't shown as stopped, and the dialog stays.
  const waiting = page.getByRole("button", { name: "Stopping…" });
  await expect(waiting).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(waiting).toBeVisible();
  await expect(page.getByText("Running", { exact: true })).toBeVisible();
  await expect(badge(page, "Stopped")).toBeVisible({ timeout: 10_000 });
  expect(await stopsOf(admin)).toHaveLength(2);
});

test("016 R14: stop asks first (no answer twice)", async ({ page }) => {
  const admin = email("adminstopfail");
  await signIn(page, admin, at("collecting"));
  await stopButton(page).click();
  await page.getByRole("button", { name: "Stop experiment" }).click();
  const alert = dialog(page).getByRole("alert");
  await expect(alert).toHaveText("We couldn't stop it. Please try again.");
  expect(await stopsOf(admin)).toHaveLength(2);
  await expect(
    page.getByRole("button", { name: "Stop experiment" })
  ).toBeEnabled();
  // Opened again, the old error is gone; a new try shows its own.
  await page.keyboard.press("Escape");
  await expect(badge(page, "Running")).toBeVisible();
  await stopButton(page).click();
  await expect(dialog(page)).toBeVisible();
  await expect(alert).toHaveCount(0);
  await page.getByRole("button", { name: "Stop experiment" }).click();
  await expect(alert).toBeVisible();
  expect(await stopsOf(admin)).toHaveLength(4);
});

test("016 R14: a malformed or repeated key stops nothing", async ({ page }) => {
  const admin = email("adminresults");
  await signIn(page, admin);
  for (const change of ["malform", "repeat", "remove"]) {
    await page.goto(at("collecting"));
    await stopButton(page).click();
    await dialog(page)
      .locator("input[name=key]")
      .evaluate((el, how) => {
        if (how === "malform") (el as HTMLInputElement).value = "../better";
        else if (how === "repeat") el.after(el.cloneNode());
        else el.removeAttribute("name");
      }, change);
    await page.getByRole("button", { name: "Stop experiment" }).click();
    await expect(dialog(page).getByRole("alert")).toHaveText(GENERIC);
  }
  expect(await stopsOf(admin)).toEqual([]);
});

test("016 R10: admins only (Stop)", async ({ page, context, browser }) => {
  const other = await browser.newContext({ baseURL: "http://localhost:3123" });
  const guest = email("user");
  await signIn(await other.newPage(), guest);
  const guestCookies = await other.cookies();
  // Another admin, whose list has no such experiment.
  const stranger = email("admin");
  await signIn(await other.newPage(), stranger);
  const strangerCookies = await other.cookies();
  await other.close();

  const admin = email("adminresults");
  for (const cookies of [guestCookies, strangerCookies, [], EXPIRED]) {
    await signIn(page, admin, at("collecting"));
    await stopButton(page).click();
    await context.clearCookies();
    await context.addCookies(cookies);
    await page.getByRole("button", { name: "Stop experiment" }).click();
    if (cookies === guestCookies)
      await expect(
        page.getByRole("heading", { level: 1, name: ADMINS_ONLY })
      ).toBeVisible();
    else if (cookies === strangerCookies)
      await expect(
        page.getByRole("heading", { name: "We couldn't find this experiment" })
      ).toBeVisible();
    else await expect(page).toHaveURL(loginFor(at("collecting")));
  }
  expect(await stopsOf(admin)).toEqual([]);
  expect(await stopsOf(guest)).toHaveLength(1);
});
