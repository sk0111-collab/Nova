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
    return { accessToken: body.access_token, userId: body.user.id };
  } finally {
    await context.dispose();
  }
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
