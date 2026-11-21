import {
  ApiClient,
  type ApiClientOptions,
  type ClientKind,
  type TokenPair,
} from '@nova/api-client';
import Constants from 'expo-constants';
import { Platform } from 'react-native';
import { secureRefreshTokenStore } from '@/session/secureStore';

/** Device keystore for the long-lived refresh token (P6-T2 / Section 12.3). */
export interface RefreshTokenStore {
  read(): Promise<string | null>;
  write(token: string): Promise<void>;
  clear(): Promise<void>;
}

export interface MobileSessionApi {
  api: ApiClient;
  getAccessToken(): string | null;
  setTokens(tokens: TokenPair | null): Promise<void>;
  refreshAccessToken(): Promise<string | null>;
  /** Load the stored refresh token and silently mint an access token on app boot. */
  restoreSession(): Promise<boolean>;
  logout(): Promise<void>;
}

export interface MobileSessionApiOptions {
  baseUrl?: string;
  client?: ClientKind;
  fetchImpl?: typeof fetch;
  refreshTokenStore?: RefreshTokenStore;
}

interface ExpoExtra {
  apiUrl?: string;
}

export function resolveApiBaseUrl(): string {
  const extra = Constants.expoConfig?.extra as ExpoExtra | undefined;
  if (extra?.apiUrl) {
    return extra.apiUrl;
  }
  return Platform.OS === 'android' ? 'http://10.0.2.2:8080' : 'http://localhost:8080';
}

/**
 * Owns the in-memory access token and the SecureStore-backed refresh token.
 * Concurrent refreshes share one request, and every rotation is written back to
 * the keystore before the promise resolves so a crash cannot lose the new token.
 */
export function createMobileSessionApi(options: MobileSessionApiOptions = {}): MobileSessionApi {
  let accessToken: string | null = null;
  let refreshToken: string | null = null;
  let refreshInFlight: Promise<string | null> | null = null;
  const store = options.refreshTokenStore ?? secureRefreshTokenStore;

  const persistRefreshToken = async (token: string | null): Promise<void> => {
    if (token) {
      await store.write(token);
    } else {
      await store.clear();
    }
  };

  const clientOptions: ApiClientOptions = {
    baseUrl: options.baseUrl ?? resolveApiBaseUrl(),
    client: options.client ?? (Platform.OS === 'ios' ? 'ios' : 'android'),
    tokenProvider: {
      getAccessToken: () => accessToken,
      refresh: () => instance.refreshAccessToken(),
    },
  };
  if (options.fetchImpl !== undefined) {
    clientOptions.fetchImpl = options.fetchImpl;
  }
  const api = new ApiClient(clientOptions);

  const instance: MobileSessionApi = {
    api,
    getAccessToken: () => accessToken,
    setTokens: async (tokens) => {
      accessToken = tokens?.access_token ?? null;
      refreshToken = tokens?.refresh_token ?? null;
      await persistRefreshToken(refreshToken);
    },
    refreshAccessToken: () => {
      const rawRefreshToken = refreshToken;
      if (!rawRefreshToken) {
        return Promise.resolve(null);
      }
      if (refreshInFlight) {
        return refreshInFlight;
      }
      refreshInFlight = (async () => {
        try {
          const pair = await api.request<TokenPair>('/auth/refresh', {
            method: 'POST',
            body: { refresh_token: rawRefreshToken },
            retry: false,
          });
          accessToken = pair.access_token;
          refreshToken = pair.refresh_token ?? null;
          await persistRefreshToken(refreshToken);
          return pair.access_token;
        } catch {
          accessToken = null;
          refreshToken = null;
          await persistRefreshToken(null);
          return null;
        } finally {
          refreshInFlight = null;
        }
      })();
      return refreshInFlight;
    },
    restoreSession: async () => {
      if (refreshToken) {
        return (await instance.refreshAccessToken()) !== null;
      }
      const stored = await store.read();
      if (!stored) {
        return false;
      }
      refreshToken = stored;
      return (await instance.refreshAccessToken()) !== null;
    },
    logout: async () => {
      try {
        await api.logout();
      } catch {
        // Clear local state even when the network call fails.
      }
      accessToken = null;
      refreshToken = null;
      await persistRefreshToken(null);
    },
  };

  return instance;
}

export const mobileSessionApi = createMobileSessionApi();
