import { describe, expect, it, vi } from 'vitest';
import { createSessionApi } from './client';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('session handling', () => {
  it('keeps the access token in memory only', () => {
    const session = createSessionApi(vi.fn());
    session.setAccessToken('secret-token');
    expect(session.getAccessToken()).toBe('secret-token');
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
  });

  it('shares one in-flight refresh across concurrent callers', async () => {
    let resolveFetch!: (response: Response) => void;
    const fetchImpl = vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          resolveFetch = resolve;
        }),
    );
    const session = createSessionApi(fetchImpl);

    const first = session.refreshAccessToken();
    const second = session.refreshAccessToken();
    expect(fetchImpl).toHaveBeenCalledTimes(1);

    resolveFetch(jsonResponse({ access_token: 'fresh-token', expires_in: 900 }));
    await expect(Promise.all([first, second])).resolves.toEqual(['fresh-token', 'fresh-token']);
    expect(session.getAccessToken()).toBe('fresh-token');
    expect(fetchImpl).toHaveBeenCalledTimes(1);
  });

  it('retries a 401 authenticated request once after a silent refresh', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse({ error: { code: 'unauthorized', message: 'expired' } }, 401),
      )
      .mockResolvedValueOnce(jsonResponse({ access_token: 'replacement', expires_in: 900 }))
      .mockResolvedValueOnce(jsonResponse({ id: 'user-1', display_name: 'Ada' }));
    const session = createSessionApi(fetchImpl);
    session.setAccessToken('expired-token');

    const result = await session.api.request<{ id: string }>('/users/me', { auth: true });

    expect(result.id).toBe('user-1');
    expect(fetchImpl).toHaveBeenCalledTimes(3);
    expect(session.getAccessToken()).toBe('replacement');
  });

  it('clears the access token when the refresh fails', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValue(
        jsonResponse({ error: { code: 'unauthorized', message: 'no session' } }, 401),
      );
    const session = createSessionApi(fetchImpl);
    session.setAccessToken('expired-token');

    await expect(session.refreshAccessToken()).resolves.toBeNull();
    expect(session.getAccessToken()).toBeNull();
  });

  it('allows a new refresh after the previous one settles', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ access_token: 'one', expires_in: 900 }))
      .mockResolvedValueOnce(jsonResponse({ access_token: 'two', expires_in: 900 }));
    const session = createSessionApi(fetchImpl);

    expect(await session.refreshAccessToken()).toBe('one');
    expect(await session.refreshAccessToken()).toBe('two');
    expect(fetchImpl).toHaveBeenCalledTimes(2);
  });
});
