import { randomUUID } from 'node:crypto';
import { request, type APIRequestContext } from '@playwright/test';
import type { TestAccount } from './auth';
import { verificationTokenPattern, waitForEmailToken } from './mailpit';
import { clearRateLimits } from './reset-rate-limits';

const API_URL = process.env.E2E_API_URL ?? 'http://localhost:8080';
const API_TIMEOUT_MS = 300_000;
const TRANSIENT_ERROR = /ECONNRESET|socket hang up|ECONNREFUSED|ETIMEDOUT/i;

/** Retries only connection-level failures; HTTP responses are returned as-is. */
export async function retryTransient<T>(run: () => Promise<T>, attempts = 5): Promise<T> {
  let lastError: unknown;
  for (let attempt = 1; attempt <= attempts; attempt += 1) {
    try {
      return await run();
    } catch (error) {
      lastError = error;
      const message = error instanceof Error ? error.message : String(error);
      if (!TRANSIENT_ERROR.test(message) || attempt === attempts) {
        throw error;
      }
      await new Promise((resolve) => setTimeout(resolve, 1000 * attempt));
    }
  }
  throw lastError;
}

export interface ApiSession {
  accessToken: string;
  userId: string;
  /** Raw HttpOnly web session cookie, for seeding a browser context. */
  refreshCookie?: string | undefined;
}

interface LoginBody {
  access_token: string;
  user: { id: string };
}

/** Logs in out-of-band so a test can seed data before the UI loads. */
export async function apiLogin(account: TestAccount): Promise<ApiSession> {
  const context = await request.newContext({
    baseURL: API_URL,
    timeout: API_TIMEOUT_MS,
    extraHTTPHeaders: { 'X-Nova-Client': 'web' },
  });
  try {
    const response = await retryTransient(() =>
      context.post('/v1/auth/login', {
        data: { identifier: account.email, password: account.password },
      }),
    );
    if (!response.ok()) {
      throw new Error(`API login failed (${response.status()}): ${await response.text()}`);
    }
    const body = (await response.json()) as LoginBody;
    const cookieHeader = response.headers()['set-cookie'] ?? '';
    const cookie = cookieHeader.match(/(?:^|;\s*)nova_rt=([^;]+)/)?.[1];
    return { accessToken: body.access_token, userId: body.user.id, refreshCookie: cookie };
  } finally {
    await context.dispose();
  }
}

/**
 * Refreshes a browser context's seeded web session and returns its access
 * token. Refresh rotation carries the context's registered devices to the new
 * session (Section 8.1), which the out-of-band send checks require.
 */
export async function apiRefreshAccessToken(context: APIRequestContext): Promise<string> {
  const response = await retryTransient(() =>
    context.post(`${API_URL}/v1/auth/refresh`, {
      headers: { 'X-Nova-Client': 'web' },
      data: {},
    }),
  );
  if (!response.ok()) {
    throw new Error(`API refresh failed (${response.status()}): ${await response.text()}`);
  }
  const body = (await response.json()) as { access_token: string };
  return body.access_token;
}

/** Confirms a lost register/verify response actually succeeded before failing. */
async function loginSucceeds(context: APIRequestContext, account: TestAccount): Promise<boolean> {
  const response = await retryTransient(() =>
    context.post('/v1/auth/login', {
      data: { identifier: account.email, password: account.password },
    }),
  );
  await response.text();
  return response.ok();
}

/** Provisions a verified throwaway account without paying UI compile time in E2E. */
export async function apiRegisterAndVerify(account: TestAccount): Promise<void> {
  clearRateLimits();
  const context = await request.newContext({
    baseURL: API_URL,
    timeout: API_TIMEOUT_MS,
    extraHTTPHeaders: { 'X-Nova-Client': 'web' },
  });
  try {
    const registered = await retryTransient(() =>
      context.post('/v1/auth/register', {
        data: {
          email: account.email,
          username: account.username,
          password: account.password,
        },
      }),
    );
    if (registered.status() === 409) {
      await registered.text();
      if (!(await loginSucceeds(context, account))) {
        throw new Error('API register conflicted with an existing account');
      }
    } else if (!registered.ok()) {
      throw new Error(`API register failed (${registered.status()}): ${await registered.text()}`);
    }
    const token = await waitForEmailToken(account.email, verificationTokenPattern());
    const verified = await retryTransient(() =>
      context.post('/v1/auth/verify-email', { data: { token } }),
    );
    if (!verified.ok()) {
      const detail = await verified.text();
      if (!(await loginSucceeds(context, account))) {
        throw new Error(`API verify failed (${verified.status()}): ${detail}`);
      }
    }
  } finally {
    await context.dispose();
  }
}

