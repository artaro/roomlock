import type { Page } from "@playwright/test";

// Accounts of spec 016's admin pages. The email's first word picks the fake
// API's behaviour (mock-api.ts), and a random tail gives each test its own.
export const PASSWORD = "correct horse battery";
export const LIST = "/admin/experiments";
export const ADMINS_ONLY = "This page is for admins.";
export const GENERIC = "Something went wrong on our side. Please try again.";
export const email = (kind: string) =>
  `${kind}-${Math.random().toString(36).slice(2, 10)}@example.com`;

export const loginFor = (path: string) =>
  `/login?next=${encodeURIComponent(path)}`;

/** Signs in as `address`, whoever was signed in before, and lands on `path`. */
export async function signIn(
  page: Page,
  address: string,
  path = LIST,
  password = PASSWORD
) {
  await page.context().clearCookies();
  await page.goto(loginFor(path));
  await page.getByLabel("Email").fill(address);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(path);
}

/** Well formed, but the API answers it with a 401. */
export const EXPIRED = [
  {
    name: "roomlock_session",
    value: "x".repeat(43),
    url: "http://localhost:3123",
  },
];
