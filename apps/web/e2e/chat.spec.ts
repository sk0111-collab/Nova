import { expect, test, type Page } from '@playwright/test';
import { apiCreateDirect, apiLogin, apiMessageMeta, apiRegisterAndVerify } from './helpers/api';
import { gotoAndHydrate, registerAndVerify, signIn, uniqueAccount } from './helpers/auth';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';

/** Counts local plaintext records through the browser, never through the API. */
async function localMessageCount(
  page: Page,
  conversationId: string,
  needle: string,
): Promise<number> {
  return page.evaluate(
    async ({ conversationId: wantedConversation, needle: wantedText }) => {
      const db = await new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open('nova-messages');
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
      try {
        const records = await new Promise<{ conversationId: string; bodyJson: string | null }[]>(
          (resolve, reject) => {
            const request = db.transaction('messages', 'readonly').objectStore('messages').getAll();
            request.onsuccess = () => resolve(request.result);
            request.onerror = () => reject(request.error);
          },
        );
        return records.filter(
          (record) =>
            record.conversationId === wantedConversation &&
            typeof record.bodyJson === 'string' &&
            record.bodyJson.includes(wantedText),
        ).length;
      } finally {
        db.close();
      }
    },
    { conversationId, needle },
  );
}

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

test('offline recipient reconnects and drains the pending message exactly once', async ({
  browser,
}) => {
  const alice = uniqueAccount('offa');
  const bob = uniqueAccount('offb');

  const contextA = await browser.newContext({ baseURL });
  const contextB = await browser.newContext({ baseURL });
  const pageA = await contextA.newPage();
  let pageB = await contextB.newPage();

  try {
    // Provision accounts through the API; this task is about offline delivery,
    // not re-testing the registration screens already covered by auth.spec.ts.
    await apiRegisterAndVerify(alice);
    await apiRegisterAndVerify(bob);

    const sessionA = await apiLogin(alice);
    const sessionB = await apiLogin(bob);
    const conversationId = await apiCreateDirect(sessionA.accessToken, sessionB.userId);
    const baselineMeta = await apiMessageMeta(sessionA.accessToken, conversationId);
    expect(baselineMeta).toHaveLength(0);

    await signIn(pageA, alice);
    await signIn(pageB, bob);
    await expect(pageA.getByText('Live', { exact: true })).toBeVisible();
    await expect(pageB.getByText('Live', { exact: true })).toBeVisible();
    await pageA.locator('a.conversation-item').first().click();
    await pageB.locator('a.conversation-item').first().click();
    await expect(pageA).toHaveURL(/\/app\/chats\/[0-9a-f-]+/);
    await expect(pageB).toHaveURL(/\/app\/chats\/[0-9a-f-]+/);
    await expect(pageA.getByRole('textbox', { name: 'Message' })).toBeVisible();
    await expect(pageB.getByRole('textbox', { name: 'Message' })).toBeVisible();

    // Closing B's tab is an unambiguous offline state: the WebSocket closes and
    // the browser keeps only its refresh cookie and IndexedDB keys locally.
    await pageB.close();

    const offlineGreeting = `offline ${bob.username}`;
    await pageA.getByRole('textbox', { name: 'Message' }).fill(offlineGreeting);
    await pageA.getByRole('button', { name: 'Send' }).click();
    await expect(pageA.locator('.chat-messages').getByText(offlineGreeting)).toBeVisible();
    await expect(pageA.getByLabel('Sent')).toBeVisible();

    // The message row and pending envelope are stored server-side while B is
    // offline; the content-free meta endpoint exposes the delivery state.
    await expect
      .poll(async () => (await apiMessageMeta(sessionA.accessToken, conversationId)).length)
      .toBe(baselineMeta.length + 1);
    const pendingMeta = (await apiMessageMeta(sessionA.accessToken, conversationId)).find(
      (item) => !baselineMeta.some((old) => old.id === item.id),
    );
    expect(pendingMeta).toBeDefined();
    if (pendingMeta === undefined) {
      throw new Error('Offline message was not stored server-side');
    }
    expect(pendingMeta.delivered_at).toBeNull();
    expect(pendingMeta.read_at).toBeNull();

    // Reopening B in the same context proves nothing arrived while offline.
    pageB = await contextB.newPage();
    // Let bootstrap's silent refresh finish before navigating again. Refresh
    // rotates the cookie server-side, so navigating mid-flight can abort the
    // response carrying the new cookie and strand the browser with a revoked
    // token (which then redirects to /login instead of restoring the session).
    const refreshed = pageB.waitForResponse((response) =>
      response.url().includes('/v1/auth/refresh'),
    );
    await gotoAndHydrate(pageB, '/login');
    await refreshed;
    expect(await localMessageCount(pageB, conversationId, offlineGreeting)).toBe(0);

    // Reconnect with the existing refresh cookie: signing in again would bind a
    // new session and invalidate the device's realtime ticket (Section 10.1).
    await gotoAndHydrate(pageB, `/app/chats/${conversationId}`);
    await expect(pageB.getByText('Live', { exact: true })).toBeVisible();
    await expect(pageB.locator('.chat-messages').getByText(offlineGreeting)).toBeVisible();
    await expect.poll(() => localMessageCount(pageB, conversationId, offlineGreeting)).toBe(1);

    // B receives the drained envelope, persists it once, and acks it; the
    // sender's ticks and the server's content-free meta both confirm the ack.
    await expect
      .poll(async () => {
        const items = await apiMessageMeta(sessionA.accessToken, conversationId);
        return items.find((item) => item.id === pendingMeta.id)?.delivered_at ?? null;
      })
      .not.toBeNull();
    await expect
      .poll(async () => {
        const items = await apiMessageMeta(sessionA.accessToken, conversationId);
        return items.find((item) => item.id === pendingMeta.id)?.read_at ?? null;
      })
      .not.toBeNull();
    await expect(pageA.getByLabel('Read')).toBeVisible();

    // A second reconnect must not duplicate the drained message.
    await gotoAndHydrate(pageB, `/app/chats/${conversationId}`);
    await expect(pageB.locator('.chat-messages').getByText(offlineGreeting)).toBeVisible();
    await expect.poll(() => localMessageCount(pageB, conversationId, offlineGreeting)).toBe(1);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});
