import { defineConfig, devices, type PlaywrightTestConfig } from '@playwright/test';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const baseURL = process.env.E2E_ADMIN_BASE_URL ?? 'http://localhost:3001';

const config: PlaywrightTestConfig = {
  testDir: './e2e',
  // Keep artifacts outside the Next.js watched root to avoid Turbopack rebuilds.
  outputDir: join(tmpdir(), 'nova-admin-playwright-results'),
  globalSetup: './e2e/helpers/global-setup.ts',
  timeout: 300_000,
  expect: { timeout: 300_000 },
  fullyParallel: false,
  workers: 1,
  retries: 1,
  reporter: 'list',
  use: {
    baseURL,
    actionTimeout: 300_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
};

if (process.env.E2E_NO_WEBSERVER !== '1') {
  config.webServer = {
    command: 'pnpm --filter nova-admin dev',
    url: baseURL,
    reuseExistingServer: true,
    timeout: 300_000,
  };
}

export default defineConfig(config);
