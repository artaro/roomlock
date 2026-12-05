import { defineConfig, devices } from "@playwright/test";

// Spec 006 R27: the pages against the real stack (Postgres, the seed, the Go API).
// The API must already be running at API_URL; CI's `stack` job starts it.
const PORT = 3125;
const API_URL = process.env.API_URL ?? "http://localhost:8080";

export default defineConfig({
  testDir: "e2e",
  testMatch: "stack.spec.ts",
  fullyParallel: true,
  reporter: process.env.CI ? [["list"], ["github"]] : "list",
  use: {
    baseURL: `http://localhost:${PORT}`,
    ...devices["Desktop Chrome"],
    reducedMotion: "reduce",
    trace: "off",
  },
  webServer: {
    command: `npx next start -p ${PORT}`,
    url: `http://localhost:${PORT}/`,
    env: { API_URL },
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
});
