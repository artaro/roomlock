import { describe, expect, test } from "vitest";

import { COMMIT_HEADER, commitSha } from "@/lib/build-info";

import nextConfig from "../../next.config";

describe("build info", () => {
  test("007 R6: commit header comes from COMMIT_SHA", async () => {
    const sha = "4f065580d0c1e2a3b4c5d6e7f8091a2b3c4d5e6f";
    expect(commitSha({ COMMIT_SHA: sha })).toBe(sha);
    expect(commitSha({ COMMIT_SHA: ` ${sha}\n` })).toBe(sha);
    expect(commitSha({})).toBe("dev");
    expect(commitSha({ COMMIT_SHA: "" })).toBe("dev");
    for (const bad of ["4f06558", sha.toUpperCase(), `${sha}0`, "not-a-sha"]) {
      expect(() => commitSha({ COMMIT_SHA: bad })).toThrow(/40-character/);
    }

    // The config applies the header to every path.
    const rules = await nextConfig.headers!();
    const all = rules.find((r) => r.source === "/:path*");
    expect(all?.headers).toContainEqual({
      key: COMMIT_HEADER,
      value: commitSha(),
    });
  });
});
