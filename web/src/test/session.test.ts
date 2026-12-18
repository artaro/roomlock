import { beforeEach, describe, expect, test, vi } from "vitest";

// Spec 011 R1, R2, R5, R17: the session relay, the `next` rule and the
// Server Action field checks, without a browser.
const state = vi.hoisted(() => ({
  cookie: "",
  set: vi.fn(),
}));
vi.mock("next/headers", () => ({
  headers: async () => new Headers({ cookie: state.cookie }),
  cookies: async () => ({ set: state.set }),
}));

import { clearSession, readSession, relaySetCookie } from "@/lib/api/session";
import { one } from "@/lib/form-fields";
import { loginHref, NEXT_MAX, pathWithQuery, safeNext } from "@/lib/safe-next";

const TOKEN = "A".repeat(20) + "b".repeat(20) + "_-9"; // 43 characters
const answer = (...setCookie: string[]) => {
  const h = new Headers();
  for (const c of setCookie) h.append("Set-Cookie", c);
  return new Response(null, { status: 200, headers: h });
};

beforeEach(() => {
  state.cookie = "";
  state.set.mockClear();
});

describe("011 R1", () => {
  test("011 R1: readSession accepts exactly one well-formed cookie", async () => {
    const cases: [string, string | undefined][] = [
      ["", undefined],
      [`roomlock_session=${TOKEN}`, TOKEN],
      [`theme=dark; roomlock_session=${TOKEN}; x=1`, TOKEN],
      [`roomlock_session=${TOKEN}; roomlock_session=${TOKEN}`, undefined], // repeated
      ["roomlock_session=", undefined], // empty
      [`roomlock_session=${TOKEN}x`, undefined], // 44 characters
      [`roomlock_session=${TOKEN.slice(1)}`, undefined], // 42 characters
      [`roomlock_session=${TOKEN.slice(1)}.`, undefined], // a character outside the set
      [`other_roomlock_session=${TOKEN}`, undefined], // another name
    ];
    for (const [cookie, want] of cases) {
      state.cookie = cookie;
      expect(await readSession(), cookie).toBe(want);
    }
  });
});

describe("011 R2", () => {
  test("011 R2: relaySetCookie copies value, Max-Age and Secure", async () => {
    expect(
      await relaySetCookie(
        answer(
          "other=1; Path=/",
          `roomlock_session=${TOKEN}; Path=/; Max-Age=604800; HttpOnly; SameSite=Lax`
        )
      )
    ).toBe(true);
    expect(state.set).toHaveBeenLastCalledWith("roomlock_session", TOKEN, {
      path: "/",
      httpOnly: true,
      sameSite: "lax",
      maxAge: 604800,
      secure: false,
    });
    await relaySetCookie(
      answer(
        `roomlock_session=${TOKEN}; Path=/; Max-Age=60; HttpOnly; Secure; SameSite=Lax`
      )
    );
    expect(state.set).toHaveBeenLastCalledWith(
      "roomlock_session",
      TOKEN,
      expect.objectContaining({ maxAge: 60, secure: true })
    );
  });

  test("011 R2: unusable Set-Cookie sets no cookie", async () => {
    for (const lines of [
      [],
      ["other=1; Max-Age=60"],
      ["roomlock_session=short; Max-Age=60"],
      [`roomlock_session=${TOKEN}`], // no Max-Age
      [`roomlock_session=${TOKEN}; Max-Age=0`],
      [`roomlock_session=${TOKEN}; Max-Age=-1`],
      [`roomlock_session=${TOKEN}; Max-Age=1.5`],
    ]) {
      expect(await relaySetCookie(answer(...lines)), lines.join()).toBe(false);
    }
    expect(state.set).not.toHaveBeenCalled();
  });

  test("011 R2: clearSession copies Secure from the sign-out answer", async () => {
    await clearSession(
      answer("roomlock_session=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax")
    );
    expect(state.set).toHaveBeenLastCalledWith("roomlock_session", "", {
      path: "/",
      httpOnly: true,
      sameSite: "lax",
      maxAge: 0,
      secure: false,
    });
    await clearSession(
      answer(
        "roomlock_session=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax"
      )
    );
    expect(state.set).toHaveBeenLastCalledWith(
      "roomlock_session",
      "",
      expect.objectContaining({ maxAge: 0, secure: true })
    );
  });
});

describe("011 R5", () => {
  test("011 R5: safeNext accepts local paths only", () => {
    const ok = [
      "/",
      "/trips",
      "/search?city=Bangkok&guests=2",
      "/a" + "b".repeat(NEXT_MAX - 2),
    ];
    for (const v of ok) expect(safeNext(v), v).toBe(v);
    expect(safeNext([" /trips"])).toBe("/");
    const bad: unknown[] = [
      undefined,
      [],
      ["/a", "/b"], // repeated
      "", // next=
      "/" + "a".repeat(NEXT_MAX), // 513 characters
      "trips",
      "https://evil.example",
      "//evil.example",
      "/\\evil.example",
      "/trips\n",
      "/tr ips",
      "/trips\u0000",
      "/trips\u007f",
      "/trips\u00a0", // no-break space is whitespace too
      42,
    ];
    for (const v of bad) expect(safeNext(v), JSON.stringify(v)).toBe("/");
    expect(safeNext(["/trips"])).toBe("/trips");
    expect(loginHref("/")).toBe("/login");
    expect(loginHref("/search?city=A B")).toBe(
      "/login?next=%2Fsearch%3Fcity%3DA%20B"
    );
    expect(
      pathWithQuery("/search", { city: "A", stars: ["4", "5"], x: undefined })
    ).toBe("/search?city=A&stars=4&stars=5");
  });
});

describe("011 R17", () => {
  test("011 R17: form fields need exactly one valid value", () => {
    const form = (pairs: [string, string | Blob][]) => {
      const f = new FormData();
      for (const [k, v] of pairs) f.append(k, v);
      return f;
    };
    expect(one(form([["email", "a@b.co"]]), "email")).toBe("a@b.co");
    expect(one(form([]), "email")).toBeUndefined();
    expect(
      one(
        form([
          ["email", "a"],
          ["email", "b"],
        ]),
        "email"
      )
    ).toBeUndefined();
    expect(one(form([["email", new Blob(["x"])]]), "email")).toBeUndefined();
    expect(one(form([["password", "é".repeat(512)]]), "password")).toBe(
      "é".repeat(512)
    ); // 1,024 bytes
    expect(
      one(form([["password", "é".repeat(512) + "x"]]), "password")
    ).toBeUndefined();
    expect(one(form([["id", "42"]]), "id", /^[1-9]\d{0,18}$/)).toBe("42");
    expect(one(form([["id", "042"]]), "id", /^[1-9]\d{0,18}$/)).toBeUndefined();
  });
});
