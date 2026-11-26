import { defineConfig, devices, type PlaywrightTestConfig } from '@playwright/test';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';

const config: PlaywrightTestConfig = {
  testDir: './e2e',
  // Keep Playwright's artifacts outside the Next.js watched root. Writing
  // trace/screenshot files under apps/web triggers Turbopack rebuilds that can
  // stall a client-side navigation for ~30s during a test.
  outputDir: join(tmpdir(), 'nova-web-playwright-results'),
  globalSetup: './e2e/helpers/reset-rate-limits.ts',
  // Windows dev-server compilation is slow; two-context offline flows need
  // headroom for cold chunk builds without masking real protocol hangs.
  timeout: 300_000,
  expect: { timeout: 300_000 },
  fullyParallel: false,
  workers: 1,
  // The first test on a cold dev server can exceed the timeout while Turbopack
  // compiles the initial JS chunks; one retry covers that cold-start case.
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
    command: 'pnpm --filter web dev',
    url: baseURL,
    reuseExistingServer: true,
    timeout: 300_000,
  };
}

export default defineConfig(config);
