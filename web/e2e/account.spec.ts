import { type BrowserContext, expect, type Page } from "@playwright/test";

import { apiCalls, D, searchUrl, test } from "./helpers";

// Spec 011 PR 1: accounts against the fake API (e2e/mock-api.ts). The
// email's first word picks the fake API's behaviour; a random tail keeps
// each test's account and calls its own.
const PASSWORD = "correct horse battery";
const rand = () => Math.random().toString(36).slice(2, 10);
const email = (kind = "user") => `${kind}-${rand()}@example.com`;
/** A well-formed 43-character token with a tag in it, for cookie tests. */
const fakeToken = (tag: string) => (tag + "x".repeat(43)).slice(0, 43);

async function signIn(page: Page, address: string, next = "/") {
  await page.goto(
    next === "/" ? "/login" : `/login?next=${encodeURIComponent(next)}`
  );
  await page.getByLabel("Email").fill(address);
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("link", { name: "My trips" })).toBeVisible();
}

async function sessionCookie(context: BrowserContext) {
  return (await context.cookies()).find((c) => c.name === "roomlock_session");
}

const header = (page: Page) => page.getByRole("banner");

test.describe("011 R1", () => {
  test("011 R1: no session means no API call", async ({ page, context }) => {
    const tag = rand();
    // Malformed: not 43 characters.
    await context.addCookies([
      {
        name: "roomlock_session",
        value: `bad-${tag}`,
        url: "http://localhost:3123",
      },
    ]);
    await page.goto("/");
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toBeVisible();
    // Repeated: two well-formed values, both sent on /search.
    await context.clearCookies();
    await context.addCookies([
      {
        name: "roomlock_session",
        value: fakeToken(`a${tag}`),
        domain: "localhost",
        path: "/",
      },
      {
        name: "roomlock_session",
        value: fakeToken(`b${tag}`),
        domain: "localhost",
        path: "/search",
      },
    ]);
    await page.goto(searchUrl("Bangkok"));
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toBeVisible();
    const me = await apiCalls({ path: "/auth/me" });
    expect(me.filter((c) => c.cookie.includes(tag))).toEqual([]);

    // Signed in, with another cookie beside it: only the session is forwarded.
    await context.clearCookies();
    await context.addCookies([
      { name: "theme", value: `t${tag}`, url: "http://localhost:3123" },
    ]);
    await signIn(page, email());
    const token = (await sessionCookie(context))!.value;
    const mine = (await apiCalls({ path: "/auth/me" })).filter((c) =>
      c.cookie.includes(token)
    );
    expect(mine.length).toBeGreaterThan(0);
    for (const c of mine) expect(c.cookie).toBe(`roomlock_session=${token}`);
  });
});

test.describe("011 R2", () => {
  test("011 R2: sign-in sets an HttpOnly Lax cookie", async ({
    page,
    context,
  }) => {
    await signIn(page, email());
    const c = await sessionCookie(context);
    expect(c).toMatchObject({
      path: "/",
      httpOnly: true,
      sameSite: "Lax",
      secure: false,
    });
    expect(c!.value).toMatch(/^[A-Za-z0-9_-]{43}$/);
    expect(c!.expires - Date.now() / 1000).toBeGreaterThan(604800 - 60);
    // JavaScript in the page can't read it.
    expect(await page.evaluate(() => document.cookie)).not.toContain(
      "roomlock_session"
    );
  });
});

