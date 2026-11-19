import { defineConfig, devices, type PlaywrightTestConfig } from '@playwright/test';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';

const config: PlaywrightTestConfig = {
  testDir: './e2e',
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: 'list',
  use: {
    baseURL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
};

if (process.env.E2E_NO_WEBSERVER !== '1') {
  config.webServer = {
    command: 'pnpm --filter web dev',
    url: baseURL,
    reuseExistingServer: true,
    timeout: 120_000,
  };
}

export default defineConfig(config);
