import { expect, test } from '@playwright/test';
import { apiCreateDirect, apiLogin } from './helpers/api';
import { registerAndVerify, signIn, uniqueAccount } from './helpers/auth';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';

test('two browser contexts chat in real time with delivery ticks', async ({ browser }) => {
  const alice = uniqueAccount('alice');
  const bob = uniqueAccount('bob');

  const contextA = await browser.newContext({ baseURL });
  const contextB = await browser.newContext({ baseURL });
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();

  try {
    await registerAndVerify(pageA, alice);
    await registerAndVerify(pageB, bob);

    // Seed the direct conversation out-of-band: there is no user-search API in
    // this phase, but both browser sessions already have verified accounts.
    const sessionA = await apiLogin(alice);
    const sessionB = await apiLogin(bob);
    await apiCreateDirect(sessionA.accessToken, sessionB.userId);

    await signIn(pageA, alice);
    await signIn(pageB, bob);

    // Wait until both sockets are live so the first message is delivered over
    // the real WebSocket rather than only through the reconnect drain.
    await expect(pageA.getByText('Live', { exact: true })).toBeVisible();
    await expect(pageB.getByText('Live', { exact: true })).toBeVisible();

    await pageA.locator('a.conversation-item').first().click();
    await pageB.locator('a.conversation-item').first().click();
    await expect(pageA).toHaveURL(/\/app\/chats\/[0-9a-f-]+/);
    await expect(pageB).toHaveURL(/\/app\/chats\/[0-9a-f-]+/);
    await expect(pageA.getByRole('textbox', { name: 'Message' })).toBeVisible();
    await expect(pageB.getByRole('textbox', { name: 'Message' })).toBeVisible();

    const greeting = `hello ${bob.username}`;
    await pageA.getByRole('textbox', { name: 'Message' }).fill(greeting);
    await pageA.getByRole('button', { name: 'Send' }).click();

    // The sender sees an optimistic bubble then crypto-backed confirmation;
    // the recipient sees the decrypted plaintext from the WS envelope.
    await expect(pageA.locator('.chat-messages').getByText(greeting)).toBeVisible();
    await expect(pageB.locator('.chat-messages').getByText(greeting)).toBeVisible();
    await expect(pageA.getByLabel('Read')).toBeVisible();

    const reply = `hi ${alice.username}`;
    await pageB.getByRole('textbox', { name: 'Message' }).fill(reply);
    await pageB.getByRole('button', { name: 'Send' }).click();

    await expect(pageA.locator('.chat-messages').getByText(reply)).toBeVisible();
    await expect(pageB.getByLabel('Read')).toBeVisible();
  } finally {
    await contextA.close();
    await contextB.close();
  }
});