test.describe("011 R3", () => {
  test("011 R3: sign up redirects and signs in", async ({ page, context }) => {
    const next = `/search?city=Bangkok&${D()}&guests=2`;
    await page.goto(`/signup?next=${encodeURIComponent(next)}`);
    await expect(
      page.getByRole("heading", { level: 1, name: "Create an account" })
    ).toBeVisible();
    await expect(page.getByLabel("Password")).toHaveAttribute(
      "autocomplete",
      "new-password"
    );
    await expect(page.getByText("At least 12 characters")).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Sign in" }).last()
    ).toHaveAttribute("href", `/login?next=${encodeURIComponent(next)}`);
    await page.getByLabel("Email").fill(email());
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Create account" }).click();
    await page.waitForURL((u) => u.pathname + u.search === next);
    await expect(
      header(page).getByRole("link", { name: "My trips" })
    ).toBeVisible();
    expect(await sessionCookie(context)).toBeDefined();
  });

  test("011 R3: API field errors show under their field", async ({ page }) => {
    await page.goto("/signup");
    await page.getByLabel("Email").fill("nope");
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(page.getByLabel("Email")).toHaveAttribute(
      "aria-invalid",
      "true"
    );
    await expect(page.getByLabel("Email")).toHaveAccessibleDescription(
      "Use a made-up email. We never send real ones. Email must be a valid email address"
    );
    await page.getByLabel("Email").fill(email());
    await page.getByLabel("Password").fill("short");
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(
      page.getByText("Password must be at least 12 characters")
    ).toBeVisible();
    await expect(page.getByLabel("Password")).toHaveAttribute(
      "aria-invalid",
      "true"
    );
  });

  test("011 R3: existing email offers sign in", async ({ page }) => {
    await page.goto("/signup?next=%2Ftrips");
    await page.getByLabel("Email").fill(email("taken"));
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(
      page.getByText("An account with this email already exists.")
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Sign in instead" })
    ).toHaveAttribute("href", "/login?next=%2Ftrips");
  });

  test("011 R3: generic error keeps email and clears password", async ({
    page,
    context,
  }) => {
    for (const kind of ["error", "nocookie"]) {
      const address = email(kind);
      await page.goto("/signup");
      await page.getByLabel("Email").fill(address);
      await page.getByLabel("Password").fill(PASSWORD);
      await page.getByRole("button", { name: "Create account" }).click();
      await expect(
        page.getByText("Something went wrong on our side. Please try again.")
      ).toBeVisible();
      await expect(page.getByLabel("Email")).toHaveValue(address);
      await expect(page.getByLabel("Password")).toHaveValue("");
      expect(await sessionCookie(context), kind).toBeUndefined();
    }
  });
});

test.describe("011 R4", () => {
  test("011 R4: sign in redirects to next", async ({ page }) => {
    await page.goto("/login");
    await expect(page.getByLabel("Password")).toHaveAttribute(
      "autocomplete",
      "current-password"
    );
    await signIn(page, email(), `/hotels/3?${D()}&guests=2`);
    expect(new URL(page.url()).pathname).toBe("/hotels/3");
    // A next that leaves the site falls back to "/" and still signs in.
    await page.context().clearCookies();
    await page.goto("/login?next=%2F%2Fevil.example");
    await page.getByLabel("Email").fill(email());
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();
    await page.waitForURL("/");
  });

  test("011 R4: wrong password message", async ({ page, context }) => {
    const address = email();
    await page.goto("/login");
    await page.getByLabel("Email").fill(address);
    await page.getByLabel("Password").fill("not the password");
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page.getByText("Email or password is wrong.")).toBeVisible();
    await expect(page.getByLabel("Email")).toHaveValue(address);
    await expect(page.getByLabel("Password")).toHaveValue("");
    expect(await sessionCookie(context)).toBeUndefined();
  });

  test("011 R4: generic error keeps email and clears password", async ({
    page,
  }) => {
    const address = email("error");
    await page.goto("/login");
    await page.getByLabel("Email").fill(address);
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(
      page.getByText("Something went wrong on our side. Please try again.")
    ).toBeVisible();
    await expect(page.getByLabel("Email")).toHaveValue(address);
    await expect(page.getByLabel("Password")).toHaveValue("");
  });
});

