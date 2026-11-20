import { expect, test } from '@playwright/test';
import { apiCreateDirect, apiLogin, apiRegisterAndVerify } from './helpers/api';
import { gotoAndHydrate, signIn, uniqueAccount } from './helpers/auth';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';
const SAFETY_NUMBER = /^\d{5}( \d{5}){11}$/;

/**
 * Section 11.8: a contact's second device is detected from its bundle, produces
 * the exact system message, and the displayed safety number can be verified
 * locally and survives a reload. Accounts are provisioned through the API so
 * the test stays focused on the identity UX.
 */
test('new contact device shows a verifiable safety number', async ({ browser }) => {
  const alice = uniqueAccount('tofua');
  const bob = uniqueAccount('tofub');

  const contextA = await browser.newContext({ baseURL });
  const contextB = await browser.newContext({ baseURL });
  const contextB2 = await browser.newContext({ baseURL });
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();
  const pageB2 = await contextB2.newPage();

  try {
    await apiRegisterAndVerify(alice);
    await apiRegisterAndVerify(bob);

    const sessionA = await apiLogin(alice);
    const sessionB = await apiLogin(bob);
    const conversationId = await apiCreateDirect(sessionA.accessToken, sessionB.userId);

    await signIn(pageA, alice);
    await signIn(pageB, bob);
    await gotoAndHydrate(pageA, `/app/chats/${conversationId}`);
    await gotoAndHydrate(pageB, `/app/chats/${conversationId}`);
    await expect(pageA.getByRole('textbox', { name: 'Message' })).toBeVisible();
    await expect(pageB.getByRole('textbox', { name: 'Message' })).toBeVisible();

    // One message on Bob's original device establishes the first-device TOFU
    // pins on both sides without producing a change warning.
    await pageA.getByRole('textbox', { name: 'Message' }).fill('baseline');
    await pageA.getByRole('button', { name: 'Send' }).click();
    await expect(pageB.locator('.chat-messages').getByText('baseline')).toBeVisible();
    await expect(pageA.locator('.system-message')).toHaveCount(0);

    // A fresh browser context gets a new device id and new identity keys for
    // the same Bob account.
    await signIn(pageB2, bob);
    await gotoAndHydrate(pageB2, `/app/chats/${conversationId}`);
    await expect(pageB2.getByRole('textbox', { name: 'Message' })).toBeVisible();
    await pageB2.getByRole('textbox', { name: 'Message' }).fill('hello from my new device');
    await pageB2.getByRole('button', { name: 'Send' }).click();

    const warning = `${bob.username} added a new device. Verify the safety number.`;
    await expect(pageA.locator('.chat-messages').getByText(warning, { exact: true })).toBeVisible();

    const dialog = pageA.getByRole('dialog', { name: 'Verify safety number' });
    await expect(dialog).toBeVisible();
    const number = (await dialog.getByTestId('safety-number').innerText()).trim();
    expect(number).toMatch(SAFETY_NUMBER);
    await expect(dialog.getByLabel('Safety number QR code')).toBeVisible();

    await dialog.getByRole('button', { name: 'Mark as verified' }).click();
    await expect(dialog.getByText('Verified', { exact: true })).toBeVisible();

    await gotoAndHydrate(pageA, `/app/chats/${conversationId}/info`);
    await expect(pageA).toHaveURL(/\/info$/);
    await expect(pageA.getByRole('heading', { name: 'Conversation info' })).toBeVisible();

    // The dev engine uses a static identity key, so two devices can share a
    // number; assert on the first matching device row.
    const infoNumber = pageA.getByTestId('safety-number').filter({ hasText: number }).first();
    await expect(infoNumber).toBeVisible();
    await expect(pageA.getByLabel('Safety number QR code').first()).toBeVisible();
    await expect(pageA.getByText('Verified', { exact: true })).toBeVisible();

    await gotoAndHydrate(pageA, `/app/chats/${conversationId}/info`);
    await expect(
      pageA.getByTestId('safety-number').filter({ hasText: number }).first(),
    ).toBeVisible();
    await expect(pageA.getByText('Verified', { exact: true })).toBeVisible();
  } finally {
    await contextA.close();
    await contextB.close();
    await contextB2.close();
  }
});
