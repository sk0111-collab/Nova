import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { apiRegisterAndVerify } from './helpers/api';
import { gotoAndHydrate, signIn, uniqueAccount, type TestAccount } from './helpers/auth';
import { clearRateLimits } from './helpers/reset-rate-limits';
import { totpCode } from './helpers/totp';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';

async function signedInPage(
  browser: Browser,
  account: TestAccount,
): Promise<{
  context: BrowserContext;
  page: Page;
}> {
  const context = await browser.newContext({ baseURL });
  const page = await context.newPage();
  await signIn(page, account);
  return { context, page };
}

async function closeAll(contexts: BrowserContext[]): Promise<void> {
  for (const context of contexts.reverse()) {
    await context.close();
  }
}

/** Section 12.1: devices and sessions can be listed and individually revoked. */
test('settings list and revoke devices and sessions', async ({ browser }) => {
  const account = uniqueAccount('devset');
  await apiRegisterAndVerify(account);

  const contexts: BrowserContext[] = [];
  try {
    const main = await signedInPage(browser, account);
    const otherDevice = await signedInPage(browser, account);
    const otherSession = await signedInPage(browser, account);
    contexts.push(main.context, otherDevice.context, otherSession.context);

    await gotoAndHydrate(main.page, '/app/settings/devices');
    await expect(main.page.getByRole('heading', { name: 'Devices and sessions' })).toBeVisible();

    const deviceRows = main.page.getByTestId('device-item');
    const sessionRows = main.page.getByTestId('session-item');
    await expect(deviceRows).toHaveCount(3);
    await expect(sessionRows).toHaveCount(3);

    const currentDevice = deviceRows.filter({ hasText: 'This device' });
    await expect(currentDevice).toHaveCount(1);
    const currentDeviceId = (await currentDevice.getByTestId('device-id').innerText()).trim();

    const removableDevice = deviceRows.filter({ hasText: 'Revoke device' }).first();
    const removedDeviceId = (await removableDevice.getByTestId('device-id').innerText()).trim();
    await removableDevice.getByRole('button', { name: 'Revoke device' }).click();
    const deviceDialog = main.page.getByRole('dialog', { name: 'Revoke device?' });
    await expect(deviceDialog).toBeVisible();
    await deviceDialog.getByRole('button', { name: 'Revoke device' }).click();

    await expect(deviceRows).toHaveCount(2);
    await expect(deviceRows.filter({ hasText: removedDeviceId })).toHaveCount(0);
    await expect(deviceRows.filter({ hasText: 'This device' }).getByTestId('device-id')).toHaveText(
      currentDeviceId,
    );
    // Revoking a device also revokes the session bound to it.
    await expect(sessionRows).toHaveCount(2);

    const currentSession = sessionRows.filter({ hasText: 'Current session' });
    await expect(currentSession).toHaveCount(1);
    const currentSessionId = (await currentSession.getByTestId('session-id').innerText()).trim();

    const removableSession = sessionRows.filter({ hasText: 'Revoke session' }).first();
    const removedSessionId = (await removableSession.getByTestId('session-id').innerText()).trim();
    await removableSession.getByRole('button', { name: 'Revoke session' }).click();
    const sessionDialog = main.page.getByRole('dialog', { name: 'Revoke session?' });
    await expect(sessionDialog).toBeVisible();
    await sessionDialog.getByRole('button', { name: 'Revoke session' }).click();

    await expect(sessionRows).toHaveCount(1);
    await expect(sessionRows.filter({ hasText: removedSessionId })).toHaveCount(0);
    await expect(
      sessionRows.filter({ hasText: 'Current session' }).getByTestId('session-id'),
    ).toHaveText(currentSessionId);
  } finally {
    await closeAll(contexts);
  }
});

