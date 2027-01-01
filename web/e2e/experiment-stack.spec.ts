import { expect, type Page } from "@playwright/test";

import { LIST, signIn } from "./admins";
import { randomAddress, stackTest as test, utcDay } from "./helpers";

// Spec 016 R5 on the real stack: the first experiment, from Start to Stop. It
// runs after stack.spec.ts, because a running experiment changes the hotel page
// for everyone. Its admin exists already: sign up, then /promote (ci.yml).
const API_URL = process.env.API_URL ?? "http://localhost:8080";
const ADMIN = process.env.STACK_ADMIN_EMAIL ?? "stack-admin@example.com";
const PASSWORD = process.env.STACK_ADMIN_PASSWORD ?? "correct horse battery";

type Listed = { data: { key: string; stoppedAt: string | null }[] };

/** Straight to the API, so that it also works when the pages don't. */
async function stopPriceExperiments() {
  const headers = {
    "Content-Type": "application/json",
    "X-Real-Ip": randomAddress(),
  };
  const login = await fetch(`${API_URL}/auth/login`, {
    method: "POST",
    headers,
    body: JSON.stringify({ email: ADMIN, password: PASSWORD }),
  });
  expect(login.status, "the admin can sign in to the API").toBe(200);
  const Cookie = login.headers.getSetCookie()[0].split(";")[0];
  const list = await fetch(`${API_URL}${LIST}`, { headers: { Cookie } });
  expect(list.status, "the account is an admin").toBe(200);
  for (const e of ((await list.json()) as Listed).data)
    if (e.key.startsWith("price-display") && e.stoppedAt === null)
      await fetch(`${API_URL}${LIST}/${e.key}/stop`, {
        method: "POST",
        headers: { Cookie },
      });
}
// Before: an earlier run that was killed. After: also when the test fails.
test.beforeEach(stopPriceExperiments);
test.afterEach(stopPriceExperiments);

const average = (page: Page) => page.getByText(/^avg ฿/);

test("016 R5: one visitor on the real stack", async ({ page, browser }) => {
  await signIn(page, ADMIN, LIST, PASSWORD);
  await page.getByLabel("Description").fill("Real stack test");
  await page.getByRole("button", { name: "Check the plan" }).click();
  await page.getByRole("button", { name: "Start experiment" }).click();
  await page.waitForURL(/\/admin\/experiments\/price-display(-\d+)?$/);
  const key = new URL(page.url()).pathname.split("/").pop();
  await expect(page.getByText("0 visitors, 3,841 planned")).toHaveCount(2);

  const context = await browser.newContext({
    extraHTTPHeaders: { "X-Real-Ip": randomAddress() },
  });
  const visitor = await context.newPage();
  const stay = `checkIn=${utcDay(14)}&checkOut=${utcDay(16)}&guests=2`;
  await visitor.goto(`/search?city=Bangkok&${stay}`);
  const hotel = await visitor
    .getByRole("link", { name: /^See rooms at / })
    .first()
    .getAttribute("href");
  const total = visitor.getByText("total, 2 nights");
  // Nobody is in the experiment before they allow it (017 R21).
  await visitor.goto(hotel!);
  await expect(total.first()).toBeVisible();
  await expect(average(visitor)).toHaveCount(0);
  const answered = visitor.waitForResponse("**/exposures");
  await visitor.getByRole("button", { name: "Allow" }).click();
  await expect(visitor.getByText("Can we count your visit?")).toHaveCount(0);
  await expect(total.first()).toBeVisible();
  const prices = await total.count();
  // Both variants have the line; only the treatment shows it.
  await expect(average(visitor)).toHaveCount(prices);
  await average(visitor).first().scrollIntoViewIfNeeded();
  const answer = await answered;
  expect(answer.status()).toBe(204);
  const sent = answer.request().postDataJSON() as {
    experimentKey: string;
    variant: string;
  };
  expect(sent.experimentKey).toBe(key);
  await expect(average(visitor).first()).toBeVisible({
    visible: sent.variant === "treatment",
  });

  // The same visitor counts once, in the variant that they saw.
  const again = visitor.waitForResponse("**/exposures");
  await visitor.reload();
  await expect(total.first()).toBeVisible();
  await average(visitor).first().scrollIntoViewIfNeeded();
  expect((await again).status()).toBe(204);
  await page.reload();
  const variant = (name: string) =>
    page
      .locator("section")
      .filter({ has: page.getByRole("heading", { level: 3, name }) });
  const [seen, other] =
    sent.variant === "treatment"
      ? ["Treatment", "Control"]
      : ["Control", "Treatment"];
  await expect(variant(seen)).toContainText("1 visitor, 3,841 planned");
  await expect(variant(other)).toContainText("0 visitors, 3,841 planned");
  await expect(page.getByRole("heading", { level: 2 })).toHaveText(
    "No result yet"
  );

  await page.getByRole("button", { name: "Stop", exact: true }).click();
  await page.getByRole("button", { name: "Stop experiment" }).click();
  await expect(page.getByRole("heading", { level: 2 })).toHaveText(
    "Stopped before there was a result"
  );
  // Today's page again: the line is gone, and so is its space.
  await visitor.reload();
  await expect(total.first()).toBeVisible();
  await expect(average(visitor)).toHaveCount(0);
  await context.close();
});
