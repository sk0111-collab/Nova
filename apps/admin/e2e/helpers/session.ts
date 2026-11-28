import { expect, type Page } from '@playwright/test';
import type { AdminCredential } from './fixtures';
import { readFixture, rememberTotpSecret } from './fixtures';
import { totpCode } from './totp';

export async function waitForHydration(page: Page): Promise<void> {
  await page.locator('body[data-hydrated="true"]').waitFor({ state: 'attached' });
  await page.waitForFunction(() => {
    const props = (element: Element): Record<string, unknown> | null => {
      for (const key of Object.keys(element)) {
        if (key.startsWith('__reactProps$')) {
          return element[key as keyof Element] as unknown as Record<string, unknown>;
        }
      }
      return null;
    };
    const form = document.querySelector('form');
    if (form !== null) {
      const reactProps = props(form);
      if (reactProps === null || typeof reactProps.onSubmit !== 'function') {
        return false;
      }
    }
    return true;
  });
}

export async function gotoAndHydrate(page: Page, path: string): Promise<void> {
  await page.goto(path, { waitUntil: 'domcontentloaded' });
  await waitForHydration(page);
}

/** Signs in through the UI, completing first-login TOTP setup when required. */
export async function signInAdmin(page: Page, account: AdminCredential): Promise<void> {
  await gotoAndHydrate(page, '/login');
  await page.getByLabel('Email').fill(account.email);
  await page.getByLabel('Password').fill(account.password);
  await page.getByRole('button', { name: 'Sign in' }).click();

  await page.getByTestId('totp-form').waitFor({ state: 'visible' });
  const secretElement = page.getByTestId('totp-secret');
  let secret: string;
  if ((await secretElement.count()) > 0) {
    secret = ((await secretElement.textContent()) ?? '').trim();
    rememberTotpSecret(account.email, secret);
  } else {
    const remembered = readFixture().secrets[account.email];
    if (remembered === undefined) {
      throw new Error('No TOTP secret is available for this admin login');
    }
    secret = remembered;
  }
  await page.getByLabel('Verification code').fill(totpCode(secret));
  await page.getByRole('button', { name: /Confirm TOTP|Verify/ }).click();
  await expect(page.getByRole('navigation', { name: 'Admin sections' })).toBeVisible();
}
