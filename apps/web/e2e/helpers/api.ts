import { request } from '@playwright/test';
import type { TestAccount } from './auth';

const API_URL = process.env.E2E_API_URL ?? 'http://localhost:8080';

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
    extraHTTPHeaders: { 'X-Nova-Client': 'web' },
  });
  try {
    const response = await context.post('/v1/auth/login', {
      data: { identifier: account.email, password: account.password },
    });
    if (!response.ok()) {
      throw new Error(`API login failed (${response.status()}): ${await response.text()}`);
    }
    const body = (await response.json()) as LoginBody;
    return { accessToken: body.access_token, userId: body.user.id };
  } finally {
    await context.dispose();
  }
}

/** Creates (or fetches) the direct conversation used by the two-context chat test. */
export async function apiCreateDirect(token: string, otherUserId: string): Promise<string> {
  const context = await request.newContext({
    baseURL: API_URL,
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
