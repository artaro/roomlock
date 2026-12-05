import { defineConfig, devices } from "@playwright/test";

// Spec 005 e2e: accessibility, keyboard, layout and network checks against
// the production build (`next start`), never the dev server.
const PORT = 3123;

export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  reporter: process.env.CI ? [["list"], ["github"]] : "list",
  use: {
    baseURL: `http://localhost:${PORT}`,
    ...devices["Desktop Chrome"],
    reducedMotion: "reduce", // axe never measures a colour mid-transition
    trace: "off",
  },
  webServer: {
    command: `npx next start -p ${PORT}`,
    url: `http://localhost:${PORT}/design`,
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
});
