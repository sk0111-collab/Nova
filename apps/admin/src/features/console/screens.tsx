'use client';

import Link from 'next/link';
import { useEffect, useState, type DependencyList, type FormEvent, type ReactNode } from 'react';
import { useAdminSession } from '@/features/auth/admin-session';
import { adminApi, AdminApiError } from '@/lib/admin-api';
import type { ReportAction } from '@/lib/admin-types';
import { ADMIN_ROLES, canAccess, type AdminRole } from '@/lib/roles';

interface Resource<T> {
  data: T | null;
  error: string | null;
  loading: boolean;
  reload: () => void;
}

function useResource<T>(load: () => Promise<T>, deps: DependencyList): Resource<T> {
  const [nonce, setNonce] = useState(0);
  const [state, setState] = useState<{ data: T | null; error: string | null; loading: boolean }>({
    data: null,
    error: null,
    loading: true,
  });
  useEffect(() => {
    let active = true;
    setState((previous) => ({ ...previous, error: null, loading: true }));
    load()
      .then((data) => {
        if (active) {
          setState({ data, error: null, loading: false });
        }
      })
      .catch((cause: unknown) => {
        if (active) {
          setState({
            data: null,
            error: cause instanceof Error ? cause.message : 'Unable to load this screen',
            loading: false,
          });
        }
      });
    return () => {
      active = false;
    };
    // The caller supplies the precise dependencies for each screen.
  }, [...deps, nonce]);
  return { ...state, reload: () => setNonce((value) => value + 1) };
}

function messageOf(cause: unknown): string {
  if (cause instanceof AdminApiError || cause instanceof Error) {
    return cause.message;
  }
  return 'The request failed.';
}

function Pending({
  loading,
  error,
  empty,
}: {
  loading: boolean;
  error: string | null;
  empty: boolean;
}) {
  if (loading) {
    return <p role="status">Loading…</p>;
  }
  if (error !== null) {
    return (
      <p className="form-error" role="alert">
        {error}
      </p>
    );
  }
  if (empty) {
    return <p>No records found.</p>;
  }
  return null;
}

function useToken(): string {
  const { session } = useAdminSession();
  return session?.token ?? '';
}

export function DashboardScreen() {
  const token = useToken();
  const resource = useResource(() => adminApi.dashboard(token), [token]);
  return (
    <section>
      <h1>Dashboard</h1>
      <Pending
        loading={resource.loading}
        error={resource.error}
        empty={resource.data === null && !resource.loading && resource.error === null}
      />
      {resource.data !== null ? (
        <div className="grid">
          <div className="metric">
            <span>Open reports</span>
            <strong>{resource.data.open_reports}</strong>
          </div>
          <div className="metric">
            <span>Suspended users</span>
            <strong>{resource.data.suspended_users}</strong>
          </div>
          <div className="metric">
            <span>Active sessions</span>
            <strong>{resource.data.active_sessions}</strong>
          </div>
        </div>
      ) : null}
    </section>
  );
}

