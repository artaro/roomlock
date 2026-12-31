import "server-only";

import { cookies, headers } from "next/headers";

import {
  cookieValues,
  readConsent,
  VISITOR_COOKIE,
  VISITOR_ID,
} from "@/lib/visitor";

// The session between the browser, this server and the API (spec 011 R1, R2).
// The Go API is internal, so Next.js carries its HttpOnly cookie both ways
// and no script in the page ever sees the token.

export const SESSION_COOKIE = "roomlock_session";
export const TOKEN = /^[A-Za-z0-9_-]{43}$/;

/** The token values of every roomlock_session cookie in a Cookie header. */
export function sessionValues(cookieHeader: string): string[] {
  return cookieValues(cookieHeader, SESSION_COOKIE);
}

/**
 * The browser's session token, or undefined when it sent none, several or a
 * malformed one (R1), so the caller treats it as signed out without asking
 * the API. Reads the raw header: cookies() keeps one value per name, so a
 * repeated cookie would be missed.
 */
export async function readSession(): Promise<string | undefined> {
  const values = sessionValues((await headers()).get("cookie") ?? "");
  return values.length === 1 && TOKEN.test(values[0]) ? values[0] : undefined;
}

/**
 * The visitor's ID, or undefined when the visitor didn't allow one (spec 017
 * R21) or the browser sent none, several or a malformed one (spec 016 section
 * 6.1). Never a prop: it must not reach the page (R8).
 */
export async function readVisitor(): Promise<string | undefined> {
  const cookie = (await headers()).get("cookie") ?? "";
  if (readConsent(cookie) !== "allow") return undefined;
  const values = cookieValues(cookie, VISITOR_COOKIE);
  return values.length === 1 && VISITOR_ID.test(values[0])
    ? values[0]
    : undefined;
}

/**
 * Every visitor ID that the browser still has, whatever the visitor chose: only
 * to remove them (017 R23). A browser has at most one, unless someone edits it.
 */
export async function leftVisitors(): Promise<string[]> {
  const values = cookieValues(
    (await headers()).get("cookie") ?? "",
    VISITOR_COOKIE
  );
  return [...new Set(values)].filter((v) => VISITOR_ID.test(v));
}

type ParsedCookie = { value: string; maxAge?: number; secure: boolean };

/** The API's roomlock_session Set-Cookie line, or undefined if it sent none. */
export function parseSessionSetCookie(
  lines: string[]
): ParsedCookie | undefined {
  for (const line of lines) {
    const [pair, ...attrs] = line.split(";").map((s) => s.trim());
    const eq = pair.indexOf("=");
    if (eq < 0 || pair.slice(0, eq) !== SESSION_COOKIE) continue;
    const maxAge = attrs.find((a) => /^max-age=-?\d+$/i.test(a));
    return {
      value: pair.slice(eq + 1),
      maxAge: maxAge === undefined ? undefined : Number(maxAge.split("=")[1]),
      secure: attrs.some((a) => a.toLowerCase() === "secure"),
    };
  }
  return undefined;
}

const BASE = { path: "/", httpOnly: true, sameSite: "lax" } as const;

/**
 * Copies the API's session cookie from a sign-up or sign-in answer onto this
 * server's response (R2): same value and Max-Age, Secure exactly when the API
 * sent it. False, and no cookie set, when the line is missing or unusable.
 */
export async function relaySetCookie(res: Response): Promise<boolean> {
  const c = parseSessionSetCookie(res.headers.getSetCookie());
  if (!c || !TOKEN.test(c.value) || c.maxAge === undefined || c.maxAge < 1)
    return false;
  (await cookies()).set(SESSION_COOKIE, c.value, {
    ...BASE,
    maxAge: c.maxAge,
    secure: c.secure,
  });
  return true;
}

/** Deletes the browser's session cookie after the API's 204 to a sign-out (R2). */
export async function clearSession(res: Response): Promise<void> {
  const secure =
    parseSessionSetCookie(res.headers.getSetCookie())?.secure ?? false;
  (await cookies()).set(SESSION_COOKIE, "", { ...BASE, maxAge: 0, secure });
}
