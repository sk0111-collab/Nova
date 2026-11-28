'use client';

import { useEffect, type ReactNode } from 'react';
import { AdminSessionProvider } from '@/features/auth/admin-session';

export function Providers({ children }: { children: ReactNode }) {
  useEffect(() => {
    document.body.dataset.hydrated = 'true';
  }, []);
  return <AdminSessionProvider>{children}</AdminSessionProvider>;
}
