import { defineConfig, devices } from "@playwright/test";

// Spec 005 and 006 e2e: accessibility, keyboard, layout and network checks against
// the production build (`next start`), never the dev server.
const PORT = 3123;
export const MOCK_API_PORT = 3124;

export default defineConfig({
  testDir: "e2e",
  testIgnore: "*stack.spec.ts", // the real stack's tests (playwright.stack.config.ts)
  fullyParallel: true,
  reporter: process.env.CI ? [["list"], ["github"]] : "list",
  use: {
    baseURL: `http://localhost:${PORT}`,
    ...devices["Desktop Chrome"],
    reducedMotion: "reduce", // axe never measures a colour mid-transition
    trace: "off",
  },
  webServer: [
    {
      // The fake API that spec 006's pages call (e2e/mock-api.ts).
      command: `node --disable-warning=MODULE_TYPELESS_PACKAGE_JSON e2e/mock-api.ts`,
      url: `http://localhost:${MOCK_API_PORT}/__calls`,
      env: { MOCK_API_PORT: String(MOCK_API_PORT) },
      reuseExistingServer: !process.env.CI,
      timeout: 30_000,
    },
    {
      command: `npx next start -p ${PORT}`,
      url: `http://localhost:${PORT}/design`,
      env: {
        API_URL: `http://localhost:${MOCK_API_PORT}`,
        API_TIMEOUT_MS: "4000",
      },
      reuseExistingServer: !process.env.CI,
      timeout: 60_000,
    },
  ],
});
