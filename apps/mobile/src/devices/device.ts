import type { RegisterDeviceRequest } from '@nova/api-client';
import {
  setLocalDeviceId,
  utf8,
  utf8Decode,
  type E2EEEngine,
  type SecureKeyStore,
} from '@nova/crypto';
import { Platform } from 'react-native';
import { mobileSessionApi } from '@/api/client';
import { bytesToBase64 } from '@/crypto/encoding';
import { createCryptoEngine, ONE_TIME_PREKEY_COUNT } from '@/crypto/engine';
import { secureKeyStore } from '@/crypto/keystore';

/** Separate marker from the engine's DEVICE_ID_STORE_KEY: "already registered". */
export const DEVICE_ID_KEY = 'app:device_id';

export interface DeviceRegistration {
  deviceId: string;
  isNew: boolean;
}

export interface DeviceRegistrationApi {
  registerDevice(input: RegisterDeviceRequest): Promise<{ device_id: string }>;
}

export interface DeviceRegistrationOptions {
  store: SecureKeyStore;
  api: DeviceRegistrationApi;
  createEngine: () => Promise<{ engine: E2EEEngine }>;
  platform: 'ios' | 'android';
  deviceName: string;
}

export interface DeviceRegistrationService {
  getLocalDeviceId(): Promise<string | null>;
  ensureDeviceRegistered(): Promise<DeviceRegistration>;
}

/**
 * Registers this install as a device on first authenticated use and returns the
 * server-issued device id. Concurrent callers (React Strict Mode double effects,
 * rapid screen focus) share one request so the device is never created twice.
 */
export function createDeviceRegistration(
  options: DeviceRegistrationOptions,
): DeviceRegistrationService {
  let inFlight: Promise<DeviceRegistration> | null = null;

  async function getLocalDeviceId(): Promise<string | null> {
    const raw = await options.store.get(DEVICE_ID_KEY);
    return raw === null ? null : utf8Decode(raw);
  }

  async function registerDevice(): Promise<DeviceRegistration> {
    const existing = await getLocalDeviceId();
    if (existing !== null) {
      return { deviceId: existing, isNew: false };
    }

    const { engine } = await options.createEngine();
    const keys = await engine.generateDeviceKeys(ONE_TIME_PREKEY_COUNT);
    const response = await options.api.registerDevice({
      name: options.deviceName,
      platform: options.platform,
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
    await setLocalDeviceId(options.store, response.device_id);
    await options.store.put(DEVICE_ID_KEY, utf8(response.device_id));
    return { deviceId: response.device_id, isNew: true };
  }

  return {
    getLocalDeviceId,
    ensureDeviceRegistered: () => {
      if (inFlight === null) {
        inFlight = registerDevice().finally(() => {
          inFlight = null;
        });
      }
      return inFlight;
    },
  };
}

export const mobileDeviceRegistration = createDeviceRegistration({
  store: secureKeyStore,
  api: mobileSessionApi.api,
  createEngine: createCryptoEngine,
  platform: Platform.OS === 'ios' ? 'ios' : 'android',
  deviceName: Platform.OS === 'ios' ? 'iOS device' : 'Android device',
});