test.describe("011 R6", () => {
  test("011 R6: header signed out links to sign in with next", async ({
    page,
  }) => {
    const url = searchUrl("Bangkok");
    await page.goto(url);
    const link = header(page).getByRole("link", { name: "Sign in" });
    const href = await link.getAttribute("href");
    const next = new URL(href!, "http://x").searchParams.get("next")!;
    expect(new URL(next, "http://x").searchParams.get("city")).toBe("Bangkok");
    expect(next.startsWith("/search?")).toBe(true);
    const hotel = `/hotels/2?${D()}&guests=2`;
    await page.goto(hotel);
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toHaveAttribute("href", `/login?next=${encodeURIComponent(hotel)}`);
    await page.goto("/");
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toHaveAttribute("href", "/login");
    await page.goto("/hotels/404");
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toHaveAttribute("href", "/login");
  });

  test("011 R6: header signed in shows My trips and Sign out", async ({
    page,
  }) => {
    const address = email();
    await signIn(page, address);
    for (const url of [
      "/",
      searchUrl("Bangkok"),
      `/hotels/1?${D()}&guests=2`,
      "/hotels/404",
    ]) {
      await page.goto(url);
      await expect(
        header(page).getByRole("link", { name: "My trips" })
      ).toHaveAttribute("href", "/trips");
      await expect(header(page).getByText(address)).toBeVisible();
      await expect(
        header(page).getByRole("button", { name: "Sign out" })
      ).toBeVisible();
    }
    await page.setViewportSize({ width: 375, height: 812 });
    await expect(header(page).getByText(address)).toBeHidden();
  });

  test("011 R6: header hides the account area when the API fails", async ({
    page,
  }) => {
    // The fake API signs this user in but fails GET /auth/me for them.
    await page.goto("/login");
    await page.getByLabel("Email").fill(email("meerror"));
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();
    await page.waitForURL("/");
    await page.goto(searchUrl("Bangkok"));
    await expect(
      page.getByRole("heading", { level: 1, name: "4+ hotels in Bangkok" })
    ).toBeVisible();
    await expect(header(page).getByRole("link")).toHaveCount(1); // the logo only
    await expect(header(page).getByRole("button")).toHaveCount(0);
  });

  test("011 R6: sign out clears the cookie", async ({ page, context }) => {
    const address = email();
    await signIn(page, address);
    const token = (await sessionCookie(context))!.value;
    await page.goto(searchUrl("Bangkok"));
    await header(page).getByRole("button", { name: "Sign out" }).click();
    await page.waitForURL("/");
    await expect(
      header(page).getByRole("link", { name: "Sign in" })
    ).toBeVisible();
    expect(await sessionCookie(context)).toBeUndefined();
    const out = (await apiCalls({ path: "/auth/logout" })).filter((c) =>
      c.cookie.includes(token)
    );
    expect(out).toHaveLength(1);
  });

  test("011 R6: failed sign out keeps the session", async ({
    page,
    context,
  }) => {
    await signIn(page, email("stuck"));
    const before = (await sessionCookie(context))!.value;
    await header(page).getByRole("button", { name: "Sign out" }).click();
    await expect(
      page.getByText("We couldn't sign you out. Please try again.")
    ).toBeVisible();
    expect((await sessionCookie(context))?.value).toBe(before);
    await page.reload();
    await expect(
      header(page).getByRole("link", { name: "My trips" })
    ).toBeVisible();
  });

  test("011 R6: mockups make no API call", async ({ page, context }) => {
    await signIn(page, email());
    const token = (await sessionCookie(context))!.value;
    const count = async () =>
      (await apiCalls({ path: "/auth/me" })).filter((c) =>
        c.cookie.includes(token)
      ).length;
    const before = await count();
    await page.goto("/design/mockups/search");
    await page.goto("/design/mockups/hotel");
    await expect(page.getByRole("banner")).toBeVisible();
    expect(await count()).toBe(before);
  });
});

test.describe("011 R7", () => {
  test("011 R7: signed-in visitor skips the sign-in page", async ({ page }) => {
    await signIn(page, email());
    await page.goto("/login?next=%2Fhotels%2F5");
    await page.waitForURL("/hotels/5");
    await page.goto("/signup");
    await page.waitForURL("/");
  });
});