/** Section 12.1: password change, TOTP enrollment, MFA login, and disable. */
test('settings change password and manage TOTP', async ({ browser }) => {
  const account = uniqueAccount('secset');
  await apiRegisterAndVerify(account);

  const contexts: BrowserContext[] = [];
  try {
    const main = await signedInPage(browser, account);
    contexts.push(main.context);
    await gotoAndHydrate(main.page, '/app/settings/security');
    await expect(main.page.getByRole('heading', { name: 'Security settings' })).toBeVisible();

    const other = await signedInPage(browser, account);
    contexts.push(other.context);

    const newPassword = 'a-brand-new-password-2026';
    await main.page.getByLabel('Current password').fill(account.password);
    await main.page.getByLabel('New password', { exact: true }).fill(newPassword);
    await main.page.getByLabel('Confirm new password').fill(newPassword);
    await main.page.getByRole('button', { name: 'Change password' }).click();
    await expect(
      main.page.getByText('Password changed. Other sessions were signed out.'),
    ).toBeVisible();

    await gotoAndHydrate(main.page, '/app/settings/devices');
    await expect(main.page.getByTestId('session-item')).toHaveCount(1);

    await gotoAndHydrate(main.page, '/app/settings/security');
    await main.page.getByRole('button', { name: 'Start TOTP setup' }).click();
    const secret = (await main.page.getByTestId('totp-secret').innerText()).trim();
    expect(secret.length).toBeGreaterThan(10);

    await main.page.getByLabel('6-digit code').fill(totpCode(secret));
    await main.page.getByRole('button', { name: 'Confirm TOTP' }).click();
    await expect(main.page.getByText('TOTP enabled. Save your recovery codes now.')).toBeVisible();
    await expect(main.page.getByTestId('recovery-code')).toHaveCount(10);

    await main.page.getByRole('button', { name: 'Sign out' }).click();
    await expect(main.page).toHaveURL(/\/login$/);

    clearRateLimits();
    await gotoAndHydrate(main.page, '/login');
    await main.page.getByLabel('Email or username').fill(account.email);
    await main.page.getByLabel('Password', { exact: true }).fill(newPassword);
    await main.page.getByRole('button', { name: 'Sign in', exact: true }).click();
    await expect(
      main.page.getByRole('heading', { name: 'Two-factor authentication' }),
    ).toBeVisible();
    await main.page.getByLabel('Verification code').fill(totpCode(secret));
    await main.page.getByRole('button', { name: 'Verify' }).click();
    await expect(main.page).toHaveURL(/\/app\/chats/);

    await gotoAndHydrate(main.page, '/app/settings/security');
    await main.page.locator('#disable-password').fill(newPassword);
    await main.page.locator('#disable-code').fill(totpCode(secret));
    await main.page.getByRole('button', { name: 'Disable TOTP' }).click();
    const disableDialog = main.page.getByRole('dialog', { name: 'Disable TOTP?' });
    await expect(disableDialog).toBeVisible();
    await disableDialog.getByRole('button', { name: 'Yes, disable TOTP' }).click();
    await expect(main.page.getByText('TOTP disabled.')).toBeVisible();

    await main.page.getByRole('button', { name: 'Sign out' }).click();
    await expect(main.page).toHaveURL(/\/login$/);
    clearRateLimits();
    await signIn(main.page, { ...account, password: newPassword });
  } finally {
    await closeAll(contexts);
  }
});

/** Section 12.1: a passkey registered in settings can authenticate a fresh session. */
test('settings register and use a passkey', async ({ browser }) => {
  const account = uniqueAccount('passkey');
  await apiRegisterAndVerify(account);

  const context = await browser.newContext({ baseURL });
  const page = await context.newPage();
  const cdp = await context.newCDPSession(page);
  try {
    await cdp.send('WebAuthn.enable');
    await cdp.send('WebAuthn.addVirtualAuthenticator', {
      options: {
        protocol: 'ctap2',
        transport: 'internal',
        hasResidentKey: true,
        hasUserVerification: true,
        isUserVerified: true,
        automaticPresenceSimulation: true,
      },
    });

    await signIn(page, account);
    await gotoAndHydrate(page, '/app/settings/security');
    await page.getByLabel('Passkey name').fill('Playwright passkey');
    await page.getByRole('button', { name: 'Add passkey' }).click();
    await expect(page.getByText('Passkey added.')).toBeVisible();

    await page.getByRole('button', { name: 'Sign out' }).click();
    await expect(page).toHaveURL(/\/login$/);
    clearRateLimits();
    await gotoAndHydrate(page, '/login');
    await page.getByRole('button', { name: 'Use a passkey' }).click();
    await expect(page).toHaveURL(/\/app\/chats/);
  } finally {
    try {
      await cdp.send('WebAuthn.disable');
    } catch {
      // The page may already be closing; no need to fail the test here.
    }
    await context.close();
  }
});
