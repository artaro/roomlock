import { cookies } from "next/headers";

import { experimentsApi } from "@/lib/api/experiments";
import { leftVisitors } from "@/lib/api/session";
import { one } from "@/lib/form-fields";
import {
  CONSENT_COOKIE,
  isConsent,
  VISITOR_COOKIE,
  VISITOR_MAX_AGE,
} from "@/lib/visitor";

// "Allow", "No thanks" and the button on /privacy (spec 017 R22, R23). A route
// handler and not a Server Action: with JavaScript, Next.js 15.5 shows an
// action's result without a page load, and on the hotel page about one time in
// eight the banner then stayed on the screen until the next click.

const MAX_BODY = 16 * 1024; // bytes, the Server Actions' limit in next.config.ts
/** Each unlinking is an API call, and only an edited browser has several IDs. */
const MAX_IDS = 5;
/** The pages that show the banner, as a path that a Location header can hold. */
const BANNER_PAGE = /^\/(?:search(?:\?[!-~]*)?|hotels\/[!-~]*)$/;

const answer = (status: number) => new Response(null, { status });

/** True for a form on this site. Browsers send Origin with every POST. */
function isOwnForm({ headers }: Request): boolean {
  const origin = headers.get("origin");
  const host = headers.get("host");
  return (
    !!host && (origin === `https://${host}` || origin === `http://${host}`)
  );
}

export async function POST(request: Request) {
  if (!isOwnForm(request)) return answer(403);
  const length = request.headers.get("content-length");
  if (length === null || Number(length) > MAX_BODY) return answer(413);
  const form = await request.formData().catch(() => null);
  const choice = form && one(form, "consent");
  if (!form || !isConsent(choice)) return answer(400);

  let failed = false;
  const jar = await cookies();
  const cookie = {
    path: "/",
    httpOnly: true,
    sameSite: "lax",
    maxAge: VISITOR_MAX_AGE,
    secure: request.headers.get("x-forwarded-proto") === "https",
  } as const;
  // First the choice: it holds even if the rest fails.
  jar.set(CONSENT_COOKIE, choice, cookie);
  if (choice === "no") {
    const ids = await leftVisitors();
    failed = ids.length > MAX_IDS;
    for (const id of ids.slice(0, MAX_IDS))
      if ((await experimentsApi.unlinkVisitor(id)).kind !== "ok") {
        failed = true;
        break;
      }
    // The browser keeps the ID until our records don't have it any more, so
    // that /privacy can offer to remove it.
    if (!failed) jar.set(VISITOR_COOKIE, "", { ...cookie, maxAge: 0 });
  }
  const page = one(form, "page", BANNER_PAGE);
  return new Response(null, {
    status: 303,
    headers: {
      Location: page ?? (failed ? "/privacy?notice=failed" : "/privacy"),
    },
  });
}