export interface MessageMetaItem {
  id: string;
  sender_user_id: string;
  created_at: string;
  delivered_at: string | null;
  read_at: string | null;
}

/** Reads the content-free meta endpoint so tests can assert delivery without plaintext. */
export async function apiMessageMeta(
  token: string,
  conversationId: string,
): Promise<MessageMetaItem[]> {
  const context = await request.newContext({
    baseURL: API_URL,
    timeout: API_TIMEOUT_MS,
    extraHTTPHeaders: {
      Authorization: `Bearer ${token}`,
      'X-Nova-Client': 'web',
    },
  });
  try {
    const response = await context.get(
      `/v1/conversations/${encodeURIComponent(conversationId)}/meta`,
    );
    if (!response.ok()) {
      throw new Error(`Message meta failed (${response.status()}): ${await response.text()}`);
    }
    const body = (await response.json()) as { items: MessageMetaItem[] };
    return body.items ?? [];
  } finally {
    await context.dispose();
  }
}

/** Returns the first active device id for an account, for out-of-band sends. */
export async function apiFirstDeviceId(token: string): Promise<string> {
  const context = await request.newContext({
    baseURL: API_URL,
    timeout: API_TIMEOUT_MS,
    extraHTTPHeaders: {
      Authorization: `Bearer ${token}`,
      'X-Nova-Client': 'web',
    },
  });
  try {
    const response = await context.get('/v1/devices');
    if (!response.ok()) {
      throw new Error(`Device list failed (${response.status()}): ${await response.text()}`);
    }
    const body = (await response.json()) as { items: { id: string; status: string }[] };
    const device = body.items.find((item) => item.status === 'active') ?? body.items[0];
    if (device === undefined) {
      throw new Error('Device list returned no devices');
    }
    return device.id;
  } finally {
    await context.dispose();
  }
}

/** Sends an encrypted-shape message out of band; returns the HTTP status only. */
export async function apiSendMessageStatus(
  token: string,
  input: {
    conversation_id: string;
    sender_device_id: string;
    client_message_id: string;
  },
): Promise<number> {
  const context = await request.newContext({
    baseURL: API_URL,
    timeout: API_TIMEOUT_MS,
    extraHTTPHeaders: {
      Authorization: `Bearer ${token}`,
      'X-Nova-Client': 'web',
    },
  });
  try {
    const response = await context.post('/v1/messages', {
      data: {
        conversation_id: input.conversation_id,
        sender_device_id: input.sender_device_id,
        client_message_id: input.client_message_id,
        // One well-formed dummy envelope clears request validation so the test
        // observes the server's membership decision, not a schema error.
        envelopes: [
          {
            recipient_device_id: randomUUID(),
            envelope_type: 1,
            ciphertext: 'AA==',
          },
        ],
      },
    });
    await response.text();
    return response.status();
  } finally {
    await context.dispose();
  }
}

/** Creates (or fetches) the direct conversation used by the two-context chat test. */
export async function apiCreateDirect(token: string, otherUserId: string): Promise<string> {
  const context = await request.newContext({
    baseURL: API_URL,
    timeout: API_TIMEOUT_MS,
    extraHTTPHeaders: {
      Authorization: `Bearer ${token}`,
      'X-Nova-Client': 'web',
    },
  });
  try {
    const response = await context.post('/v1/conversations', {
      data: { type: 'direct', user_id: otherUserId },
    });
    if (!response.ok()) {
      throw new Error(
        `Create conversation failed (${response.status()}): ${await response.text()}`,
      );
    }
    const body = (await response.json()) as { id: string };
    return body.id;
  } finally {
    await context.dispose();
  }
}
