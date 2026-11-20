'use client';

import { ApiError, type Device, type Session } from '@nova/api-client';
import { useCallback, useEffect, useState } from 'react';
import { emitChatEvent, subscribeChatEvents } from '@/features/chat/events';
import { api } from '@/lib/api/client';
import { ConfirmDialog } from './confirm-dialog';

type LoadState = 'loading' | 'ready' | 'error';
type RevokeTarget = { kind: 'device'; item: Device } | { kind: 'session'; item: Session };

function messageOf(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

/** Section 12.1 device and session management screens. */
export function DeviceSettings() {
  const [devices, setDevices] = useState<Device[]>([]);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [state, setState] = useState<LoadState>('loading');
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [target, setTarget] = useState<RevokeTarget | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const [deviceList, sessionList] = await Promise.all([api.devices(), api.sessions()]);
      // GET /devices returns revoked rows too; the settings list only shows
      // devices that still have access, matching the API's active-device limit.
      setDevices(deviceList.items.filter((device) => device.status === 'active'));
      setSessions(sessionList.items);
      setError(null);
      setState('ready');
    } catch (err) {
      setError(messageOf(err, 'Unable to load devices and sessions.'));
      setState('error');
    }
  }, []);

  useEffect(() => {
    void load();
    return subscribeChatEvents((event) => {
      if (event.kind === 'devices-changed') {
        void load();
      }
    });
  }, [load]);

  async function revoke(): Promise<void> {
    if (target === null) {
      return;
    }
    const pending = target;
    setBusy(true);
    setStatus(null);
    try {
      if (pending.kind === 'device') {
        await api.revokeDevice(pending.item.id);
        emitChatEvent({ kind: 'devices-changed' });
      } else {
        await api.revokeSession(pending.item.id);
      }
      setTarget(null);
      setStatus(pending.kind === 'device' ? 'Device revoked.' : 'Session revoked.');
      await load();
    } catch (err) {
      setStatus(messageOf(err, 'The revoke request failed.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="settings-page">
      <h1>Devices and sessions</h1>
      <p className="settings-lede">
        Review where you are signed in and remove access you no longer recognize.
      </p>

      {status !== null ? (
        <p className="settings-status" role="status">
          {status}
        </p>
      ) : null}

      {state === 'loading' ? <p role="status">Loading devices and sessions…</p> : null}
      {state === 'error' ? (
        <div role="alert">
          <p>{error}</p>
          <button className="btn btn-secondary" type="button" onClick={() => void load()}>
            Try again
          </button>
        </div>
      ) : null}

      {state === 'ready' ? (
        <>
          <section className="card settings-card" aria-labelledby="devices-heading">
            <h2 id="devices-heading">Devices</h2>
            {devices.length === 0 ? (
              <p>No active devices.</p>
            ) : (
              <ul className="settings-list">
                {devices.map((device) => (
                  <li className="settings-row" data-testid="device-item" key={device.id}>
                    <div className="settings-row-main">
                      <strong>{device.name}</strong>
                      {device.current ? <span className="settings-badge">This device</span> : null}
                      <code data-testid="device-id">{device.id}</code>
                      <p>
                        {device.platform} · added {formatDate(device.created_at)}
                        {device.last_seen_at === null
                          ? ''
                          : ` · last seen ${formatDate(device.last_seen_at)}`}
                      </p>
                    </div>
                    {device.current ? null : (
                      <button
                        className="btn btn-secondary"
                        type="button"
                        disabled={busy}
                        onClick={() => setTarget({ kind: 'device', item: device })}
                      >
                        Revoke device
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section className="card settings-card" aria-labelledby="sessions-heading">
            <h2 id="sessions-heading">Sessions</h2>
            {sessions.length === 0 ? (
              <p>No active sessions.</p>
            ) : (
              <ul className="settings-list">
                {sessions.map((session) => (
                  <li className="settings-row" data-testid="session-item" key={session.id}>
                    <div className="settings-row-main">
                      <strong>{session.client || 'Unknown client'}</strong>
                      {session.current ? (
                        <span className="settings-badge">Current session</span>
                      ) : null}
                      <code data-testid="session-id">{session.id}</code>
                      <p>
                        {session.user_agent || 'Unknown browser'} ·{' '}
                        {session.ip_masked || 'IP hidden'} · last used{' '}
                        {formatDate(session.last_used_at)}
                      </p>
                    </div>
                    {session.current ? null : (
                      <button
                        className="btn btn-secondary"
                        type="button"
                        disabled={busy}
                        onClick={() => setTarget({ kind: 'session', item: session })}
                      >
                        Revoke session
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </section>
        </>
      ) : null}

      {target !== null ? (
        <ConfirmDialog
          title={target.kind === 'device' ? 'Revoke device?' : 'Revoke session?'}
          description={
            target.kind === 'device'
              ? `${target.item.name} will be signed out immediately and its encrypted mailbox will be cleared.`
              : 'That session will be signed out immediately. This device stays signed in.'
          }
          confirmLabel={target.kind === 'device' ? 'Revoke device' : 'Revoke session'}
          busy={busy}
          onConfirm={() => void revoke()}
          onCancel={() => setTarget(null)}
        />
      ) : null}
    </main>
  );
}

function formatDate(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}
