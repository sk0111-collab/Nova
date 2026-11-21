import { createMobileSessionApi } from './client';

function jsonResponse(status: number, body: unknown): Response {
  return {
    status,
    ok: status >= 200 && status < 300,
    headers: { get: () => null },
    text: async () => JSON.stringify(body),
  } as unknown as Response;
}

describe('createMobileSessionApi', () => {
  it('refreshes with the JSON refresh token and retries the original request', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockResolvedValueOnce(jsonResponse(401, { error: { code: 'unauthorized', message: 'no' } }))
      .mockResolvedValueOnce(
        jsonResponse(200, {
          access_token: 'access-new',
          refresh_token: 'refresh-new',
          expires_in: 900,
        }),
      )
      .mockResolvedValueOnce(jsonResponse(200, { ok: true }));
    const session = createMobileSessionApi({
      client: 'ios',
      fetchImpl: fetchImpl as unknown as typeof fetch,
    });
    session.setTokens({
      access_token: 'access-old',
      refresh_token: 'refresh-old',
      expires_in: 900,
    });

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

  it('de-duplicates concurrent refreshes and rotates the stored refresh token', async () => {
    const fetchImpl = jest
      .fn<ReturnType<typeof fetch>, Parameters<typeof fetch>>()
      .mockResolvedValue(
        jsonResponse(200, {
          access_token: 'access-new',
          refresh_token: 'refresh-new',
          expires_in: 900,
        }),
      );
    const session = createMobileSessionApi({
      client: 'android',
      fetchImpl: fetchImpl as unknown as typeof fetch,
    });
    session.setTokens({
      access_token: 'access-old',
      refresh_token: 'refresh-old',
      expires_in: 900,
    });

    const [first, second] = await Promise.all([
      session.refreshAccessToken(),
      session.refreshAccessToken(),
    ]);

    expect(fetchImpl).toHaveBeenCalledTimes(1);
    expect(first).toBe('access-new');
    expect(second).toBe('access-new');

    await session.refreshAccessToken();
    expect(fetchImpl).toHaveBeenCalledTimes(2);
    expect(fetchImpl.mock.calls[1]?.[1]?.body).toBe(
      JSON.stringify({ refresh_token: 'refresh-new' }),
    );
  });
});
