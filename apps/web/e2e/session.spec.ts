import { expect, test } from '@playwright/test';
import { registerVerifyAndLogin, uniqueAccount, waitForHydration } from './helpers/auth';

test('silent refresh restores the session after a full page reload', async ({ page, context }) => {
  const account = uniqueAccount('silent');
  await registerVerifyAndLogin(page, account);

  // Query all cookies: Playwright filters by URL path, and nova_rt is scoped
  // to /v1/auth rather than the origin root.
  const cookies = await context.cookies();
  const refreshCookie = cookies.find((cookie) => cookie.name === 'nova_rt');
  expect(refreshCookie, 'refresh token cookie should be set by the API').toBeDefined();
  expect(refreshCookie?.httpOnly).toBe(true);
  expect(refreshCookie?.path).toBe('/v1/auth');

  // A full reload discards the in-memory access token. The app must silently
  // exchange the HttpOnly cookie for a fresh token and restore the session.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await waitForHydration(page);
  await expect(page).toHaveURL(/\/app\/chats/);
  await expect(page.getByRole('heading', { name: 'No conversations yet' })).toBeVisible();
});

test('signing out clears the session and requires signing in again', async ({ page }) => {
  const account = uniqueAccount('signout');
  await registerVerifyAndLogin(page, account);

  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page).toHaveURL(/\/login/);

  await page.goto('/app/chats', { waitUntil: 'domcontentloaded' });
  await expect(page).toHaveURL(/\/login/);
});
