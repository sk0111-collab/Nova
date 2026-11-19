'use client';

import Link from 'next/link';
import type { ReactNode } from 'react';

export function AuthCard({
  title,
  subtitle,
  children,
  footer,
}: {
  title: string;
  subtitle?: string;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <main
      className="app-shell"
      style={{ alignItems: 'center', justifyContent: 'center', padding: 'var(--space-4)' }}
    >
      <section
        className="card"
        style={{ width: '100%', maxWidth: 440 }}
        aria-labelledby="auth-title"
      >
        <Link href="/" style={{ textDecoration: 'none', fontWeight: 700, fontSize: 20 }}>
          Nova
        </Link>
        <h1 id="auth-title" style={{ marginBottom: 'var(--space-1)' }}>
          {title}
        </h1>
        {subtitle ? <p style={{ color: 'var(--muted)', marginTop: 0 }}>{subtitle}</p> : null}
        {children}
        {footer ? (
          <div style={{ marginTop: 'var(--space-4)', color: 'var(--muted)' }}>{footer}</div>
        ) : null}
      </section>
    </main>
  );
}

export function FieldError({ id, message }: { id: string; message?: string | undefined }) {
  if (!message) {
    return null;
  }
  return (
    <span id={id} role="alert" style={{ color: 'var(--danger)', fontSize: 13 }}>
      {message}
    </span>
  );
}
