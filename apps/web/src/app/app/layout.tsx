'use client';

import { useRouter } from 'next/navigation';
import { useEffect, type ReactNode } from 'react';
import { useSession } from '@/features/auth/session';

export default function AppLayout({ children }: { children: ReactNode }) {
  const status = useSession((state) => state.status);
  const router = useRouter();

  useEffect(() => {
    if (status === 'anonymous') {
      router.replace('/login');
    }
  }, [status, router]);

  if (status !== 'authenticated') {
    return (
      <main className="app-shell" style={{ alignItems: 'center', justifyContent: 'center' }}>
        <p role="status">Loading…</p>
      </main>
    );
  }

  return <>{children}</>;
}
