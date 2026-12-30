// The visitor's ID (spec 016 R1, section 6.1): random, in a cookie of its own,
// and nothing else about the visitor. The middleware makes it.

export const VISITOR_COOKIE = "roomlock_visitor";
export const VISITOR_MAX_AGE = 180 * 24 * 60 * 60; // 180 days, in seconds
/** A lowercase version 4 UUID, the only form that the API takes (015). */
export const VISITOR_ID =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

/** Every value of one cookie in a Cookie header, which may repeat a name. */
export function cookieValues(cookieHeader: string, name: string): string[] {
  return cookieHeader
    .split(";")
    .map((p) => p.trim())
    .filter((p) => p.startsWith(`${name}=`))
    .map((p) => p.slice(name.length + 1));
}

/** The Cookie header with `id` as its only visitor ID, and the rest unchanged. */
export function withVisitor(cookieHeader: string, id: string): string {
  const rest = cookieHeader
    .split(";")
    .map((p) => p.trim())
    .filter((p) => p && !p.startsWith(`${VISITOR_COOKIE}=`));
  return [...rest, `${VISITOR_COOKIE}=${id}`].join("; ");
}
