'use client';

import { isLoginSuccess } from '@nova/api-client';
import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useEffect, useState, type FormEvent } from 'react';
import { api } from '@/lib/api/client';
import { getPasskey, webAuthnAvailable } from '@/features/settings/webauthn';
import { AuthCard, FieldError } from './auth-ui';
import { loginSchema, mfaSchema } from './schemas';
import { useSession } from './session';

export function LoginForm() {
  const router = useRouter();
  const { login, completeLogin, mfaVerify, error, mfaTicket, clearError } = useSession();
  const [identifier, setIdentifier] = useState('');
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [passkeyBusy, setPasskeyBusy] = useState(false);
  const [passkeyError, setPasskeyError] = useState<string | null>(null);
  const [deleted, setDeleted] = useState(false);

  useEffect(() => {
    setDeleted(new URLSearchParams(window.location.search).get('deleted') === '1');
  }, []);

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    clearError();
    const parsed = loginSchema.safeParse({ identifier, password });
    if (!parsed.success) {
      setFieldErrors(fieldErrorsFrom(parsed.error));
      return;
    }
    setFieldErrors({});
    setBusy(true);
    try {
      const result = await login(parsed.data.identifier, parsed.data.password);
      if (isLoginSuccess(result)) {
        router.push('/app/chats');
      }
    } catch {
      // Error is surfaced by the session store.
    } finally {
      setBusy(false);
    }
  }

  async function onMfaSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    clearError();
    const parsed = mfaSchema.safeParse({ code });
    if (!parsed.success) {
      setFieldErrors(fieldErrorsFrom(parsed.error));
      return;
    }
    setFieldErrors({});
    setBusy(true);
    const ok = await mfaVerify(parsed.data.code);
    setBusy(false);
    if (ok) {
      router.push('/app/chats');
    }
  }

  async function onPasskeyLogin(): Promise<void> {
    setPasskeyError(null);
    if (!webAuthnAvailable()) {
      setPasskeyError('Passkeys are not available in this browser.');
      return;
    }
    setPasskeyBusy(true);
    try {
      const { options, session_ref: sessionRef } = await api.passkeyLoginBegin();
      const assertion = await getPasskey(options);
      const result = await api.passkeyLoginFinish(sessionRef, assertion);
      completeLogin(result);
      router.push('/app/chats');
    } catch (err) {
      setPasskeyError(err instanceof Error ? err.message : 'Passkey sign-in failed.');
    } finally {
      setPasskeyBusy(false);
    }
  }

  if (mfaTicket) {
    return (
      <AuthCard
        title="Two-factor authentication"
        subtitle="Enter a code from your authenticator app."
      >
        <form onSubmit={onMfaSubmit} noValidate>
          <div className="field">
            <label htmlFor="mfa-code">Verification code</label>
            <input
              id="mfa-code"
              name="code"
              inputMode="text"
              autoComplete="one-time-code"
              value={code}
              onChange={(event) => setCode(event.target.value)}
              aria-invalid={Boolean(fieldErrors.code)}
              aria-describedby="mfa-code-error"
            />
            <FieldError id="mfa-code-error" message={fieldErrors.code} />
          </div>
          {error ? (
            <p className="form-error" role="alert">
              {error}
            </p>
          ) : null}
          <button className="btn" type="submit" disabled={busy}>
            {busy ? 'Verifying…' : 'Verify'}
          </button>
        </form>
      </AuthCard>
    );
  }

  return (
    <AuthCard
      title="Welcome back"
      subtitle="Sign in to your encrypted conversations."
      footer={
        <>
          <div>
            New to Nova? <Link href="/register">Create an account</Link>
          </div>
          <div style={{ marginTop: 'var(--space-2)', fontSize: 13 }}>
            <Link href="/privacy">Privacy</Link> · <Link href="/terms">Terms</Link>
          </div>
        </>
      }
    >
      {deleted ? (
        <p className="settings-status" role="status">
          Your account deletion request was accepted.
        </p>
      ) : null}
      <form onSubmit={onSubmit} noValidate>
        <div className="field">
          <label htmlFor="identifier">Email or username</label>
          <input
            id="identifier"
            name="identifier"
            autoComplete="username"
            value={identifier}
            onChange={(event) => setIdentifier(event.target.value)}
            aria-invalid={Boolean(fieldErrors.identifier)}
            aria-describedby="identifier-error"
          />
          <FieldError id="identifier-error" message={fieldErrors.identifier} />
        </div>
        <div className="field">
          <label htmlFor="password">Password</label>
          <input
            id="password"
            name="password"
            type="password"
            autoComplete="current-password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            aria-invalid={Boolean(fieldErrors.password)}
            aria-describedby="password-error"
          />
          <FieldError id="password-error" message={fieldErrors.password} />
        </div>
        {error ? (
          <p className="form-error" role="alert">
            {error}
          </p>
        ) : null}
        <button className="btn" type="submit" disabled={busy} style={{ width: '100%' }}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
      </form>
      <div className="passkey-login">
        <button
          className="btn btn-secondary"
          type="button"
          style={{ width: '100%' }}
          disabled={busy || passkeyBusy}
          onClick={() => void onPasskeyLogin()}
        >
          {passkeyBusy ? 'Waiting for passkey…' : 'Use a passkey'}
        </button>
        {passkeyError !== null ? (
          <p className="form-error" role="alert">
            {passkeyError}
          </p>
        ) : null}
      </div>
      <p style={{ marginBottom: 0 }}>
        <Link href="/forgot-password">Forgot your password?</Link>
      </p>
      <DevHint />
    </AuthCard>
  );
}

/** Development-only helper that fills credentials from the seeded local user. */
function DevHint() {
  if (process.env.NODE_ENV === 'production') {
    return null;
  }
  return (
    <p style={{ color: 'var(--muted)', fontSize: 12, marginBottom: 0 }}>
      Tip: pass <code>?identifier=…&amp;password=…</code> to prefill this form for local testing.
    </p>
  );
}

function fieldErrorsFrom(error: {
  issues: { path: PropertyKey[]; message: string }[];
}): Record<string, string> {
  const result: Record<string, string> = {};
  for (const issue of error.issues) {
    const key = String(issue.path[0] ?? 'form');
    if (!result[key]) {
      result[key] = issue.message;
    }
  }
  return result;
}
