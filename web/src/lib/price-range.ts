// The price filter's rules: the API's (spec 003 R12), worded for people (005 R7).
export const AMOUNT = /^\d{1,10}(\.\d{1,2})?$/;
export const FORMAT_ERROR = "Enter an amount like 1500 or 1500.50";
export const ORDER_ERROR = "Max must not be less than min";

export type PriceRangeError = { field: "min" | "max"; message: string };

/** Cents as a BigInt, so 10-digit amounts compare exactly. */
function cents(amount: string): bigint {
  const [int, dec = ""] = amount.split(".");
  return BigInt(int) * BigInt(100) + BigInt(dec.padEnd(2, "0"));
}

/** First failure in R7's order: min's format, max's format, then min <= max. */
export function validatePriceRange(
  min: string,
  max: string
): PriceRangeError | null {
  const a = min.trim();
  const b = max.trim();
  if (a && !AMOUNT.test(a)) return { field: "min", message: FORMAT_ERROR };
  if (b && !AMOUNT.test(b)) return { field: "max", message: FORMAT_ERROR };
  if (a && b && cents(b) < cents(a))
    return { field: "max", message: ORDER_ERROR };
  return null;
}
