// Where to go after signing in or up (spec 011 R5). `next` comes from the URL,
// so it could point anywhere: only a path on this site is allowed, and
// anything else falls back to "/". Checks run in the order R5 lists.

export const NEXT_MAX = 512;

export function safeNext(raw: unknown): string {
  const values = Array.isArray(raw) ? raw : [raw];
  if (values.length !== 1) return "/";
  const v = values[0];
  if (typeof v !== "string" || v.length > NEXT_MAX) return "/";
  if (!v.startsWith("/")) return "/";
  if (v[1] === "/" || v[1] === "\\") return "/"; // //evil.example, /\evil.example
  // \s covers tab, newline and the other whitespace; \p{Cc} every control character.
  if (/[\p{Cc}\s]/u.test(v)) return "/";
  return v;
}

/** The sign-in URL that comes back to `path` (R6, R7). */
export const loginHref = (path: string) =>
  path === "/" ? "/login" : `/login?next=${encodeURIComponent(path)}`;

/** A page's own path and query, for its "Sign in" link (R6). */
export function pathWithQuery(
  path: string,
  params: Record<string, string | string[] | undefined>
): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params))
    for (const x of Array.isArray(v) ? v : [v])
      if (x !== undefined) q.append(k, x);
  const s = q.toString();
  return s ? `${path}?${s}` : path;
}
