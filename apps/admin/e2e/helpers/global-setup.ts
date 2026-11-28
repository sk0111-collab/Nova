import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import path from 'node:path';
import { request } from '@playwright/test';
import { loadRepoEnv, repoRoot } from './env';
import { writeFixture, type AdminCredential } from './fixtures';
import { waitForVerificationToken } from './mailpit';
import { clearRateLimits } from './reset-rate-limits';

interface LoginBody {
  access_token: string;
  user: { id: string };
}

function credential(prefix: string): AdminCredential {
  const stamp = `${Date.now()}${randomUUID().replaceAll('-', '').slice(0, 8)}`;
  return { email: `${prefix}-${stamp}@example.test`, password: 'correct-horse-battery-staple' };
}

function seedAdmin(account: AdminCredential, role: string): void {
  execFileSync('go', ['run', './cmd/seed-admin'], {
    cwd: path.join(repoRoot(), 'apps', 'api'),
    env: {
      ...process.env,
      NOVA_DB_URL:
        process.env.NOVA_DB_URL ?? 'postgres://nova:nova_dev@localhost:5432/nova?sslmode=disable',
      NOVA_ADMIN_EMAIL: account.email,
      NOVA_ADMIN_PASSWORD: account.password,
      NOVA_ADMIN_ROLE: role,
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

async function seedReport(): Promise<{
  reportId: string;
  messageReportId: string;
  username: string;
}> {
  const apiUrl =
    process.env.E2E_API_URL ?? process.env.NOVA_PUBLIC_API_URL ?? 'http://localhost:8080';
  const stamp = `${Date.now()}${randomUUID().replaceAll('-', '').slice(0, 8)}`;
  const account = {
    email: `admin-report-${stamp}@example.test`,
    username: `admin_r_${stamp}`.slice(0, 30),
    password: 'correct-horse-battery-staple',
  };
  const api = await request.newContext({
    baseURL: apiUrl,
    timeout: 300_000,
    extraHTTPHeaders: { 'X-Nova-Client': 'web' },
  });
  try {
    const registered = await api.post('/v1/auth/register', {
      data: { email: account.email, username: account.username, password: account.password },
    });
    await registered.text();
    if (!registered.ok() && registered.status() !== 409) {
      throw new Error(
        `Admin E2E user registration failed (${registered.status()}): ${await registered.text()}`,
      );
    }
    const token = await waitForVerificationToken(account.email);
    const verified = await api.post('/v1/auth/verify-email', { data: { token } });
    await verified.text();
    const loggedIn = await api.post('/v1/auth/login', {
      data: { identifier: account.email, password: account.password },
      headers: { 'X-Nova-Client': 'web' },
    });
    if (!loggedIn.ok()) {
      throw new Error(`Admin E2E user login failed (${loggedIn.status()})`);
    }
    const { access_token: accessToken, user } = (await loggedIn.json()) as LoginBody;

    const headers = { Authorization: `Bearer ${accessToken}` };
    const report = await api.post('/v1/reports', {
      headers,
      data: {
        target_type: 'user',
        target_id: user.id,
        reason: 'spam',
        details: 'E2E admin console report created by Playwright global setup',
      },
    });
    if (!report.ok()) {
      throw new Error(
        `Admin E2E report creation failed (${report.status()}): ${await report.text()}`,
      );
    }
    const reportBody = (await report.json()) as { id: string };

    const messageReport = await api.post('/v1/reports', {
      headers,
      data: {
        target_type: 'message',
        target_id: randomUUID(),
        reason: 'harassment',
        details: 'Reporter chose to share this message excerpt',
        evidence: {
          conversation_id: randomUUID(),
          sender_user_id: user.id,
          excerpt: 'Reporter-selected excerpt for admin UI',
        },
      },
    });
    if (!messageReport.ok()) {
      throw new Error(
        `Admin E2E message report failed (${messageReport.status()}): ${await messageReport.text()}`,
      );
    }
    const messageBody = (await messageReport.json()) as { id: string };
    return { reportId: reportBody.id, messageReportId: messageBody.id, username: account.username };
  } finally {
    await api.dispose();
  }
}

async function warmRoutes(reportId: string): Promise<void> {
  const baseURL = process.env.E2E_ADMIN_BASE_URL ?? 'http://localhost:3001';
  for (const route of [
    '/login',
    '/dashboard',
    '/users',
    `/users/${randomUUID()}`,
    '/reports',
    `/reports/${reportId}`,
    '/security',
    '/audit-logs',
    '/admins',
  ]) {
    try {
      const response = await fetch(`${baseURL}${route}`, { signal: AbortSignal.timeout(180_000) });
      console.log(`[admin e2e] warmed ${route} (${response.status})`);
    } catch (err) {
      console.warn(
        `[admin e2e] Could not warm ${route}: ${err instanceof Error ? err.message : String(err)}`,
      );
    }
  }
}

export default async function globalSetup(): Promise<void> {
  loadRepoEnv();
  clearRateLimits();
  const superAdmin = credential('e2e-super');
  const secondSuperAdmin = credential('e2e-super2');
  const moderator = credential('e2e-mod');
  seedAdmin(superAdmin, 'super_admin');
  seedAdmin(secondSuperAdmin, 'super_admin');
  seedAdmin(moderator, 'moderator');
  const report = await seedReport();
  writeFixture({
    superAdmin,
    secondSuperAdmin,
    moderator,
    reportId: report.reportId,
    messageReportId: report.messageReportId,
    targetUsername: report.username,
    secrets: {},
  });
  await warmRoutes(report.reportId);
}
