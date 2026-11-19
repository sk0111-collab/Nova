import { ApiClient, type ApiClientOptions, type TokenPair } from '@nova/api-client';

export interface SessionApi {
  api: ApiClient;
  getAccessToken(): string | null;
  setAccessToken(token: string | null): void;
  /** Silently refreshes the access token using the HttpOnly refresh cookie. Concurrent calls share one request. */
  refreshAccessToken(): Promise<string | null>;
}

/**
 * Owns the in-memory access token and a single in-flight refresh promise.
 * The access token is never persisted to localStorage/sessionStorage (Section 12.2).
 * A factory is exported so unit tests can inject a mock fetch implementation.
 */
export function createSessionApi(fetchImpl?: typeof fetch): SessionApi {
  let accessToken: string | null = null;
  let refreshInFlight: Promise<string | null> | null = null;

  const options: ApiClientOptions = {
    baseUrl: process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080',
    client: 'web',
    tokenProvider: {
      getAccessToken: () => accessToken,
      refresh: () => instance.refreshAccessToken(),
    },
  };
  if (fetchImpl !== undefined) {
    options.fetchImpl = fetchImpl;
  }
  const api = new ApiClient(options);

  const instance: SessionApi = {
    api,
    getAccessToken: () => accessToken,
    setAccessToken: (token: string | null) => {
      accessToken = token;
    },
    refreshAccessToken: () => {
      if (refreshInFlight) {
        return refreshInFlight;
      }
      refreshInFlight = (async () => {
        try {
          const pair: TokenPair = await api.refresh();
          accessToken = pair.access_token;
          return pair.access_token;
        } catch {
          accessToken = null;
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

export const sessionApi = createSessionApi();
export const api = sessionApi.api;
