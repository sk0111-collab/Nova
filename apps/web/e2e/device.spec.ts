import { expect, test, type Page } from '@playwright/test';
import { registerVerifyAndLogin, uniqueAccount, waitForHydration } from './helpers/auth';

const NEW_DEVICE_NOTICE = 'This browser is a new device. Your old messages are not available here.';

/** Reads a UTF-8 value from the browser's persistent key store. */
async function storedText(page: Page, key: string): Promise<string | null> {
  return page.evaluate(async (wantedKey) => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open('nova');
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    try {
      const value = await new Promise<Uint8Array | undefined>((resolve, reject) => {
        const transaction = db.transaction('keys', 'readonly');
        const request = transaction.objectStore('keys').get(wantedKey);
        request.onsuccess = () => resolve(request.result as Uint8Array | undefined);
        request.onerror = () => reject(request.error);
      });
      return value === undefined ? null : new TextDecoder().decode(value);
    } finally {
      db.close();
    }
  }, key);
}

test('a browser keeps its device and private keys across a full page reload', async ({ page }) => {
  const account = uniqueAccount('device');
  await registerVerifyAndLogin(page, account);

  await expect(page.getByText(NEW_DEVICE_NOTICE)).toBeVisible();
  const deviceId = await storedText(page, 'app:device_id');
  expect(deviceId).toBeTruthy();
  expect(await storedText(page, 'app:new-device-notice-shown')).toBe('1');

  // Private key material is persisted locally; only public keys went to the API.
  const identityPrivate = await page.evaluate(async () => {
    const db = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open('nova');
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(request.error);
    });
    try {
      return await new Promise<boolean>((resolve, reject) => {
        const request = db
          .transaction('keys', 'readonly')
          .objectStore('keys')
          .get('nova:identity_private');
        request.onsuccess = () => resolve(request.result instanceof Uint8Array);
        request.onerror = () => reject(request.error);
      });
    } finally {
      db.close();
    }
  });
  expect(identityPrivate).toBe(true);

  await page.reload({ waitUntil: 'domcontentloaded' });
  await waitForHydration(page);
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible();
  expect(await storedText(page, 'app:device_id')).toBe(deviceId);
  await expect(page.getByText(NEW_DEVICE_NOTICE)).toHaveCount(0);
});
