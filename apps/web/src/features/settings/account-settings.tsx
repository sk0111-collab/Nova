'use client';

import {
  ApiError,
  type BlockList,
  type Device,
  type FollowRequestList,
  type Session,
  type User,
} from '@nova/api-client';
import Link from 'next/link';
import { useState } from 'react';
import { api } from '@/lib/api/client';
import { ConfirmDialog } from './confirm-dialog';

type Status = { kind: 'success' | 'error'; text: string } | null;

type ExportBundle = {
  exported_at: string;
  account: User;
  sessions: Session[];
  devices: Device[];
  follow_requests: FollowRequestList;
  blocks: BlockList;
  notes: string[];
};

function messageOf(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

function downloadJson(filename: string, value: unknown): void {
  const blob = new Blob([JSON.stringify(value, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  // Chromium reads the blob asynchronously; revoking immediately can cancel
  // the download. Keep the URL alive long enough for the browser to finish.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

/** Section 12.1/P13-T6 account data export and deletion controls. */
export function AccountSettings() {
  const [busy, setBusy] = useState<string | null>(null);
  const [status, setStatus] = useState<Status>(null);
  const [password, setPassword] = useState('');
  const [confirmOpen, setConfirmOpen] = useState(false);

  async function onExport(): Promise<void> {
    setBusy('export');
    setStatus(null);
    try {
      const [account, sessions, devices, followRequests, blocks] = await Promise.all([
        api.me(),
        api.sessions().then((r) => r.items),
        api.devices().then((r) => r.items),
        api.followRequests(),
        api.blocks(),
      ]);
      const bundle: ExportBundle = {
        exported_at: new Date().toISOString(),
        account,
        sessions,
        devices,
        follow_requests: followRequests,
        blocks,
        notes: [
          'This export contains account data available through the current Nova web session.',
          'It includes profile/settings, active sessions, devices, follow requests, and blocks.',
          'E2EE message content is not decrypted or exported by the server; local message history remains on your devices.',
          'For a full operator-assisted export, contact the Nova deployment operator.',
        ],
      };
      const safeDate = bundle.exported_at.slice(0, 10);
      downloadJson(`nova-account-export-${safeDate}.json`, bundle);
      setStatus({ kind: 'success', text: 'Account data export downloaded as JSON.' });
    } catch (err) {
      setStatus({ kind: 'error', text: messageOf(err, 'Could not export account data.') });
    } finally {
      setBusy(null);
    }
  }

  async function onDelete(): Promise<void> {
    if (password.trim().length === 0) {
      setStatus({ kind: 'error', text: 'Enter your password to confirm account deletion.' });
      return;
    }
    setBusy('delete');
    setStatus(null);
    try {
      await api.deleteMe(password);
      setConfirmOpen(false);
      setPassword('');
      // Full navigation clears the memory-only access token and avoids the
      // authenticated layout redirecting an anonymous client back to /login
      // without the deletion confirmation query string.
      window.location.assign('/login?deleted=1');
    } catch (err) {
      setStatus({ kind: 'error', text: messageOf(err, 'Account deletion failed.') });
    } finally {
      setBusy(null);
    }
  }

  return (
    <main className="settings-page">
      <h1>Account and data</h1>
      <p className="settings-lede">
        Export the account data available to this session, or permanently schedule your account for
        deletion.
      </p>

      {status !== null ? (
        <p className={status.kind === 'error' ? 'form-error' : 'settings-status'} role="status">
          {status.text}
        </p>
      ) : null}

      <section className="card settings-card" aria-labelledby="export-heading">
        <h2 id="export-heading">Export your data</h2>
        <p className="settings-hint">
          Downloads a JSON file with your profile, settings, sessions, devices, follow requests, and
          blocks. E2EE message plaintext is not included.
        </p>
        <button
          className="btn"
          type="button"
          data-testid="account-export"
          disabled={busy !== null}
          onClick={() => void onExport()}
        >
          {busy === 'export' ? 'Preparing export…' : 'Download data export'}
        </button>
      </section>

      <section className="card settings-card danger-card" aria-labelledby="delete-heading">
        <h2 id="delete-heading">Delete account</h2>
        <p className="settings-hint">
          This soft-deletes your account, revokes sessions/devices, and schedules data for hard
          deletion after 30 days. This action cannot be undone from the app.
        </p>
        <div className="field">
          <label htmlFor="delete-password">Confirm with password</label>
          <input
            id="delete-password"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            placeholder="Enter your password"
          />
        </div>
        <button
          className="btn btn-danger"
          type="button"
          disabled={busy !== null}
          onClick={() => setConfirmOpen(true)}
        >
          Delete my account
        </button>
        <p className="settings-hint">
          See <Link href="/privacy">Privacy Policy</Link> and{' '}
          <Link href="/terms">Terms of Service</Link>.
        </p>
      </section>

      {confirmOpen ? (
        <ConfirmDialog
          title="Delete your account?"
          description="Your account will be disabled now, all sessions/devices will be revoked, and your data will be scheduled for hard deletion after 30 days."
          confirmLabel="Yes, delete account"
          busy={busy === 'delete'}
          onConfirm={() => void onDelete()}
          onCancel={() => setConfirmOpen(false)}
        />
      ) : null}
    </main>
  );
}
