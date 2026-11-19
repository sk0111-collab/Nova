'use client';

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useEffect, useState, type ReactNode } from 'react';
import { useSession } from '@/features/auth/session';

export function Providers({ children }: { children: ReactNode }) {
  const [queryClient] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: { retry: 1, staleTime: 10_000, refetchOnWindowFocus: false },
          mutations: { retry: 0 },
        },
      }),
  );
  const bootstrap = useSession((state) => state.bootstrap);

  useEffect(() => {
    // Used by E2E tests to avoid interacting before React has hydrated.
    document.body.dataset.hydrated = 'true';
    void bootstrap();
  }, [bootstrap]);

  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}
