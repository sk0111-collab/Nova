import { expect, test } from '@playwright/test';
import {
  gotoAndHydrate,
  login,
  registerAndVerify,
  uniqueAccount,
  type TestAccount,
} from './helpers/auth';
import { passwordResetTokenPattern, waitForEmailToken } from './helpers/mailpit';

test('a new user can register, verify their email, and sign in', async ({ page }) => {
  const account = uniqueAccount('auth');
  await registerAndVerify(page, account);
  await login(page, account);
  // The authenticated shell renders the sign-out control only with a live session.
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
});

test('a verified user can reset a forgotten password and sign in with the new one', async ({
  page,
}) => {
  const account: TestAccount = uniqueAccount('reset');
  await registerAndVerify(page, account);

  await gotoAndHydrate(page, '/forgot-password');
  await page.getByLabel('Email', { exact: true }).fill(account.email);
  await page.getByRole('button', { name: 'Send reset link' }).click();
  await expect(
    page.getByText('If that email belongs to an account, a reset link is on its way.'),
  ).toBeVisible();

  const token = await waitForEmailToken(account.email, passwordResetTokenPattern());
  const newPassword = 'a-brand-new-passphrase';
  await gotoAndHydrate(page, `/reset-password?token=${encodeURIComponent(token)}`);
  await page.getByRole('textbox', { name: 'New password', exact: true }).fill(newPassword);
  await page.getByRole('textbox', { name: 'Confirm password', exact: true }).fill(newPassword);
  await page.getByRole('button', { name: 'Set new password' }).click();
  await expect(page).toHaveURL(/\/login/);

  await login(page, { ...account, password: newPassword });
});

test('invalid credentials show an error and do not sign the user in', async ({ page }) => {
  const account = uniqueAccount('badlogin');
  await registerAndVerify(page, account);

  await gotoAndHydrate(page, '/login');
  await page.getByLabel('Email or username').fill(account.email);
  await page.getByLabel('Password', { exact: true }).fill('definitely-the-wrong-password');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();

  await expect(page.getByText('Invalid credentials')).toBeVisible();
  await expect(page).toHaveURL(/\/login/);
});
