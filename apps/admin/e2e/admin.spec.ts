import { expect, test, type APIRequestContext } from '@playwright/test';
import { readFixture } from './helpers/fixtures';
import { signInAdmin } from './helpers/session';

test('the admin origin sends strict security headers and sets no cookies', async ({
  request,
}: {
  request: APIRequestContext;
}) => {
  const response = await request.get('/login');
  expect(response.status()).toBe(200);
  const headers = response.headers();
  expect(headers['content-security-policy']).toContain("default-src 'self'");
  expect(headers['content-security-policy']).toMatch(/'nonce-[^']+'/);
  expect(headers['strict-transport-security']).toBe('max-age=31536000; includeSubDomains');
  expect(headers['x-content-type-options']).toBe('nosniff');
  expect(headers['referrer-policy']).toBe('no-referrer');
  expect(headers['permissions-policy']).toBe('camera=(), microphone=(), geolocation=()');
  expect(headers['x-frame-options']).toBe('DENY');
  expect(headers['cache-control']).toBe('no-store');
  expect(headers['set-cookie']).toBeUndefined();
});

test('a super admin can review every screen and action a report', async ({ page }) => {
  const fixture = readFixture();
  await signInAdmin(page, fixture.superAdmin);

  await expect(page.getByText('Admin actions are audited.')).toBeVisible();
  for (const route of ['dashboard', 'users', 'reports', 'security', 'audit', 'admins']) {
    await expect(page.getByTestId(`nav-${route}`)).toBeVisible();
  }
  await expect(page.getByRole('heading', { name: 'Dashboard' })).toBeVisible();
  await expect(page.getByText('Open reports')).toBeVisible();
  await expect(page.getByText('Suspended users')).toBeVisible();
  await expect(page.getByText('Active sessions')).toBeVisible();

  await page.getByTestId('nav-users').click();
  await expect(page.getByRole('heading', { name: 'Users' })).toBeVisible();
  await page.getByLabel('Search username or email').fill(fixture.targetUsername);
  await page.getByRole('button', { name: 'Search' }).click();
  await expect(page.getByTestId(`user-${fixture.targetUsername}`)).toBeVisible();
  await page.getByTestId(`user-${fixture.targetUsername}`).click();
  await expect(page.getByRole('heading', { name: 'User detail' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Suspend user' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Revoke sessions' })).toBeVisible();

  await page.getByTestId('nav-reports').click();
  await expect(page.getByRole('heading', { name: 'Reports queue' })).toBeVisible();
  await expect(page.getByTestId(`report-${fixture.reportId}`)).toBeVisible();
  await page.getByTestId(`report-${fixture.reportId}`).click();
  await page.getByLabel('Action').selectOption('dismiss');
  await page.getByLabel('Note').fill('Reviewed in the admin console E2E test.');
  await page.getByRole('button', { name: 'Apply action' }).click();
  await expect(page.getByText('Report dismissed: dismiss.')).toBeVisible();
  await expect(page.getByText('Status: dismissed')).toBeVisible();

  await page.getByTestId('nav-security').click();
  await expect(page.getByRole('heading', { name: 'Security events' })).toBeVisible();
  await expect(page.getByText('Rate-limit hits (1h)')).toBeVisible();

  await page.getByTestId('nav-audit').click();
  await expect(page.getByRole('heading', { name: 'Audit logs' })).toBeVisible();
  await expect(
    page.getByText('Every admin request, including denials, is appended here.'),
  ).toBeVisible();

  await page.getByTestId('nav-admins').click();
  await expect(page.getByRole('heading', { name: 'Admin management' })).toBeVisible();
  await expect(page.getByText('New admins must enroll TOTP at their first login.')).toBeVisible();
});

test('a moderator sees only role-appropriate navigation', async ({ page }) => {
  const fixture = readFixture();
  await signInAdmin(page, fixture.moderator);
  await expect(page.getByText('Admin actions are audited.')).toBeVisible();
  await expect(page.getByTestId('nav-reports')).toBeVisible();
  expect(await page.context().cookies()).toEqual([]);
  for (const route of ['dashboard', 'users', 'security', 'audit', 'admins']) {
    await expect(page.getByTestId(`nav-${route}`)).toHaveCount(0);
  }
  await page.getByTestId('nav-reports').click();
  await expect(page.getByRole('heading', { name: 'Reports queue' })).toBeVisible();
});

test('message reports show the user-submitted evidence notice', async ({ page }) => {
  const fixture = readFixture();
  await signInAdmin(page, fixture.secondSuperAdmin);
  await page.getByTestId('nav-reports').click();
  await expect(page.getByTestId(`report-${fixture.messageReportId}`)).toBeVisible();
  await page.getByTestId(`report-${fixture.messageReportId}`).click();
  await expect(
    page.getByText('Evidence was submitted by a user. Nova cannot read private messages.'),
  ).toBeVisible();
  await expect(page.getByText('Reporter-selected excerpt for admin UI')).toBeVisible();
  expect(await page.locator('body').innerText()).not.toContain('ciphertext');
});
