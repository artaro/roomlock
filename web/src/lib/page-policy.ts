// The two values of Content-Security-Policy (spec 017 R19, section 6.5).

/**
 * For pages: only scripts with this response's nonce run, and what they load.
 * Styles stay inline, because the components set `style` attributes.
 */
export const pagePolicy = (nonce: string, env = process.env.NODE_ENV) =>
  [
    "default-src 'self'",
    // `next dev` evaluates strings; the production build doesn't.
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${env === "development" ? " 'unsafe-eval'" : ""}`,
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data:",
    "object-src 'none'",
    "base-uri 'none'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join("; ");

/** For files, which need nothing. */
export const FILE_POLICY = "default-src 'none'; frame-ancestors 'none'";
