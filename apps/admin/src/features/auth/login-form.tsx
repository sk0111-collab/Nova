'use client';

import { useRouter } from 'next/navigation';
import { useEffect, useState, type FormEvent } from 'react';
import { AuditBanner } from '@/components/shell';
import { landingHref } from '@/lib/roles';
import { useAdminSession } from './admin-session';

export function LoginForm() {
  const router = useRouter();
  const { session, pending, error, signIn, complete, clearError } = useAdminSession();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');

  useEffect(() => {
    if (session !== null) {
      router.replace(landingHref(session.role));
    }
  }, [session, router]);

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    clearError();
    await signIn(email, password);
  }

  async function onCodeSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    clearError();
    await complete(code);
  }

  return (
    <main className="auth-page">
      <AuditBanner />
      <div className="auth-card">
        <h1>Nova Admin</h1>
        {pending === null ? (
          <>
            <p className="muted">Administrators sign in with TOTP. No user session is shared.</p>
            <form onSubmit={(event) => void onSubmit(event)} noValidate>
              <div className="field">
                <label htmlFor="admin-email">Email</label>
                <input
                  id="admin-email"
                  type="email"
                  autoComplete="username"
                  value={email}
                  onChange={(event) => setEmail(event.target.value)}
                />
              </div>
              <div className="field">
                <label htmlFor="admin-password">Password</label>
                <input
                  id="admin-password"
                  type="password"
                  autoComplete="current-password"
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                />
              </div>
              {error !== null ? (
                <p className="form-error" role="alert">
                  {error}
                </p>
              ) : null}
              <button className="btn" type="submit" style={{ width: '100%' }}>
                Sign in
              </button>
            </form>
          </>
        ) : (
          <>
            <h2>
              {pending.kind === 'setup'
                ? 'Set up two-factor authentication'
                : 'Two-factor authentication'}
            </h2>
            <p className="muted">Enter a six-digit code from your authenticator app.</p>
            {pending.kind === 'setup' ? (
              <div className="notice">
                <p>Add this secret to your authenticator app before confirming.</p>
                <code data-testid="totp-secret">{pending.secret}</code>
                <p className="muted">otpauth URI: {pending.otpauthUri}</p>
              </div>
            ) : null}
            <form data-testid="totp-form" onSubmit={(event) => void onCodeSubmit(event)} noValidate>
              <div className="field">
                <label htmlFor="admin-totp-code">Verification code</label>
                <input
                  id="admin-totp-code"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  value={code}
                  onChange={(event) => setCode(event.target.value)}
                />
              </div>
              {error !== null ? (
                <p className="form-error" role="alert">
                  {error}
                </p>
              ) : null}
              <button className="btn" type="submit">
                {pending.kind === 'setup' ? 'Confirm TOTP' : 'Verify'}
              </button>
            </form>
          </>
        )}
      </div>
    </main>
  );
}
