import type { components } from "@/lib/api/schema";

// The price experiment (spec 016 R2, section 6.3): the two designs are code,
// and an experiment with one of these keys compares them.

/** price-display, price-display-2, price-display-3 and so on. */
export const PRICE_KEY = /^price-display(-([2-9]|[1-9]\d+))?$/;

/** The variant to show, and the experiment it belongs to. */
export type PriceVariant = components["schemas"]["Assignment"];
