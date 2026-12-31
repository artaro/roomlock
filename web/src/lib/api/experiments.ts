import "server-only";

import { PRICE_KEY, type PriceVariant } from "@/lib/experiments";

import { withOneRetry } from "./bookings";
import { type CallOptions, makeApi, type Outcome } from "./client";

// Experiments for the hotel page and POST /exposures (spec 016 section 6.2), and
// for the admin pages and actions.
export const experimentsApi = makeApi();

/** The visitor's variant in the running price experiment; undefined when none runs (R2). */
export async function priceVariant(
  visitor: string,
  opts: CallOptions = {}
): Promise<Outcome<PriceVariant | undefined>> {
  const out = await experimentsApi.listAssignments(visitor, opts);
  if (out.kind !== "ok") return out;
  const first = out.data.data.find((a) => PRICE_KEY.test(a.experimentKey));
  return { ...out, data: first };
}

/** Stops an experiment, with one retry: stopping twice is harmless (R14, 015 R9). */
export function stopExperiment(
  key: string,
  session: string,
  api: Pick<ReturnType<typeof makeApi>, "stopExperiment"> = experimentsApi
) {
  return withOneRetry(() => api.stopExperiment(key, { session }));
}
