'use client';

import { useRouter } from 'next/navigation';
import { useSession } from '@/features/auth/session';

export default function ChatsPage() {
  const router = useRouter();
  const user = useSession((state) => state.user);
  const logout = useSession((state) => state.logout);

  async function onSignOut() {
    await logout();
    router.replace('/login');
  }

  return (
    <main className="app-shell" style={{ padding: 'var(--space-4)' }}>
      <header
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          borderBottom: '1px solid var(--line)',
          paddingBottom: 'var(--space-4)',
        }}
      >
        <strong>Nova</strong>
        <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-3)' }}>
          <span style={{ color: 'var(--muted)' }}>{user?.display_name ?? user?.username}</span>
          <button className="btn btn-secondary" onClick={onSignOut}>
            Sign out
          </button>
        </div>
      </header>
      <section style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
        <div style={{ textAlign: 'center', color: 'var(--muted)' }}>
          <h2>No conversations yet</h2>
          <p>Your encrypted chats will appear here.</p>
        </div>
      </section>
    </main>
  );
}