export function UsersScreen() {
  const token = useToken();
  const [draftQuery, setDraftQuery] = useState('');
  const [query, setQuery] = useState('');
  const [draftStatus, setDraftStatus] = useState('');
  const [status, setStatus] = useState('');
  const resource = useResource(
    () => adminApi.listUsers(token, { q: query, status }),
    [token, query, status],
  );

  function onSearch(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setQuery(draftQuery.trim());
    setStatus(draftStatus);
  }

  return (
    <section>
      <h1>Users</h1>
      <form className="card" onSubmit={onSearch}>
        <div className="field">
          <label htmlFor="user-search">Search username or email</label>
          <input
            id="user-search"
            value={draftQuery}
            onChange={(event) => setDraftQuery(event.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="user-status">Status</label>
          <select
            id="user-status"
            value={draftStatus}
            onChange={(event) => setDraftStatus(event.target.value)}
          >
            <option value="">All</option>
            <option value="active">Active</option>
            <option value="suspended">Suspended</option>
            <option value="deleted">Deleted</option>
          </select>
        </div>
        <button className="btn" type="submit">
          Search
        </button>
      </form>
      <div className="card">
        <Pending
          loading={resource.loading}
          error={resource.error}
          empty={resource.data?.items.length === 0}
        />
        {resource.data !== null && resource.data.items.length > 0 ? (
          <table>
            <thead>
              <tr>
                <th>Username</th>
                <th>Email</th>
                <th>Status</th>
                <th>Joined</th>
              </tr>
            </thead>
            <tbody>
              {resource.data.items.map((user) => (
                <tr key={user.id}>
                  <td>
                    <Link href={`/users/${user.id}`} data-testid={`user-${user.username}`}>
                      {user.username}
                    </Link>
                  </td>
                  <td>{user.email}</td>
                  <td>{user.status}</td>
                  <td>{new Date(user.created_at).toLocaleDateString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : null}
      </div>
    </section>
  );
}

export function UserDetailScreen({ id }: { id: string }) {
  const token = useToken();
  const { session } = useAdminSession();
  const resource = useResource(() => adminApi.getUser(token, id), [token, id]);
  const [reason, setReason] = useState('');
  const [feedback, setFeedback] = useState<string | null>(null);

  async function act(label: string, run: () => Promise<unknown>) {
    setFeedback(null);
    try {
      await run();
      setFeedback(`${label} applied.`);
      resource.reload();
    } catch (cause) {
      setFeedback(messageOf(cause));
    }
  }

  return (
    <section>
      <h1>User detail</h1>
      <Pending loading={resource.loading} error={resource.error} empty={false} />
      {resource.data !== null ? (
        <>
          <div className="card">
            <h2>{resource.data.username}</h2>
            <p className="muted">{resource.data.email}</p>
            <p>
              Status: {resource.data.status} · Visibility: {resource.data.visibility}
            </p>
            <p>
              {resource.data.device_count} active devices · {resource.data.sessions.length} active
              sessions · {resource.data.reports.length} reports
            </p>
            {resource.data.bio !== '' ? <p>{resource.data.bio}</p> : null}
          </div>
          <div className="card">
            <div className="field">
              <label htmlFor="moderation-reason">Reason</label>
              <textarea
                id="moderation-reason"
                value={reason}
                onChange={(event) => setReason(event.target.value)}
              />
            </div>
            <div className="actions">
              {session !== null && canAccess(session.role, 'reports') ? (
                <>
                  <button
                    className="btn"
                    type="button"
                    onClick={() =>
                      void act('Suspension', () =>
                        adminApi.setUserStatus(token, id, 'suspend', reason),
                      )
                    }
                  >
                    Suspend user
                  </button>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    onClick={() =>
                      void act('Reinstatement', () =>
                        adminApi.setUserStatus(token, id, 'reinstate', reason),
                      )
                    }
                  >
                    Reinstate user
                  </button>
                </>
              ) : null}
              {session !== null && canAccess(session.role, 'security') ? (
                <button
                  className="btn btn-danger"
                  type="button"
                  onClick={() =>
                    void act('Session revocation', () => adminApi.revokeSessions(token, id))
                  }
                >
                  Revoke sessions
                </button>
              ) : null}
            </div>
            {feedback !== null ? <p role="status">{feedback}</p> : null}
          </div>
        </>
      ) : null}
    </section>
  );
}

export function ReportsScreen() {
  const token = useToken();
  const [draftStatus, setDraftStatus] = useState('open');
  const [status, setStatus] = useState('open');
  const resource = useResource(() => adminApi.listReports(token, { status }), [token, status]);

  return (
    <section>
      <h1>Reports queue</h1>
      <form
        className="card"
        onSubmit={(event) => {
          event.preventDefault();
          setStatus(draftStatus);
        }}
      >
        <div className="field">
          <label htmlFor="report-status">Status</label>
          <select
            id="report-status"
            value={draftStatus}
            onChange={(event) => setDraftStatus(event.target.value)}
          >
            <option value="open">Open</option>
            <option value="actioned">Actioned</option>
            <option value="dismissed">Dismissed</option>
          </select>
        </div>
        <button className="btn" type="submit">
          Apply filter
        </button>
      </form>
      <div className="card">
        <Pending
          loading={resource.loading}
          error={resource.error}
          empty={resource.data?.items.length === 0}
        />
        {resource.data !== null && resource.data.items.length > 0 ? (
          <table>
            <thead>
              <tr>
                <th>Report</th>
                <th>Target</th>
                <th>Reason</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {resource.data.items.map((report) => (
                <tr key={report.id}>
                  <td>
                    <Link href={`/reports/${report.id}`} data-testid={`report-${report.id}`}>
                      {report.id.slice(0, 8)}
                    </Link>
                  </td>
                  <td>
                    {report.target_type}: {report.target_id.slice(0, 8)}
                  </td>
                  <td>{report.reason}</td>
                  <td>{report.status}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : null}
      </div>
    </section>
  );
}

const REPORT_ACTIONS: ReportAction[] = [
  'dismiss',
  'remove_content',
  'warn_user',
  'suspend_user',
  'reinstate_user',
  'revoke_sessions',
];

export function ReportDetailScreen({ id }: { id: string }) {
  const token = useToken();
  const resource = useResource(() => adminApi.getReport(token, id), [token, id]);
  const [action, setAction] = useState<ReportAction>('dismiss');
  const [note, setNote] = useState('');
  const [feedback, setFeedback] = useState<string | null>(null);

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFeedback(null);
    try {
      const result = await adminApi.resolveReport(token, id, action, note);
      setFeedback(`Report ${result.status}: ${result.action}.`);
      resource.reload();
    } catch (cause) {
      setFeedback(messageOf(cause));
    }
  }

  return (
    <section>
      <h1>Report detail</h1>
      <Pending loading={resource.loading} error={resource.error} empty={false} />
      {resource.data !== null ? (
        <>
          {resource.data.target_type === 'message' ? (
            <p className="notice notice-strong">
              Evidence was submitted by a user. Nova cannot read private messages.
            </p>
          ) : null}
          <div className="card">
            <p>
              Target: {resource.data.target_type} {resource.data.target_id}
            </p>
            <p>Reason: {resource.data.reason}</p>
            <p>Status: {resource.data.status}</p>
            {resource.data.details !== null ? <p>Details: {resource.data.details}</p> : null}
            {resource.data.target !== null ? (
              <pre>{JSON.stringify(resource.data.target, null, 2)}</pre>
            ) : null}
            {resource.data.evidence !== undefined ? (
              <div>
                <h2>Submitted evidence</h2>
                <p>Excerpt: {resource.data.evidence.excerpt}</p>
              </div>
            ) : null}
          </div>
          <form className="card" onSubmit={(event) => void onSubmit(event)}>
            <div className="field">
              <label htmlFor="resolve-action">Action</label>
              <select
                id="resolve-action"
                value={action}
                onChange={(event) => setAction(event.target.value as ReportAction)}
              >
                {REPORT_ACTIONS.map((item) => (
                  <option key={item} value={item}>
                    {item}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor="resolve-note">Note</label>
              <textarea
                id="resolve-note"
                value={note}
                onChange={(event) => setNote(event.target.value)}
              />
            </div>
            <button className="btn" type="submit">
              Apply action
            </button>
            {feedback !== null ? <p role="status">{feedback}</p> : null}
          </form>
        </>
      ) : null}
    </section>
  );
}

export function SecurityScreen() {
  const token = useToken();
  const [kind, setKind] = useState('');
  const resource = useResource(() => adminApi.securityEvents(token, { kind }), [token, kind]);

  return (
    <section>
      <h1>Security events</h1>
      <form
        className="card"
        onSubmit={(event) => {
          event.preventDefault();
          const value = (new FormData(event.currentTarget).get('kind') as string | null) ?? '';
          setKind(value);
        }}
      >
        <div className="field">
          <label htmlFor="event-kind">Kind</label>
          <select id="event-kind" name="kind" defaultValue={kind}>
            <option value="">All</option>
            <option value="failed_login">Failed login</option>
            <option value="rate_limit_hit">Rate-limit hit</option>
            <option value="device_registration">Device registration</option>
          </select>
        </div>
        <button className="btn" type="submit">
          Apply filter
        </button>
      </form>
      {resource.data !== null ? (
        <div className="grid">
          <div className="metric">
            <span>Failed logins (1h)</span>
            <strong>{resource.data.counters.failed_logins_1h}</strong>
          </div>
          <div className="metric">
            <span>Scoped failed logins (1h)</span>
            <strong>{resource.data.counters.failed_logins_ip_1h}</strong>
          </div>
          <div className="metric">
            <span>Rate-limit hits (1h)</span>
            <strong>{resource.data.counters.rate_limit_hits_1h}</strong>
          </div>
          <div className="metric">
            <span>Device registrations (1h)</span>
            <strong>{resource.data.counters.device_registrations_1h}</strong>
          </div>
        </div>
      ) : null}
      <div className="card">
        <Pending
          loading={resource.loading}
          error={resource.error}
          empty={resource.data?.items.length === 0}
        />
        {resource.data !== null && resource.data.items.length > 0 ? (
          <table>
            <thead>
              <tr>
                <th>Time</th>
                <th>Kind</th>
                <th>IP</th>
                <th>Scope</th>
              </tr>
            </thead>
            <tbody>
              {resource.data.items.map((event) => (
                <tr key={event.id}>
                  <td>{new Date(event.created_at).toLocaleString()}</td>
                  <td>{event.kind}</td>
                  <td>{event.ip ?? '—'}</td>
                  <td>{event.scope}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : null}
      </div>
    </section>
  );
}

export function AuditLogsScreen() {
  const token = useToken();
  const resource = useResource(() => adminApi.auditLogs(token, { limit: 50 }), [token]);
  return (
    <section>
      <h1>Audit logs</h1>
      <p className="notice">Every admin request, including denials, is appended here.</p>
      <div className="card">
        <Pending
          loading={resource.loading}
          error={resource.error}
          empty={resource.data?.items.length === 0}
        />
        {resource.data !== null && resource.data.items.length > 0 ? (
          <table>
            <thead>
              <tr>
                <th>Time</th>
                <th>Admin</th>
                <th>Action</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {resource.data.items.map((item) => (
                <tr key={item.id}>
                  <td>{new Date(item.created_at).toLocaleString()}</td>
                  <td>{item.admin_id.slice(0, 8)}</td>
                  <td>{item.action}</td>
                  <td>{item.metadata.status ?? '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : null}
      </div>
    </section>
  );
}

export function AdminsScreen() {
  const token = useToken();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<AdminRole>('moderator');
  const [feedback, setFeedback] = useState<string | null>(null);

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFeedback(null);
    try {
      const created = await adminApi.createAdmin(token, { email, password, role });
      setFeedback(`Created ${created.email}; TOTP setup is required at first login.`);
      setEmail('');
      setPassword('');
    } catch (cause) {
      setFeedback(messageOf(cause));
    }
  }

  return (
    <section>
      <h1>Admin management</h1>
      <p className="notice">New admins must enroll TOTP at their first login.</p>
      <form className="card" onSubmit={(event) => void onSubmit(event)}>
        <div className="field">
          <label htmlFor="admin-email">Email</label>
          <input
            id="admin-email"
            type="email"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="admin-password">Temporary password</label>
          <input
            id="admin-password"
            type="password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </div>
        <div className="field">
          <label htmlFor="admin-role">Role</label>
          <select
            id="admin-role"
            value={role}
            onChange={(event) => setRole(event.target.value as AdminRole)}
          >
            {ADMIN_ROLES.map((item) => (
              <option key={item} value={item}>
                {item.replace('_', ' ')}
              </option>
            ))}
          </select>
        </div>
        <button className="btn" type="submit">
          Create admin
        </button>
        {feedback !== null ? <p role="status">{feedback}</p> : null}
      </form>
    </section>
  );
}

export function ScreenFrame({ children }: { children: ReactNode }) {
  return <div className="card">{children}</div>;
}
