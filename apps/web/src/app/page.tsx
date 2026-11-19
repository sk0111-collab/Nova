import Link from 'next/link';

export default function LandingPage() {
  return (
    <main
      className="app-shell"
      style={{ alignItems: 'center', justifyContent: 'center', gap: 'var(--space-6)' }}
    >
      <section className="card" style={{ maxWidth: 520, textAlign: 'center' }}>
        <h1 style={{ marginTop: 0 }}>Nova</h1>
        <p style={{ color: 'var(--muted)' }}>
          Private conversations with end-to-end encryption. Your messages are encrypted on your
          device before they are sent, and Nova cannot read them.
        </p>
        <div style={{ display: 'flex', gap: 'var(--space-3)', justifyContent: 'center' }}>
          <Link className="btn" href="/login">
            Log in
          </Link>
          <Link className="btn btn-secondary" href="/register">
            Create account
          </Link>
        </div>
      </section>
    </main>
  );
}
