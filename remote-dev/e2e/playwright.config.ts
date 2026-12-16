import { defineConfig } from "@playwright/test";

// The wrapper (`npm test`) sets PLAYWRIGHT_BROWSERS_PATH and builds the
// fixture before Playwright starts. Direct `npx playwright test` skips that
// preparation and is unsupported.
const port = 18080;

export default defineConfig({
  testDir: "./tests",
  testMatch: "**/*.spec.ts",
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: "list",
  use: {
    baseURL: `https://127.0.0.1:${port}`,
    ignoreHTTPSErrors: true,
    trace: "on-first-retry",
  },
  webServer: {
    command: "./.cache/e2e-server",
    url: `https://127.0.0.1:${port}/healthz`,
    ignoreHTTPSErrors: true,
    timeout: 120_000,
    reuseExistingServer: false,
    gracefulShutdown: { signal: "SIGTERM", timeout: 5000 },
  },
});
