'use client';

import Link from 'next/link';
import { useSearchParams } from 'next/navigation';
import { useEffect, useRef, useState } from 'react';
import { api } from '@/lib/api/client';
import { AuthCard } from './auth-ui';

type State = 'verifying' | 'success' | 'error';

export function VerifyEmailForm() {
  const searchParams = useSearchParams();
  const token = searchParams.get('token') ?? '';
  const [state, setState] = useState<State>('verifying');
  const [message, setMessage] = useState('');
  // Shared across Strict Mode's double effect invocation so the single-use
  // verification token is consumed exactly once and both runs see the result.
  const request = useRef<Promise<void> | null>(null);

  useEffect(() => {
    if (!token) {
      setState('error');
      setMessage('This verification link is missing its token.');
      return;
    }
    if (!request.current) {
      request.current = api.verifyEmail(token);
    }
    request.current
      .then(() => setState('success'))
      .catch((err: unknown) => {
        setState('error');
        setMessage(err instanceof Error ? err.message : 'This link is invalid or has expired.');
      });
  }, [token]);

  return (
    <AuthCard title="Verify your email" subtitle="Confirming your address…">
      {state === 'verifying' ? <p role="status">Please wait…</p> : null}
      {state === 'success' ? (
        <>
          <p role="status" style={{ color: 'var(--success)' }}>
            Your email is verified. You can now sign in.
          </p>
          <Link className="btn" href="/login">
            Sign in
          </Link>
        </>
      ) : null}
      {state === 'error' ? (
        <>
          <p className="form-error" role="alert">
            {message}
          </p>
          <Link href="/register">Request a new link</Link>
        </>
      ) : null}
    </AuthCard>
  );
}
