import { expect, type Page } from '@playwright/test';
import { passwordResetTokenPattern, verificationTokenPattern, waitForEmailToken } from './mailpit';
import { clearAuthRateLimits } from './reset-rate-limits';

export interface TestAccount {
  email: string;
  username: string;
  password: string;
}

export function uniqueAccount(prefix = 'e2e'): TestAccount {
  const stamp = `${Date.now()}${Math.floor(Math.random() * 1_000_000)}`;
  const clean = stamp.replace(/[^a-z0-9]/gi, '').toLowerCase();
  return {
    email: `${prefix}-${stamp}@example.test`,
    username: `${prefix}_${clean}`.slice(0, 30),
    password: 'correct-horse-battery-staple',
  };
}

/**
 * Waits until React has attached event handlers before the test interacts with
 * the page. The body marker set by Providers can appear before a suspended
 * child form has hydrated, so also wait for React's internal props on the
 * first input to avoid `fill()` racing a controlled input's state reset.
 */
export async function waitForHydration(page: Page): Promise<void> {
  await page.locator('body[data-hydrated="true"]').waitFor({ state: 'attached' });
  await page.waitForFunction(() => {
    const reactProps = (element: Element): Record<string, unknown> | null => {
      for (const key of Object.keys(element)) {
        if (key.startsWith('__reactProps$')) {
          return element[key as keyof Element] as unknown as Record<string, unknown>;
        }
      }
      return null;
    };

    // The body marker is set by Providers before route-level form chunks finish
    // hydrating. Waiting for the input alone still let submit handlers miss the
    // first click on cold dev-server compiles, so require the form handler too.
    const form = document.querySelector('form');
    if (form !== null) {
      const props = reactProps(form);
      if (props === null || typeof props.onSubmit !== 'function') {
        return false;
      }
    }
    const input = document.querySelector('input');
    if (input !== null && reactProps(input) === null) {
      return false;
    }
    return true;
  });
}

export async function gotoAndHydrate(page: Page, path: string): Promise<void> {
  await page.goto(path, { waitUntil: 'domcontentloaded' });
  await waitForHydration(page);
}

export async function registerAndVerify(page: Page, account: TestAccount): Promise<void> {
  clearAuthRateLimits();
  await gotoAndHydrate(page, '/register');
  await page.getByLabel('Email', { exact: true }).fill(account.email);
  await page.getByLabel('Username', { exact: true }).fill(account.username);
  await page.getByLabel('Password', { exact: true }).fill(account.password);
  await page.getByLabel('Confirm password').fill(account.password);
  await page.getByRole('button', { name: 'Create account' }).click();
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible();

  const token = await waitForEmailToken(account.email, verificationTokenPattern());
  await gotoAndHydrate(page, `/verify-email?token=${encodeURIComponent(token)}`);
  await expect(page.getByText('Your email is verified. You can now sign in.')).toBeVisible();
}

/** Signs in without asserting the conversation-list state. */
export async function signIn(page: Page, account: TestAccount): Promise<void> {
  await gotoAndHydrate(page, '/login');
  await page.getByLabel('Email or username').fill(account.email);
  await page.getByLabel('Password', { exact: true }).fill(account.password);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page).toHaveURL(/\/app\/chats/);
}

export async function login(page: Page, account: TestAccount): Promise<void> {
  await signIn(page, account);
  await expect(page.getByRole('heading', { name: 'No conversations yet' })).toBeVisible();
}

export async function registerVerifyAndLogin(page: Page, account: TestAccount): Promise<void> {
  await registerAndVerify(page, account);
  await login(page, account);
}

export { passwordResetTokenPattern };
