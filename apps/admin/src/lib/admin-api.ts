import type {
  AdminUser,
  AdminUserDetail,
  AuditLogItem,
  CreatedAdmin,
  DashboardCounts,
  Page,
  ReportAction,
  ReportDetail,
  ReportItem,
  ResolveResult,
  SecurityPage,
  StatusResult,
} from './admin-types';
import type { AdminRole } from './roles';

const API_URL = process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080';

interface ErrorPayload {
  error?: { code?: string; message?: string };
}

export class AdminApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = 'AdminApiError';
  }
}

type HttpMethod = 'GET' | 'POST' | 'DELETE';

interface RequestOptions<B = unknown> {
  token: string;
  method?: HttpMethod;
  body?: B;
  query?: Record<string, string | number | undefined>;
}

function buildUrl(path: string, query?: Record<string, string | number | undefined>): string {
  const url = new URL(`${API_URL}${path}`);
  for (const [key, value] of Object.entries(query ?? {})) {
    if (value !== undefined && value !== '') {
      url.searchParams.set(key, String(value));
    }
  }
  return url.toString();
}

async function request<T, B = unknown>(path: string, options: RequestOptions<B>): Promise<T> {
  const headers: Record<string, string> = {
    Authorization: `Bearer ${options.token}`,
    Accept: 'application/json',
  };
  const init: RequestInit = {
    method: options.method ?? 'GET',
    headers,
    cache: 'no-store',
    credentials: 'omit',
  };
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(options.body);
  }
  const response = await fetch(buildUrl(path, options.query), init);
  if (!response.ok) {
    const payload = (await response.json().catch(() => null)) as ErrorPayload | null;
    throw new AdminApiError(
      response.status,
      payload?.error?.code ?? 'request_failed',
      payload?.error?.message ?? `Request failed (${response.status})`,
    );
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

export const adminApi = {
  dashboard: (token: string) => request<DashboardCounts>('/v1/admin/dashboard', { token }),

  listUsers: (
    token: string,
    params: { q?: string; status?: string; limit?: number; cursor?: string },
  ) => request<Page<AdminUser>>('/v1/admin/users', { token, query: params }),

  getUser: (token: string, id: string) =>
    request<AdminUserDetail>(`/v1/admin/users/${encodeURIComponent(id)}`, { token }),

  setUserStatus: (token: string, id: string, status: 'suspend' | 'reinstate', reason: string) =>
    request<StatusResult>(`/v1/admin/users/${encodeURIComponent(id)}/${status}`, {
      token,
      method: 'POST',
      body: { reason },
    }),

  revokeSessions: (token: string, id: string) =>
    request<StatusResult>(`/v1/admin/users/${encodeURIComponent(id)}/revoke-sessions`, {
      token,
      method: 'POST',
    }),

  listReports: (token: string, params: { status?: string; limit?: number; cursor?: string }) =>
    request<Page<ReportItem>>('/v1/admin/reports', { token, query: params }),

  getReport: (token: string, id: string) =>
    request<ReportDetail>(`/v1/admin/reports/${encodeURIComponent(id)}`, { token }),

  resolveReport: (token: string, id: string, action: ReportAction, note: string) =>
    request<ResolveResult>(`/v1/admin/reports/${encodeURIComponent(id)}/resolve`, {
      token,
      method: 'POST',
      body: { action, note },
    }),

  securityEvents: (
    token: string,
    params: { kind?: string; ip?: string; user_id?: string; limit?: number },
  ) => request<SecurityPage>('/v1/admin/security/events', { token, query: params }),

  auditLogs: (token: string, params: { limit?: number; cursor?: string }) =>
    request<Page<AuditLogItem>>('/v1/admin/audit-logs', { token, query: params }),

  createAdmin: (token: string, input: { email: string; password: string; role: AdminRole }) =>
    request<CreatedAdmin>('/v1/admin/admins', { token, method: 'POST', body: input }),
};
