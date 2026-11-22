import { bytesToHex, hexToBytes, type SecureKeyStore } from '@nova/crypto';
import * as SecureStore from 'expo-secure-store';

/**
 * All key material lives in the device keystore with
 * `WHEN_UNLOCKED_THIS_DEVICE_ONLY` (Section 11.2). Nothing is written to
 * AsyncStorage or to SQLite in plaintext.
 */
export const secureKeyStore: SecureKeyStore = {
  get: async (key) => {
    const raw = await SecureStore.getItemAsync(key);
    return raw === null ? null : hexToBytes(raw);
  },
  put: async (key, value) => {
    await SecureStore.setItemAsync(key, bytesToHex(value), {
      keychainAccessible: SecureStore.WHEN_UNLOCKED_THIS_DEVICE_ONLY,
    });
  },
  delete: async (key) => {
    await SecureStore.deleteItemAsync(key);
  },
};
