import {
  ApiClient,
  type ApiClientOptions,
  type ClientKind,
  type TokenPair,
} from '@nova/api-client';
import Constants from 'expo-constants';
import { Platform } from 'react-native';

export interface MobileSessionApi {
  api: ApiClient;
  getAccessToken(): string | null;
  setTokens(tokens: TokenPair | null): void;
  refreshAccessToken(): Promise<string | null>;
}

export interface MobileSessionApiOptions {
  baseUrl?: string;
  client?: ClientKind;
  fetchImpl?: typeof fetch;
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
 * Mobile session API scaffold. The access token stays in memory; P6-T2 supplies
 * the SecureStore-backed refresh-token persistence around this interface.
 */
export function createMobileSessionApi(options: MobileSessionApiOptions = {}): MobileSessionApi {
  let accessToken: string | null = null;
  let refreshToken: string | null = null;
  let refreshInFlight: Promise<string | null> | null = null;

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
    setTokens: (tokens) => {
      accessToken = tokens?.access_token ?? null;
      refreshToken = tokens?.refresh_token ?? null;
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
          return pair.access_token;
        } catch {
          accessToken = null;
          refreshToken = null;
          return null;
        } finally {
          refreshInFlight = null;
        }
      })();
      return refreshInFlight;
    },
  };

  return instance;
}

export const mobileSessionApi = createMobileSessionApi();
