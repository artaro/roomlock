// Route and form ids (spec 011 R9, R14, R17): a positive whole number that
// fits the API's int64, like 004 R3. Anything else is not found without a call.
const ID = /^[1-9]\d{0,18}$/;
const INT64_MAX = BigInt("9223372036854775807");

export function isId(raw: unknown): raw is string {
  return typeof raw === "string" && ID.test(raw) && BigInt(raw) <= INT64_MAX;
}
