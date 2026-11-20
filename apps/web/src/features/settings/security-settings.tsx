'use client';

import { ApiError, type TotpSetup } from '@nova/api-client';
import { QRCodeSVG } from 'qrcode.react';
import { useState, type FormEvent } from 'react';
import { z } from 'zod';
import { api } from '@/lib/api/client';
import { ConfirmDialog } from './confirm-dialog';
import { createPasskey, webAuthnAvailable } from './webauthn';

const passwordSchema = z
  .object({
    currentPassword: z.string().min(1, 'Enter your current password.'),
    newPassword: z.string().min(12, 'Use at least 12 characters.'),
    confirmPassword: z.string(),
  })
  .refine((values) => values.newPassword === values.confirmPassword, {
    message: 'Passwords do not match.',
    path: ['confirmPassword'],
  });

const codeSchema = z
  .string()
  .trim()
  .regex(/^[0-9]{6}$|^[A-Za-z0-9]{16}$/, 'Enter a 6-digit code or a recovery code.');

type Status = { kind: 'success' | 'error'; text: string } | null;

function messageOf(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

function fieldErrors(error: z.ZodError): Record<string, string> {
  const result: Record<string, string> = {};
  for (const issue of error.issues) {
    const key = String(issue.path[0] ?? 'form');
    if (result[key] === undefined) {
      result[key] = issue.message;
    }
  }
  return result;
}

/** Section 12.1 security settings: password, TOTP, recovery codes, passkeys. */
export function SecuritySettings() {
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [passwordErrors, setPasswordErrors] = useState<Record<string, string>>({});

  const [totpSetup, setTotpSetup] = useState<TotpSetup | null>(null);
  const [totpCode, setTotpCode] = useState('');
  const [totpError, setTotpError] = useState<string | null>(null);
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);

  const [disablePassword, setDisablePassword] = useState('');
  const [disableCode, setDisableCode] = useState('');
  const [disableOpen, setDisableOpen] = useState(false);

  const [passkeyName, setPasskeyName] = useState('This browser');
  const [busy, setBusy] = useState<string | null>(null);
  const [status, setStatus] = useState<Status>(null);

  async function run(key: string, action: () => Promise<void>, success: string): Promise<void> {
    setBusy(key);
    setStatus(null);
    try {
      await action();
      setStatus({ kind: 'success', text: success });
    } catch (err) {
      setStatus({
        kind: 'error',
        text: messageOf(err, 'The request could not be completed.'),
      });
    } finally {
      setBusy(null);
    }
  }

  async function onChangePassword(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    const parsed = passwordSchema.safeParse({
      currentPassword,
      newPassword,
      confirmPassword,
    });
    if (!parsed.success) {
      setPasswordErrors(fieldErrors(parsed.error));
      return;
    }
    setPasswordErrors({});
    await run(
      'password',
      async () => {
        await api.passwordChange(parsed.data.currentPassword, parsed.data.newPassword);
        setCurrentPassword('');
        setNewPassword('');
        setConfirmPassword('');
      },
      'Password changed. Other sessions were signed out.',
    );
  }

  async function onStartTotp(): Promise<void> {
    await run(
      'totp-setup',
      async () => setTotpSetup(await api.mfaTotpSetup()),
      'Scan the QR code or enter the secret, then confirm a 6-digit code.',
    );
  }

  async function onConfirmTotp(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    const parsed = codeSchema.safeParse(totpCode);
    if (!parsed.success) {
      setTotpError(parsed.error.issues[0]?.message ?? 'Enter a valid code.');
      return;
    }
    setTotpError(null);
    await run(
      'totp-confirm',
      async () => {
        const result = await api.mfaTotpConfirm(parsed.data);
        setRecoveryCodes(result.recovery_codes);
        setTotpSetup(null);
        setTotpCode('');
      },
      'TOTP enabled. Save your recovery codes now.',
    );
  }

  async function onDisableTotp(): Promise<void> {
    const parsed = codeSchema.safeParse(disableCode);
    if (!parsed.success) {
      setTotpError(parsed.error.issues[0]?.message ?? 'Enter a valid code.');
      return;
    }
    if (disablePassword.length === 0) {
      setTotpError('Enter your password.');
      return;
    }
    setTotpError(null);
    await run(
      'totp-disable',
      async () => {
        await api.mfaTotpDisable(disablePassword, parsed.data);
        setDisableOpen(false);
        setDisablePassword('');
        setDisableCode('');
        setRecoveryCodes(null);
      },
      'TOTP disabled.',
    );
  }

  async function onAddPasskey(event: FormEvent<HTMLFormElement>): Promise<void> {
    event.preventDefault();
    if (!webAuthnAvailable()) {
      setStatus({ kind: 'error', text: 'Passkeys are not available in this browser.' });
      return;
    }
    const name = passkeyName.trim() || 'Passkey';
    await run(
      'passkey',
      async () => {
        const options = await api.passkeyRegisterBegin();
        const credential = await createPasskey(options);
        await api.passkeyRegisterFinish({ name, credential });
      },
      'Passkey added.',
    );
  }

  return (
    <main className="settings-page">
      <h1>Security settings</h1>
      <p className="settings-lede">
        Manage the credentials and second factors used to sign in to Nova.
      </p>

      {status !== null ? (
        <p className={status.kind === 'error' ? 'form-error' : 'settings-status'} role="status">
          {status.text}
        </p>
      ) : null}

      <section className="card settings-card" aria-labelledby="password-heading">
        <h2 id="password-heading">Change password</h2>
        <p className="settings-hint">Changing your password signs out your other sessions.</p>
        <form onSubmit={(event) => void onChangePassword(event)} noValidate>
          <div className="field">
            <label htmlFor="current-password">Current password</label>
            <input
              id="current-password"
              type="password"
              autoComplete="current-password"
              value={currentPassword}
              onChange={(event) => setCurrentPassword(event.target.value)}
              aria-invalid={Boolean(passwordErrors.currentPassword)}
            />
            {passwordErrors.currentPassword ? (
              <span className="form-error">{passwordErrors.currentPassword}</span>
            ) : null}
          </div>
          <div className="field">
            <label htmlFor="new-password">New password</label>
            <input
              id="new-password"
              type="password"
              autoComplete="new-password"
              value={newPassword}
              onChange={(event) => setNewPassword(event.target.value)}
              aria-invalid={Boolean(passwordErrors.newPassword)}
            />
            {passwordErrors.newPassword ? (
              <span className="form-error">{passwordErrors.newPassword}</span>
            ) : null}
          </div>
          <div className="field">
            <label htmlFor="confirm-password">Confirm new password</label>
            <input
              id="confirm-password"
              type="password"
              autoComplete="new-password"
              value={confirmPassword}
              onChange={(event) => setConfirmPassword(event.target.value)}
              aria-invalid={Boolean(passwordErrors.confirmPassword)}
            />
            {passwordErrors.confirmPassword ? (
              <span className="form-error">{passwordErrors.confirmPassword}</span>
            ) : null}
          </div>
          <button className="btn" type="submit" disabled={busy !== null}>
            {busy === 'password' ? 'Changing…' : 'Change password'}
          </button>
        </form>
      </section>

      <section className="card settings-card" aria-labelledby="totp-heading">
        <h2 id="totp-heading">Authenticator app (TOTP)</h2>
        <p className="settings-hint">
          Enabling TOTP adds a code step to password sign-in. Recovery codes are shown once.
        </p>
        {totpSetup === null ? (
          <button className="btn btn-secondary" type="button" onClick={() => void onStartTotp()}>
            {busy === 'totp-setup' ? 'Preparing…' : 'Start TOTP setup'}
          </button>
        ) : (
          <div className="totp-setup">
            <QRCodeSVG
              value={totpSetup.otpauth_uri}
              size={160}
              level="M"
              marginSize={2}
              title="Authenticator QR code"
              aria-label="Authenticator QR code"
            />
            <div className="field">
              <label htmlFor="totp-secret">Secret (shown once)</label>
              <code id="totp-secret" data-testid="totp-secret" className="settings-code">
                {totpSetup.secret}
              </code>
            </div>
            <form onSubmit={(event) => void onConfirmTotp(event)} noValidate>
              <div className="field">
                <label htmlFor="totp-code">6-digit code</label>
                <input
                  id="totp-code"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  value={totpCode}
                  onChange={(event) => setTotpCode(event.target.value)}
                  aria-invalid={Boolean(totpError)}
                />
                {totpError !== null ? <span className="form-error">{totpError}</span> : null}
              </div>
              <button className="btn" type="submit" disabled={busy !== null}>
                {busy === 'totp-confirm' ? 'Confirming…' : 'Confirm TOTP'}
              </button>
            </form>
          </div>
        )}

        {recoveryCodes !== null ? (
          <div className="recovery-codes" role="status">
            <h3>Recovery codes</h3>
            <p>Store these somewhere safe. Each code works once.</p>
            <ul>
              {recoveryCodes.map((code) => (
                <li key={code}>
                  <code data-testid="recovery-code">{code}</code>
                </li>
              ))}
            </ul>
          </div>
        ) : null}

        <form
          className="totp-disable"
          onSubmit={(event) => {
            event.preventDefault();
            setDisableOpen(true);
          }}
        >
          <h3>Disable TOTP</h3>
          <div className="field">
            <label htmlFor="disable-password">Password</label>
            <input
              id="disable-password"
              type="password"
              autoComplete="current-password"
              value={disablePassword}
              onChange={(event) => setDisablePassword(event.target.value)}
            />
          </div>
          <div className="field">
            <label htmlFor="disable-code">TOTP code</label>
            <input
              id="disable-code"
              inputMode="numeric"
              autoComplete="one-time-code"
              value={disableCode}
              onChange={(event) => setDisableCode(event.target.value)}
            />
          </div>
          <button className="btn btn-secondary" type="submit" disabled={busy !== null}>
            Disable TOTP
          </button>
        </form>
      </section>

      <section className="card settings-card" aria-labelledby="passkey-heading">
        <h2 id="passkey-heading">Passkeys</h2>
        <p className="settings-hint">
          Register a device passkey for passwordless sign-in. Your authenticator keeps the private
          key.
        </p>
        <form onSubmit={(event) => void onAddPasskey(event)} noValidate>
          <div className="field">
            <label htmlFor="passkey-name">Passkey name</label>
            <input
              id="passkey-name"
              value={passkeyName}
              maxLength={100}
              onChange={(event) => setPasskeyName(event.target.value)}
            />
          </div>
          <button className="btn" type="submit" disabled={busy !== null}>
            {busy === 'passkey' ? 'Adding…' : 'Add passkey'}
          </button>
        </form>
      </section>

      {disableOpen ? (
        <ConfirmDialog
          title="Disable TOTP?"
          description="Your account will no longer ask for an authenticator code at sign-in."
          confirmLabel="Yes, disable TOTP"
          busy={busy === 'totp-disable'}
          onConfirm={() => void onDisableTotp()}
          onCancel={() => setDisableOpen(false)}
        />
      ) : null}
    </main>
  );
}
