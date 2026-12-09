import { expect, test } from "@playwright/test";

// Temporary, for spec 007 R4: one failing test in one shard must turn `CI ok` red.
// Removed in the next commit of the same PR.
test("007 R4 drill: this test fails on purpose", () => {
  expect(1).toBe(2);
});
