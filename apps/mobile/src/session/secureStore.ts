import * as SecureStore from 'expo-secure-store';
import type { RefreshTokenStore } from '@/api/client';

export const REFRESH_TOKEN_KEY = 'nova.refresh_token';

/**
 * The refresh token is the only secret persisted by the mobile app. It lives in
 * the device keychain/keystore with `WHEN_UNLOCKED_THIS_DEVICE_ONLY`, so it is
 * excluded from cloud keychain/backup sync and cannot be read before first unlock
 * (Section 12.3). Access tokens and key material are never written here.
 */
export const secureRefreshTokenStore: RefreshTokenStore = {
  read: () => SecureStore.getItemAsync(REFRESH_TOKEN_KEY),
  write: (token) =>
    SecureStore.setItemAsync(REFRESH_TOKEN_KEY, token, {
      keychainAccessible: SecureStore.WHEN_UNLOCKED_THIS_DEVICE_ONLY,
    }),
  clear: () => SecureStore.deleteItemAsync(REFRESH_TOKEN_KEY),
};
