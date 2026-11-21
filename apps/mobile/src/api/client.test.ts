import { createMobileSessionApi, type RefreshTokenStore } from './client';

function jsonResponse(status: number, body: unknown): Response {
  return {
    status,
    ok: status >= 200 && status < 300,
    headers: { get: () => null },
    text: async () => JSON.stringify(body),
  } as unknown as Response;
}

function tokenPair(
  access: string,
  refresh: string,
): {
  access_token: string;
  refresh_token: string;
  expires_in: number;
} {
  return { access_token: access, refresh_token: refresh, expires_in: 900 };
}

function createStore(initial: string | null = null): {
  store: RefreshTokenStore;
  current: () => string | null;
  write: jest.Mock;
  clear: jest.Mock;
  read: jest.Mock;
} {
  let value = initial;
  const read = jest.fn(async () => value);
  const write = jest.fn(async (token: string) => {
    value = token;
  });
  const clear = jest.fn(async () => {
    value = null;
  });
  return {
    store: { read, write, clear },
    current: () => value,
    read,
    write,
    clear,
  };
}

describe('createMobileSessionApi', () => {
  it('refreshes with the JSON refresh token and retries the original request', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockResolvedValueOnce(jsonResponse(401, { error: { code: 'unauthorized', message: 'no' } }))
      .mockResolvedValueOnce(jsonResponse(200, tokenPair('access-new', 'refresh-new')))
      .mockResolvedValueOnce(jsonResponse(200, { ok: true }));
    const session = createMobileSessionApi({
      client: 'ios',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      refreshTokenStore: createStore().store,
    });
    await session.setTokens(tokenPair('access-old', 'refresh-old'));

    await session.api.request('/users/me', { auth: true });

    expect(fetchImpl).toHaveBeenCalledTimes(3);
    expect(fetchImpl.mock.calls[0]?.[1]?.headers).toMatchObject({
      Authorization: 'Bearer access-old',
    });
    expect(fetchImpl.mock.calls[1]?.[0]).toContain('/v1/auth/refresh');
    expect(fetchImpl.mock.calls[1]?.[1]?.body).toBe(
      JSON.stringify({ refresh_token: 'refresh-old' }),
    );
    expect(fetchImpl.mock.calls[2]?.[1]?.headers).toMatchObject({
      Authorization: 'Bearer access-new',
    });
    expect(session.getAccessToken()).toBe('access-new');
  });

  it('de-duplicates concurrent refreshes and persists the rotated refresh token', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockResolvedValue(jsonResponse(200, tokenPair('access-new', 'refresh-new')));
    const { store, current, write } = createStore('refresh-old');
    const session = createMobileSessionApi({
      client: 'android',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      refreshTokenStore: store,
    });
    await session.setTokens(tokenPair('access-old', 'refresh-old'));

    const [first, second] = await Promise.all([
      session.refreshAccessToken(),
      session.refreshAccessToken(),
    ]);

    expect(fetchImpl).toHaveBeenCalledTimes(1);
    expect(first).toBe('access-new');
    expect(second).toBe('access-new');
    expect(current()).toBe('refresh-new');
    expect(write).toHaveBeenCalledWith('refresh-new');

    await session.refreshAccessToken();
    expect(fetchImpl).toHaveBeenCalledTimes(2);
    expect(fetchImpl.mock.calls[1]?.[1]?.body).toBe(
      JSON.stringify({ refresh_token: 'refresh-new' }),
    );
  });

  it('setTokens writes the refresh token to the keystore and never the access token', async () => {
    const { store, write, clear } = createStore();
    const session = createMobileSessionApi({
      client: 'ios',
      refreshTokenStore: store,
    });

    await session.setTokens(tokenPair('access-1', 'refresh-1'));
    expect(write).toHaveBeenCalledWith('refresh-1');
    expect(clear).not.toHaveBeenCalled();

    await session.setTokens(null);
    expect(session.getAccessToken()).toBeNull();
    expect(clear).toHaveBeenCalledTimes(1);
  });

  it('restoreSession hydrates from the keystore and mints an access token', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockResolvedValue(jsonResponse(200, tokenPair('restored-access', 'restored-refresh')));
    const { store, read } = createStore('stored-refresh');
    const session = createMobileSessionApi({
      client: 'ios',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      refreshTokenStore: store,
    });

    expect(session.getAccessToken()).toBeNull();
    await expect(session.restoreSession()).resolves.toBe(true);

    expect(read).toHaveBeenCalledTimes(1);
    expect(fetchImpl.mock.calls[0]?.[1]?.body).toBe(
      JSON.stringify({ refresh_token: 'stored-refresh' }),
    );
    expect(session.getAccessToken()).toBe('restored-access');
  });

  it('restoreSession is a no-op when no refresh token is stored', async () => {
    const fetchImpl = jest.fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>();
    const { store } = createStore();
    const session = createMobileSessionApi({
      client: 'ios',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      refreshTokenStore: store,
    });

    await expect(session.restoreSession()).resolves.toBe(false);
    expect(fetchImpl).not.toHaveBeenCalled();
    expect(session.getAccessToken()).toBeNull();
  });

  it('clears the stored refresh token when refresh fails', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockResolvedValue(jsonResponse(401, { error: { code: 'invalid_refresh_token' } }));
    const { store, current } = createStore();
    const session = createMobileSessionApi({
      client: 'ios',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      refreshTokenStore: store,
    });
    await session.setTokens(tokenPair('access-old', 'refresh-old'));
    expect(current()).toBe('refresh-old');

    await expect(session.refreshAccessToken()).resolves.toBeNull();
    expect(current()).toBeNull();
    expect(session.getAccessToken()).toBeNull();
  });

  it('logout clears local session even when the network call fails', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockRejectedValue(new Error('offline'));
    const { store, current } = createStore('refresh-old');
    const session = createMobileSessionApi({
      client: 'ios',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      refreshTokenStore: store,
    });
    await session.setTokens(tokenPair('access-old', 'refresh-old'));

    await session.logout();

    expect(current()).toBeNull();
    expect(session.getAccessToken()).toBeNull();
  });
});
