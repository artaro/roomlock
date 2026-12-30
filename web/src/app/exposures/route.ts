import { headers } from "next/headers";

import { experimentsApi, priceVariant } from "@/lib/api/experiments";
import { readVisitor } from "@/lib/api/session";
import { PRICE_KEY, type PriceVariant } from "@/lib/experiments";

// The browser says that a price was on the visitor's screen (spec 016 R5, with
// every answer in section 6.2). A route handler and not a Server Action:
// Next.js sends a page's actions one by one, so Reserve would wait for it.

const MAX_BODY = 1024; // bytes
const answer = (status: number) => new Response(null, { status });

/** The body's key and variant, or undefined when it isn't what the page sends. */
async function readShown(request: Request): Promise<PriceVariant | undefined> {
  const length = request.headers.get("content-length");
  if (length === null || Number(length) > MAX_BODY) return undefined;
  const body = (await request.json().catch(() => null)) as Record<
    string,
    unknown
  > | null;
  const experimentKey = body?.experimentKey;
  const variant = body?.variant;
  return typeof experimentKey === "string" &&
    PRICE_KEY.test(experimentKey) &&
    (variant === "control" || variant === "treatment")
    ? { experimentKey, variant }
    : undefined;
}

export async function POST(request: Request) {
  const shown = await readShown(request);
  if (!shown) return answer(400);
  const visitor = await readVisitor();
  if (!visitor) return answer(400);

  // A visitor's first tabs may each have shown another ID's variant (section 5).
  const now = await priceVariant(visitor);
  if (now.kind !== "ok") return answer(502);
  if (
    now.data?.experimentKey !== shown.experimentKey ||
    now.data.variant !== shown.variant
  )
    return answer(409);

  const out = await experimentsApi.recordExposure(
    shown.experimentKey,
    visitor,
    { clientAddress: (await headers()).get("x-real-ip") ?? undefined }
  );
  switch (out.kind) {
    case "ok":
      return answer(204);
    case "rate_limited":
      return answer(429);
    case "not_found":
    case "conflict":
      return answer(409);
    default:
      return answer(502);
  }
}
