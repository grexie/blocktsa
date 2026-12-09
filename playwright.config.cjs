const { defineConfig } = require("@playwright/test");
module.exports = defineConfig({
  testDir: "./browser-tests",
  workers: 1,
  timeout: 160000,
  outputDir: process.env.BLOCKTSA_TEST_OUTPUT || "test-results",
  use: {
    baseURL: "http://127.0.0.1:18931",
    headless: true,
    channel: "chromium",
    launchOptions: {
      args: [
        "--disable-gpu",
        "--disable-dev-shm-usage",
        "--disable-frame-rate-limit",
        "--disable-background-timer-throttling",
        "--disable-renderer-backgrounding",
        "--disable-backgrounding-occluded-windows",
      ],
    },
  },
  webServer: {
    command: 'go test -count=1 -timeout=10m -run "^TestBrowserService$" -v .',
    env: { BLOCKTSA_BROWSER_FIXTURE: "1" },
    url: "http://127.0.0.1:18931/readyz",
    timeout: 150000,
    reuseExistingServer: false,
    gracefulShutdown: { signal: "SIGTERM", timeout: 5000 },
  },
});
