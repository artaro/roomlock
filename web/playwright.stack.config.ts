import { defineConfig, devices } from "@playwright/test";

import { OTLP_RECEIVER } from "./e2e/helpers";

// Spec 006 R27: the pages against the real stack (Postgres, the seed, the Go API).
// The API must already be running at API_URL; CI's `stack` job starts it.
const PORT = 3125;
const API_URL = process.env.API_URL ?? "http://localhost:8080";

export default defineConfig({
  testDir: "e2e",
  projects: [
    { name: "stack", testMatch: "/stack.spec.ts" },
    // A running experiment changes the hotel page for every test, so its test
    // starts when the others are done (spec 016 section 8).
    {
      name: "experiment",
      testMatch: "experiment-stack.spec.ts",
      dependencies: ["stack"],
    },
  ],
  fullyParallel: true,
  reporter: process.env.CI ? [["list"], ["github"]] : "list",
  use: {
    baseURL: `http://localhost:${PORT}`,
    ...devices["Desktop Chrome"],
    reducedMotion: "reduce",
    trace: "off",
  },
  webServer: [
    {
      // Takes the place of Tempo (spec 014). The API must send its traces here
      // too: start it with OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:3126.
      command: `node --disable-warning=MODULE_TYPELESS_PACKAGE_JSON e2e/otlp-receiver.ts`,
      url: `${OTLP_RECEIVER}/spans`,
      env: { OTLP_PORT: new URL(OTLP_RECEIVER).port },
      reuseExistingServer: !process.env.CI,
      timeout: 30_000,
    },
    {
      command: `npx next start -p ${PORT}`,
      url: `http://localhost:${PORT}/`,
      env: { API_URL, OTEL_EXPORTER_OTLP_ENDPOINT: OTLP_RECEIVER },
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
    },
  ],
});
