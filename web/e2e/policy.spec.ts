import { type APIResponse, expect } from "@playwright/test";

import { mockupUrl, searchUrl, test } from "./helpers";

// Spec 017 R19: which scripts may run. That no page breaks its own policy is
// checked by helpers.ts's `test`, in every spec.

const policies = (res: APIResponse) =>
  res
    .headersArray()
    .filter((h) => h.name.toLowerCase() === "content-security-policy")
    .map((h) => h.value);
const PAGE_POLICY =
  /^default-src 'self'; script-src 'self' 'nonce-([\w+/=]{20,})' 'strict-dynamic'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'$/;
const FILE_POLICY = "default-src 'none'; frame-ancestors 'none'";

test("017 R19: injected scripts do not run", async ({ page, violations }) => {
  // What an injection bug would send: the server's own response and policy, with
  // an attacker's HTML in it.
  const url = searchUrl("Bangkok");
  await page.route(`**${url}`, async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(
      /<body[^>]*>/,
      `$&<script>window.name += "inline"</script>
      <script src="/photos/none.js"></script>
      <img src="/photos/none.webp" onerror="window.name += 'handler'">`
    );
    await route.fulfill({ response, body });
  });
  await page.goto(url);
  // Made and pressed at once, because React removes elements it doesn't know.
  await page.evaluate(() => {
    const link = document.createElement("a");
    link.href = "javascript:void(window.name += 'link')";
    document.body.append(link);
    link.click();
  });
  // The inline script, the file, the handler and the link.
  await expect.poll(() => violations.length).toBe(4);
  expect(await page.evaluate(() => window.name)).toBe("");
  violations.length = 0;
});

test("017 R19: one policy per response", async ({ request }) => {
  const nonces = new Set<string>();
  const urls = [
    "/",
    "/?probe",
    searchUrl("Bangkok"),
    "/hotels/1",
    "/hotels/404",
    "/login",
    "/privacy",
    "/signup",
    "/trips",
    "/checkout/1",
    "/admin/experiments",
    "/admin/experiments/price-display",
    "/design",
    mockupUrl("search", "results"),
    mockupUrl("hotel", "available"),
    "/unknown",
    // Almost the names of what the middleware skips.
    "/photos",
    "/photosx",
    "/Photos/unknown",
    "/favicon.icon",
    "/faviconXico",
    "/_next/static",
    "/_next/unknown",
  ];
  for (const url of [...urls, ...urls]) {
    const res = await request.get(url);
    const [policy, ...others] = policies(res);
    expect(others, url).toEqual([]);
    expect(policy, url).toMatch(PAGE_POLICY);
    const nonce = PAGE_POLICY.exec(policy)![1];
    nonces.add(nonce);
    // A page built in advance has scripts without a nonce, or with an old one.
    const scripts = (await res.text()).match(/<script\b[^>]*>/g) ?? [];
    expect(scripts.length, url).toBeGreaterThan(0);
    for (const script of scripts)
      expect(script, url).toContain(`nonce="${nonce}"`);
  }
  expect(nonces.size).toBe(2 * urls.length);
});

test("017 R19: files run nothing", async ({ request }) => {
  const home = await (await request.get("/")).text();
  const script = /\/_next\/static\/[^"]+\.js/.exec(home)![0];
  for (const url of [script, "/photos/hotel-01-640.webp", "/favicon.ico"]) {
    const res = await request.get(url);
    expect(res.status(), url).toBe(200);
    expect(policies(res), url).toEqual([FILE_POLICY]);
  }
  const unknown = [
    "/_next/static/unknown.js",
    "/photos/unknown.webp",
    "/photos/a/b",
    "/photos/..%2flogin",
  ];
  const action = { "Next-Action": "7f".padEnd(42, "0") };
  for (const url of unknown)
    for (const res of [
      await request.get(url),
      await request.post(url, { headers: action, data: "[]" }),
    ]) {
      expect(res.status(), url).toBe(404);
      expect(res.headers()["content-type"], url).toMatch(/^text\/plain/);
      expect(await res.text(), url).toBe("Not Found");
      expect(policies(res), url).toEqual([FILE_POLICY]);
    }
  // A Server Action sent to a real file doesn't run either.
  for (const url of [script, "/photos/hotel-01-640.webp"]) {
    const res = await request.post(url, { headers: action, data: "[]" });
    expect(res.status(), url).toBe(405);
    expect(policies(res), url).toEqual([FILE_POLICY]);
  }
});
