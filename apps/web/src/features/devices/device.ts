import { setLocalDeviceId } from '@nova/crypto';
import { api } from '@/lib/api/client';
import { bytesToBase64 } from '@/lib/crypto/encoding';
import { ONE_TIME_PREKEY_COUNT, createCryptoEngine } from '@/lib/crypto/engine';
import { IndexedDbSecureKeyStore } from '@/lib/db/keystore';

export const DEVICE_ID_KEY = 'app:device_id';
export const NOTICE_SHOWN_KEY = 'app:new-device-notice-shown';
export const NEW_DEVICE_NOTICE =
  'This browser is a new device. Your old messages are not available here.';

export interface DeviceRegistration {
  deviceId: string;
  isNew: boolean;
}

let inFlight: Promise<DeviceRegistration> | null = null;

/** Returns the device id already provisioned in this browser, if any. */
export async function getLocalDeviceId(): Promise<string | null> {
  return new IndexedDbSecureKeyStore().readText(DEVICE_ID_KEY);
}

/**
 * Registers this browser as a device on first login and returns the server-
 * issued device id. Concurrent callers (React Strict Mode double effects)
 * share one registration so the device is never created twice.
 */
export function ensureDeviceRegistered(): Promise<DeviceRegistration> {
  if (inFlight !== null) {
    return inFlight;
  }
  inFlight = registerDevice().finally(() => {
    inFlight = null;
  });
  return inFlight;
}

async function registerDevice(): Promise<DeviceRegistration> {
  const existing = await getLocalDeviceId();
  if (existing !== null) {
    return { deviceId: existing, isNew: false };
  }

  const { engine, store } = await createCryptoEngine();
  const keys = await engine.generateDeviceKeys(ONE_TIME_PREKEY_COUNT);

  const response = await api.registerDevice({
    name: 'Web browser',
    platform: 'web',
    registration_id: keys.registrationId,
    identity_key: bytesToBase64(keys.identityKey),
    signed_prekey: {
      id: keys.signedPreKey.id,
      public_key: bytesToBase64(keys.signedPreKey.publicKey),
      signature: bytesToBase64(keys.signedPreKey.signature),
    },
    one_time_prekeys: keys.oneTimePreKeys.map((key) => ({
      id: key.id,
      public_key: bytesToBase64(key.publicKey),
    })),
  });

  // The dev engine derives session keys from both device ids, so it must see
  // the server-issued id before any session is established (Section 11.3).
  await setLocalDeviceId(store, response.device_id);
  await store.writeText(DEVICE_ID_KEY, response.device_id);
  return { deviceId: response.device_id, isNew: true };
}

/** Shows the "new device" notice once per browser. */
export async function consumeNewDeviceNotice(isNew: boolean): Promise<boolean> {
  if (!isNew) {
    return false;
  }
  const store = new IndexedDbSecureKeyStore();
  const shown = await store.readText(NOTICE_SHOWN_KEY);
  if (shown === '1') {
    return false;
  }
  await store.writeText(NOTICE_SHOWN_KEY, '1');
  return true;
}
