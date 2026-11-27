import { randomUUID } from 'node:crypto';
import { expect, test } from '@playwright/test';
import {
  apiFirstDeviceId,
  apiLogin,
  apiRefreshAccessToken,
  apiRegisterAndVerify,
  apiSendMessageStatus,
} from './helpers/api';
import { gotoAndHydrate, uniqueAccount } from './helpers/auth';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';
const apiURL = process.env.E2E_API_URL ?? 'http://localhost:8080';

test('group creation, management, and system messages work in the web UI', async ({ browser }) => {
  const alice = uniqueAccount('groupa');
  const bob = uniqueAccount('groupb');
  const carol = uniqueAccount('groupc');

  const contextA = await browser.newContext({ baseURL });
  const contextB = await browser.newContext({ baseURL });
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();

  try {
    // Provision accounts out of band: cold dev-server compilation of the
    // register/verify routes would otherwise consume the whole test timeout.
    await apiRegisterAndVerify(alice);
    await apiRegisterAndVerify(bob);
    await apiRegisterAndVerify(carol);

    const sessionA = await apiLogin(alice);
    const sessionB = await apiLogin(bob);
    if (sessionA.refreshCookie === undefined || sessionB.refreshCookie === undefined) {
      throw new Error('Web login did not return the HttpOnly session cookie');
    }

    // Seed the real refresh cookie and let the app bootstrap through its normal
    // silent-refresh path. This avoids cold login-route compilation while still
    // exercising every group screen through the browser.
    await contextA.addCookies([
      {
        name: 'nova_rt',
        value: sessionA.refreshCookie,
        url: `${apiURL}/v1/auth`,
        httpOnly: true,
        secure: true,
        sameSite: 'Strict',
      },
    ]);
    await contextB.addCookies([
      {
        name: 'nova_rt',
        value: sessionB.refreshCookie,
        url: `${apiURL}/v1/auth`,
        httpOnly: true,
        secure: true,
        sameSite: 'Strict',
      },
    ]);
    await gotoAndHydrate(pageA, '/app/chats');
    await gotoAndHydrate(pageB, '/app/chats');
    await expect(pageA.getByText('Live', { exact: true })).toBeVisible();
    await expect(pageB.getByText('Live', { exact: true })).toBeVisible();

    // Alice creates the group from the UI and selects Bob from user search.
    await pageA.getByTestId('new-group-link').click();
    await expect(pageA.getByTestId('group-create-page')).toBeVisible();
    await pageA.getByTestId('group-name').fill('Nova group UI');
    await pageA.getByTestId('group-member-search').fill(bob.username);
    await pageA.getByTestId('member-search-button').click();
    await pageA
      .locator('li')
      .filter({ hasText: bob.username })
      .getByTestId('member-search-result')
      .click();
    await expect(pageA.getByTestId('group-selected')).toBeVisible();
    await pageA.getByTestId('create-group').click();
    await expect(pageA).toHaveURL(/\/app\/chats\/[0-9a-f-]{36}/);
    const groupId = new URL(pageA.url()).pathname.split('/').pop() ?? '';

    await expect(pageA.locator('.system-message').getByText('You created the group')).toBeVisible();
    await expect(pageA.locator('.system-message').getByText(/You added/)).toBeVisible();

    // Bob sees the group after a fresh load and sends a message to Alice.
    await gotoAndHydrate(pageB, '/app/chats');
    await pageB.locator('a.conversation-item').filter({ hasText: 'Nova group UI' }).click();
    await expect(pageB.getByRole('textbox', { name: 'Message' })).toBeVisible();
    const groupMessage = `hello group ${alice.username}`;
    await pageB.getByRole('textbox', { name: 'Message' }).fill(groupMessage);
    await pageB.getByRole('button', { name: 'Send' }).click();
    await expect(pageB.locator('.chat-messages').getByText(groupMessage)).toBeVisible();
    await expect(pageA.locator('.chat-messages').getByText(groupMessage)).toBeVisible();

    // Alice renames the group, adds Carol, and removes Bob from the info screen.
    await pageA.getByTestId('conversation-info-link').click();
    await expect(pageA.getByTestId('group-info-page')).toBeVisible();
    await pageA.getByTestId('rename-group-input').fill('Renamed group');
    await pageA.getByTestId('rename-group-button').click();
    await expect(pageA.getByRole('heading', { name: 'Renamed group', level: 1 })).toBeVisible();

    await pageA.getByTestId('add-member-search').fill(carol.username);
    await pageA.getByTestId('member-search-button').click();
    await pageA
      .locator('li')
      .filter({ hasText: carol.username })
      .getByTestId('member-search-result')
      .click();
    await expect(
      pageA.getByTestId('group-member-row').filter({ hasText: carol.username }),
    ).toBeVisible();

    await pageA
      .getByTestId('group-member-row')
      .filter({ hasText: bob.username })
      .getByTestId('remove-member')
      .click();
    await expect(pageA.getByRole('dialog', { name: /Remove/ })).toBeVisible();
    await pageA.getByRole('button', { name: 'Remove member' }).click();
    await expect(
      pageA.getByTestId('group-member-row').filter({ hasText: bob.username }),
    ).toHaveCount(0);

    await pageA.getByRole('link', { name: 'Back to chat' }).click();
    await expect(pageA.locator('.system-message').getByText('You renamed the group')).toBeVisible();
    await expect(
      pageA
        .locator('.system-message')
        .getByText(/You added/)
        .first(),
    ).toBeVisible();
    await expect(pageA.locator('.system-message').getByText(/You removed/)).toBeVisible();

    // The browser's silent refresh rotates the seeded sessions. Refresh the
    // contexts' own sessions so the out-of-band tokens are bound to the same
    // devices the UI registered.
    const aliceToken = await apiRefreshAccessToken(contextA.request);
    const bobToken = await apiRefreshAccessToken(contextB.request);

    // The removed member's device can no longer send into the conversation.
    const bobDevice = await apiFirstDeviceId(bobToken);
    const blockedStatus = await apiSendMessageStatus(bobToken, {
      conversation_id: groupId,
      sender_device_id: bobDevice,
      client_message_id: randomUUID(),
    });
    expect(blockedStatus).toBe(404);

    // The owner remains a member: the dummy envelope yields device_mismatch,
    // not the removed member's 404. No plaintext is sent in either case.
    const ownerDevice = await apiFirstDeviceId(aliceToken);
    const ownerStatus = await apiSendMessageStatus(aliceToken, {
      conversation_id: groupId,
      sender_device_id: ownerDevice,
      client_message_id: randomUUID(),
    });
    expect(ownerStatus).toBe(409);
  } finally {
    await contextA.close();
    await contextB.close();
  }
});
