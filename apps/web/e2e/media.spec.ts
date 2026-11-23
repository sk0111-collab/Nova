import { expect, test, type BrowserContext, type Page } from '@playwright/test';
import { readFile } from 'node:fs/promises';

import { apiCreateDirect, apiLogin, apiRegisterAndVerify } from './helpers/api';
import { gotoAndHydrate, uniqueAccount, type TestAccount } from './helpers/auth';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';
const apiURL = process.env.E2E_API_URL ?? 'http://localhost:8080';

/**
 * Logs in through the browser context's own request client so the HttpOnly
 * refresh cookie lands in that context. This avoids the fragile client-side
 * /login -> /app/chats RSC navigation on slow Windows dev servers while still
 * exercising the real authenticated UI.
 */
async function authenticateContext(context: BrowserContext, account: TestAccount): Promise<void> {
  const response = await context.request.post(`${apiURL}/v1/auth/login`, {
    data: { identifier: account.email, password: account.password },
    headers: { 'X-Nova-Client': 'web' },
  });
  if (!response.ok()) {
    throw new Error(`context login failed (${response.status()}): ${await response.text()}`);
  }
}

/** Waits for the composer's React handler so the change event cannot be lost. */
async function attachFile(page: Page, file: { name: string; mimeType: string; buffer: Buffer }) {
  await page.waitForFunction(() => {
    const input = document.querySelector('input[type="file"]');
    if (input === null) {
      return false;
    }
    for (const key of Object.keys(input)) {
      if (key.startsWith('__reactProps$')) {
        const props = (input as unknown as Record<string, unknown>)[key] as Record<string, unknown>;
        return typeof props.onChange === 'function';
      }
    }
    return false;
  });
  await page.locator('input[type="file"]').setInputFiles(file);
}

// Chromium's fake microphone lets the real MediaRecorder path run headlessly.
test.use({
  launchOptions: {
    args: ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream'],
  },
});

test('images, files, and voice notes are decrypted and previewed by the recipient', async ({
  browser,
}) => {
  test.setTimeout(600_000);
  const alice = uniqueAccount('mediaa');
  const bob = uniqueAccount('mediab');

  const contextA = await browser.newContext({ baseURL });
  const contextB = await browser.newContext({ baseURL });
  await contextA.grantPermissions(['microphone'], { origin: baseURL });
  const pageA = await contextA.newPage();
  const pageB = await contextB.newPage();

  try {
    await apiRegisterAndVerify(alice);
    await apiRegisterAndVerify(bob);
    const sessionA = await apiLogin(alice);
    const sessionB = await apiLogin(bob);
    const conversationId = await apiCreateDirect(sessionA.accessToken, sessionB.userId);

    await authenticateContext(contextA, alice);
    await authenticateContext(contextB, bob);
    await gotoAndHydrate(pageA, `/app/chats/${conversationId}`);
    await gotoAndHydrate(pageB, `/app/chats/${conversationId}`);
    await expect(pageA.getByText('Live', { exact: true })).toBeVisible();
    await expect(pageB.getByText('Live', { exact: true })).toBeVisible();
    await expect(pageA.getByRole('textbox', { name: 'Message' })).toBeVisible();
    await expect(pageB.getByRole('textbox', { name: 'Message' })).toBeVisible();

    // File: prove the recipient downloads byte-for-byte plaintext from the
    // client-side encrypted attachment.
    const secret = `media secret ${Date.now()}`;
    await attachFile(pageA, {
      name: 'secret.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from(secret, 'utf8'),
    });
    await expect(pageA.locator('.media-file')).toContainText('secret.txt');
    await expect(pageB.locator('.media-file')).toContainText('secret.txt');
    const downloadPromise = pageB.waitForEvent('download');
    await pageB.locator('.media-file').click();
    const download = await downloadPromise;
    const downloadPath = await download.path();
    expect(downloadPath).not.toBeNull();
    expect(await readFile(downloadPath!, 'utf8')).toBe(secret);

    // Image: the decrypted blob must decode into a previewable image.
    const png = Buffer.from(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9Y2WkAAAAASUVORK5CYII=',
      'base64',
    );
    await attachFile(pageA, { name: 'pixel.png', mimeType: 'image/png', buffer: png });
    const recipientImage = pageB.locator('.media-image');
    await expect(recipientImage).toBeVisible();
    await expect
      .poll(() => recipientImage.evaluate((image: HTMLImageElement) => image.naturalWidth))
      .toBe(1);

    // Voice note: exercise the real MediaRecorder -> encrypt -> send path.
    await pageA.getByRole('button', { name: 'Record voice note' }).click();
    await expect(pageA.getByRole('button', { name: 'Stop recording' })).toBeVisible();
    await pageA.waitForTimeout(800);
    await pageA.getByRole('button', { name: 'Stop recording' }).click();
    await expect(pageB.locator('.media-audio')).toBeVisible();
  } finally {
    await contextA.close();
    await contextB.close();
  }
});
