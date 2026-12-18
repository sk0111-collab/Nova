import { readFile } from 'node:fs/promises';
import { expect, test, type Page } from '@playwright/test';
import { apiRegisterAndVerify } from './helpers/api';
import { gotoAndHydrate, signIn, uniqueAccount, type TestAccount } from './helpers/auth';
import { clearRateLimits } from './helpers/reset-rate-limits';

const apiURL = process.env.E2E_API_URL ?? 'http://localhost:8080';

async function openAccountSettings(page: Page, account: TestAccount): Promise<void> {
  for (let attempt = 1; attempt <= 3; attempt += 1) {
    clearRateLimits();
    await signIn(page, account);
    await gotoAndHydrate(page, '/app/settings/account');
    try {
      await expect(page.getByRole('heading', { name: 'Account and data' })).toBeVisible({
        timeout: 60_000,
      });
      return;
    } catch (err) {
      if (attempt === 3) {
        throw err;
      }
    }
  }
}

interface ExportBundle {
  exported_at: string;
  account: { email: string; username: string };
  sessions: unknown[];
  devices: unknown[];
  follow_requests: { items: unknown[] };
  blocks: { items: unknown[] };
  notes: string[];
}

/** P13-T6: the legal stubs are public and cross-linked. */
test('legal pages are public and cross-linked', async ({ page }) => {
  await gotoAndHydrate(page, '/privacy');
  await expect(page.getByRole('heading', { name: 'Privacy Policy', level: 1 })).toBeVisible();
  await expect(page.getByText('counsel', { exact: false })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Retention and deletion' })).toBeVisible();

  await page.getByRole('link', { name: 'Terms of Service' }).click();
  await expect(page).toHaveURL(/\/terms$/);
  await expect(page.getByRole('heading', { name: 'Terms of Service', level: 1 })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Privacy Policy' })).toBeVisible();
});

/** P13-T6: export downloads real authenticated data, then deletion disables the account. */
test('a user can export account data and delete the account', async ({ page, context }) => {
  test.setTimeout(600_000);
  const account = uniqueAccount('p13t6');
  await apiRegisterAndVerify(account);
  await openAccountSettings(page, account);

  const downloadPromise = page.waitForEvent('download');
  await page.getByTestId('account-export').click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toMatch(/^nova-account-export-\d{4}-\d{2}-\d{2}\.json$/);
  const downloadPath = await download.path();
  expect(downloadPath).not.toBeNull();
  const bundle = JSON.parse(await readFile(downloadPath!, 'utf8')) as ExportBundle;
  expect(bundle.account.email).toBe(account.email);
  expect(bundle.account.username).toBe(account.username);
  expect(Array.isArray(bundle.sessions)).toBe(true);
  expect(Array.isArray(bundle.devices)).toBe(true);
  expect(Array.isArray(bundle.follow_requests.items)).toBe(true);
  expect(Array.isArray(bundle.blocks.items)).toBe(true);
  expect(bundle.notes.join(' ')).toContain('E2EE message content is not decrypted');
  await expect(page.getByText('Account data export downloaded as JSON.')).toBeVisible();

  await page.getByLabel('Confirm with password').fill(account.password);
  await page.getByRole('button', { name: 'Delete my account' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete your account?' });
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Yes, delete account' }).click();

  await expect(page).toHaveURL(/\/login\?deleted=1$/);
  await expect(page.getByText('Your account deletion request was accepted.')).toBeVisible();

  clearRateLimits();
  const relogin = await context.request.post(`${apiURL}/v1/auth/login`, {
    headers: { 'X-Nova-Client': 'web' },
    data: { identifier: account.email, password: account.password },
  });
  expect(relogin.status()).toBe(401);
});