test.describe("011 R17", () => {
  test("011 R17: forged origin is rejected", async ({ page, request }) => {
    const address = email();
    await page.goto("/login");
    // Capture the browser's own Server Action POST without sending it...
    let sent: { headers: Record<string, string>; body: Buffer } | undefined;
    await page.route("**/login", async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      sent = {
        headers: route.request().headers(),
        body: route.request().postDataBuffer()!,
      };
      await route.abort();
    });
    await page.getByLabel("Email").fill(address);
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect.poll(() => sent).toBeDefined();
    // ...then replay it as if from another site: rejected, no API call, no cookie.
    const forged = await request.post("/login", {
      headers: { ...sent!.headers, origin: "https://evil.example" },
      data: sent!.body,
      maxRedirects: 0,
    });
    expect(forged.status()).toBeGreaterThanOrEqual(400);
    expect(forged.headers()["set-cookie"]).toBeUndefined();
    const mine = async () =>
      (await apiCalls({ path: "/auth/login" })).filter(
        (c) => c.email === address
      );
    expect(await mine()).toEqual([]);
    // The same request from this site's origin goes through, so the test can fail.
    const real = await request.post("/login", {
      headers: sent!.headers,
      data: sent!.body,
      maxRedirects: 0,
    });
    expect(real.status()).toBe(303);
    expect(real.headers()["set-cookie"]).toContain("roomlock_session=");
    expect(await mine()).toHaveLength(1);
  });
});

test.describe("011 R18", () => {
  test("011 R18: account pages are no-store", async ({ request }) => {
    for (const path of ["/login", "/signup"]) {
      const res = await request.get(path);
      expect(res.status()).toBe(200);
      expect(res.headers()["cache-control"], path).toContain("no-store");
    }
  });

  test("011 R18: token never reaches the page", async ({ page, context }) => {
    const seen: string[] = [];
    page.on("console", (m) => seen.push(m.text()));
    page.on("response", async (r) => {
      const type = r.request().resourceType();
      if (type === "document" || type === "fetch")
        seen.push(r.url(), await r.text().catch(() => ""));
    });
    await signIn(page, email());
    const token = (await sessionCookie(context))!.value;
    for (const url of [
      "/",
      searchUrl("Bangkok"),
      `/hotels/1?${D()}&guests=2`,
      "/login",
    ])
      await page.goto(url);
    expect(seen.length).toBeGreaterThan(4);
    expect(seen.filter((s) => s.includes(token))).toEqual([]);
  });
});

test.describe("011 R21", () => {
  test("011 R21: no request leaves the origin", async ({ page, baseURL }) => {
    const foreign: string[] = [];
    page.on("request", (r) => {
      const url = new URL(r.url());
      if (
        url.protocol.startsWith("http") &&
        url.origin !== new URL(baseURL!).origin
      )
        foreign.push(r.url());
    });
    await page.goto("/signup");
    await page.getByLabel("Email").fill("nope");
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(
      page.getByText("Email must be a valid email address")
    ).toBeVisible();
    await signIn(page, email());
    await page.goto(searchUrl("Bangkok"));
    await header(page).getByRole("button", { name: "Sign out" }).click();
    await page.waitForURL("/");
    expect(foreign).toEqual([]);
  });
});

// Spec 021 R9: the fake API answers 429 to an email that starts with "limited".
test.describe("021 R9", () => {
  const TOO_MANY =
    "Too many attempts from your network. Wait a few minutes, then try again.";
  const alert = (page: Page) => page.getByRole("main").getByRole("alert");
  /** Submits the form and checks that it kept the email and emptied the password. */
  const submit = async (page: Page, path: string, button: string) => {
    const address = email("limited");
    await page.goto(path);
    await page.getByLabel("Email").fill(address);
    await page.getByLabel("Password").fill(PASSWORD);
    await page.getByRole("button", { name: button }).click();
    await expect(alert(page)).toBeVisible();
    await expect(page.getByLabel("Email")).toHaveValue(address);
    await expect(page.getByLabel("Password")).toHaveValue("");
  };

  for (const javaScriptEnabled of [true, false])
    test.describe(javaScriptEnabled ? "with JavaScript" : "without", () => {
      test.use({ javaScriptEnabled });

      test("021 R9: a refused sign-in shows the message in the form", async ({
        page,
      }) => {
        await submit(page, "/login", "Sign in");
        await expect(alert(page)).toHaveText(TOO_MANY);
      });

      test("021 R9: a refused sign-up shows the message in the form", async ({
        page,
      }) => {
        await submit(page, "/signup", "Create account");
        await expect(alert(page)).toHaveText(TOO_MANY);
      });
    });
});
