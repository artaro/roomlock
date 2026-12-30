import { type NextRequest, NextResponse } from "next/server";

import { pagePolicy } from "@/lib/page-policy";

// Runs before every page request, and for no file (spec 017 section 6.5). It
// chooses two things that a visitor must not choose: the nonce that lets
// Next.js's own scripts run (R19), and the trace ID (R20).

/** Kubernetes's health check, `/?probe`, leaves no trace. Next.js 15.5 shows it as `/?probe=`. */
const isProbe = ({ pathname, search }: URL) =>
  pathname === "/" && (search === "?probe" || search === "?probe=");

export function middleware(request: NextRequest) {
  const policy = pagePolicy(btoa(crypto.randomUUID()));
  const headers = new Headers(request.headers);
  // Next.js reads the nonce from the request's policy and puts it on its scripts.
  headers.set("Content-Security-Policy", policy);
  if (!isProbe(request.nextUrl)) {
    const id = crypto.randomUUID().replaceAll("-", "");
    headers.set("traceparent", `00-${id}-${id.slice(0, 16)}-01`);
  }
  const response = NextResponse.next({ request: { headers } });
  response.headers.set("Content-Security-Policy", policy);
  return response;
}

// The paths left out get FILE_POLICY from next.config.ts.
export const config = {
  matcher: ["/((?!_next/static/|photos/|favicon\\.ico$).*)"],
};
