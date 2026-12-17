// Server Actions are public POST endpoints (spec 011 R17): every field is
// read through one(), which wants exactly one string value that passes its
// check, and gives undefined otherwise, so the action can refuse before it
// calls the API.

export const FIELD_MAX_BYTES = 1024;

const bytes = (s: string) => new TextEncoder().encode(s).length;

export function one(
  form: FormData,
  name: string,
  check: RegExp | ((v: string) => boolean) = (v) => bytes(v) <= FIELD_MAX_BYTES
): string | undefined {
  const all = form.getAll(name);
  if (all.length !== 1 || typeof all[0] !== "string") return undefined;
  const v = all[0];
  const ok = check instanceof RegExp ? check.test(v) : check(v);
  return ok ? v : undefined;
}
