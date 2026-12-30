import { type NextRequest, NextResponse, userAgent } from "next/server";

import { pagePolicy } from "@/lib/page-policy";
import {
  cookieValues,
  VISITOR_COOKIE,
  VISITOR_ID,
  VISITOR_MAX_AGE,
  withVisitor,
} from "@/lib/visitor";

// Runs before every page request, and for no file (spec 017 section 6.5). It
// chooses two things that a visitor must not choose: the nonce that lets
// Next.js's own scripts run (R19), and the trace ID (R20). It also gives a new
// visitor their ID, because a page can't set a cookie while it renders (016 R1).

/** Kubernetes's health check, `/?probe`, leaves no trace. Next.js 15.5 shows it as `/?probe=`. */
const isProbe = ({ pathname, search }: URL) =>
  pathname === "/" && (search === "?probe" || search === "?probe=");

const BOT = /bot|crawl|spider|headless/i;

/** True for a request that gets a visitor ID (016 R1). */
function needsVisitor(request: NextRequest, cookie: string): boolean {
  const { pathname } = request.nextUrl;
  if (pathname !== "/search" && !pathname.startsWith("/hotels/")) return false;
  // A valid ID is never replaced, also when the cookie is repeated.
  if (cookieValues(cookie, VISITOR_COOKIE).some((v) => VISITOR_ID.test(v)))
    return false;
  const agent = request.headers.get("user-agent");
  return !!agent && !BOT.test(agent) && !userAgent(request).isBot;
}

export function middleware(request: NextRequest) {
  const policy = pagePolicy(btoa(crypto.randomUUID()));
  const headers = new Headers(request.headers);
  // Next.js reads the nonce from the request's policy and puts it on its scripts.
  headers.set("Content-Security-Policy", policy);
  if (!isProbe(request.nextUrl)) {
    const id = crypto.randomUUID().replaceAll("-", "");
    headers.set("traceparent", `00-${id}-${id.slice(0, 16)}-01`);
  }
  const cookie = request.headers.get("cookie") ?? "";
  const visitor = needsVisitor(request, cookie)
    ? crypto.randomUUID()
    : undefined;
  // This same request's page already reads the new ID.
  if (visitor) headers.set("cookie", withVisitor(cookie, visitor));
  const response = NextResponse.next({ request: { headers } });
  if (visitor)
    response.cookies.set(VISITOR_COOKIE, visitor, {
      path: "/",
      httpOnly: true,
      sameSite: "lax",
      maxAge: VISITOR_MAX_AGE,
      secure: request.headers.get("x-forwarded-proto") === "https",
    });
  response.headers.set("Content-Security-Policy", policy);
  return response;
}

// The paths left out get FILE_POLICY from next.config.ts.
export const config = {
  matcher: ["/((?!_next/static/|photos/|favicon\\.ico$).*)"],
};
