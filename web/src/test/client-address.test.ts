import { expect, test, vi } from "vitest";

// Spec 021 R7: the sign-in and sign-up actions pass the visitor's address,
// which Traefik wrote into X-Real-Ip, to the API. Of the other calls, only
// POST /exposures does (016 R6, e2e/price-experiment.spec.ts).
const state = vi.hoisted(() => ({ headers: {} as Record<string, string> }));
vi.mock("next/headers", () => ({
  headers: async () => new Headers(state.headers),
  cookies: async () => ({ set: vi.fn() }),
}));

import {
  logInAction,
  signOutAction,
  signUpAction,
} from "@/app/account-actions";
import { getMe } from "@/lib/api/account";
import { INITIAL_AUTH } from "@/lib/auth-state";

test("021 R7: sign-in and sign-up pass on X-Real-Ip only", async () => {
  const sent = new Map<string, Headers>();
  vi.stubGlobal("fetch", async (r: Request) => {
    sent.set(new URL(r.url).pathname, r.headers);
    return Response.json({ error: "unauthorized" }, { status: 401 });
  });
  const form = new FormData();
  form.set("email", "guest@example.com");
  form.set("password", "correct horse battery");

  state.headers = {
    "x-real-ip": "203.0.113.7",
    "x-forwarded-for": "198.51.100.1",
  };
  await logInAction(INITIAL_AUTH, form);
  await signUpAction(INITIAL_AUTH, form);
  await signOutAction();
  await getMe("A".repeat(43));
  const seen = (header: string) =>
    Object.fromEntries([...sent].map(([path, h]) => [path, h.get(header)]));
  expect(seen("x-real-ip")).toEqual({
    "/auth/login": "203.0.113.7",
    "/auth/signup": "203.0.113.7",
    "/auth/logout": null,
    "/auth/me": null,
  });
  expect(Object.values(seen("x-forwarded-for"))).toEqual(Array(4).fill(null));

  // Without the header nothing takes its place: the API then falls back.
  state.headers = { "x-forwarded-for": "198.51.100.1" };
  await logInAction(INITIAL_AUTH, form);
  expect(sent.get("/auth/login")!.get("x-real-ip")).toBeNull();
  vi.unstubAllGlobals();
});
