import { defineConfig, devices } from "@playwright/test";

const isStaging = !!process.env.STAGING;

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: process.env.CI ? 1 : undefined,
  reporter: "html",
  use: {
    baseURL: isStaging
      ? process.env.STAGING_URL || "https://agentgram.example.com"
      : process.env.E2E_BASE_URL || "http://localhost:3000",
    trace: "on-first-retry",
    // Extra headers for a remote environment, as JSON: e.g.
    // STAGING_HEADERS='{"x-env":"staging"}'
    ...(isStaging &&
      process.env.STAGING_HEADERS && {
        extraHTTPHeaders: JSON.parse(process.env.STAGING_HEADERS) as Record<string, string>,
      }),
  },
  projects: [
    {
      name: "setup",
      testMatch: /.*\.setup\.ts/,
    },
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        storageState: "e2e/.auth/user.json",
      },
      dependencies: ["setup"],
    },
  ],
  // E2E_EXTERNAL=1: the app already runs (docker/e2e/docker-compose.yaml), so
  // Playwright must not start a dev server.
  ...(!isStaging &&
    !process.env.E2E_EXTERNAL && {
    webServer: {
      command: "npm run dev",
      url: "http://localhost:3000",
      reuseExistingServer: !process.env.CI,
    },
  }),
});
