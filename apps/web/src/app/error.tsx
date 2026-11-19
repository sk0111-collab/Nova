'use client';

import { useEffect } from 'react';

export default function GlobalError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error('Unhandled UI error', error);
  }, [error]);

  return (
    <main className="app-shell" style={{ alignItems: 'center', justifyContent: 'center' }}>
      <section className="card" role="alert">
        <h1>Something went wrong</h1>
        <p style={{ color: 'var(--muted)' }}>{error.message || 'An unexpected error occurred.'}</p>
        <button className="btn" onClick={reset}>
          Try again
        </button>
      </section>
    </main>
  );
}
