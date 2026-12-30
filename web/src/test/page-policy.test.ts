import { expect, test } from "vitest";

import { pagePolicy } from "@/lib/page-policy";

test("017 R19: only the development server may evaluate strings", () => {
  expect(pagePolicy("abc", "development")).toContain("'unsafe-eval'");
  for (const env of ["production", "test"] as const)
    expect(pagePolicy("abc", env)).toBe(
      "default-src 'self'; script-src 'self' 'nonce-abc' 'strict-dynamic'; " +
        "style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; " +
        "base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
    );
});
