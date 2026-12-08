// Spec 007 R6: every response says which commit the web image was built from.
// next.config.ts reads this at build time; the Dockerfile passes COMMIT_SHA as
// a build argument, so the value is baked into the image.

export const COMMIT_HEADER = "X-Roomlock-Commit";

/**
 * The full 40-character commit SHA from COMMIT_SHA, or "dev" when it is unset
 * or empty (local builds, PR builds). Anything else is a broken pipeline, so
 * the build fails instead of stamping a value nobody can look up.
 */
export function commitSha(
  env: Record<string, string | undefined> = process.env
): string {
  const sha = env.COMMIT_SHA?.trim() ?? "";
  if (sha === "") return "dev";
  if (!/^[0-9a-f]{40}$/.test(sha)) {
    throw new Error(
      `COMMIT_SHA must be a full 40-character lowercase hex SHA, got "${sha}"`
    );
  }
  return sha;
}
