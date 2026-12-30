import type { components } from "@/lib/api/schema";

// Experiments that the site's code knows about (spec 016 section 6.3). A key is
// used only once, so running the price experiment again takes the next number.

/** The price experiment's keys: price-display, price-display-2, -3 and so on. */
export const PRICE_KEY = /^price-display(-([2-9]|[1-9]\d+))?$/;

/** The first key of the price experiment that isn't in `used` (R13). */
export function nextPriceKey(used: readonly string[]): string {
  if (!used.includes("price-display")) return "price-display";
  let n = 2;
  while (used.includes(`price-display-${n}`)) n++;
  return `price-display-${n}`;
}

/** Any experiment's key, as api/openapi.yaml has it. */
export const EXPERIMENT_KEY = /^[a-z][a-z0-9-]{2,49}$/;

/** The price variant to show, and the experiment it belongs to (R2). */
export type PriceVariant = components["schemas"]["Assignment"];
