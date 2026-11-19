'use client';

import { useRouter } from 'next/navigation';
import { useEffect, type ReactNode } from 'react';
import { useDevice } from '@/features/devices/device-store';
import { useSession } from '@/features/auth/session';

function Loading({ label }: { label: string }) {
  return (
    <main className="app-shell" style={{ alignItems: 'center', justifyContent: 'center' }}>
      <p role="status">{label}</p>
    </main>
  );
}

export default function AppLayout({ children }: { children: ReactNode }) {
  const sessionStatus = useSession((state) => state.status);
  const router = useRouter();
  const deviceStatus = useDevice((state) => state.status);
  const deviceError = useDevice((state) => state.error);
  const notice = useDevice((state) => state.notice);
  const ensureDevice = useDevice((state) => state.ensure);
  const retryDevice = useDevice((state) => state.retry);
  const dismissNotice = useDevice((state) => state.dismissNotice);

  useEffect(() => {
    if (sessionStatus === 'anonymous') {
      router.replace('/login');
    }
  }, [sessionStatus, router]);

  useEffect(() => {
    if (sessionStatus === 'authenticated') {
      void ensureDevice();
    }
  }, [sessionStatus, ensureDevice]);

  if (sessionStatus !== 'authenticated') {
    return <Loading label="Loading…" />;
  }
  if (deviceStatus === 'idle' || deviceStatus === 'registering') {
    return <Loading label="Preparing this device…" />;
  }
  if (deviceStatus === 'error') {
    return (
      <main className="app-shell" style={{ alignItems: 'center', justifyContent: 'center' }}>
        <div style={{ textAlign: 'center' }}>
          <p role="alert">Could not prepare this device. {deviceError}</p>
          <button className="btn" type="button" onClick={() => void retryDevice()}>
            Try again
          </button>
        </div>
      </main>
    );
  }

  return (
    <>
      {notice !== null ? (
        <div
          role="status"
          style={{
            padding: 'var(--space-3)',
            borderBottom: '1px solid var(--line)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 'var(--space-3)',
          }}
        >
          <span>{notice}</span>
          <button className="btn btn-secondary" type="button" onClick={dismissNotice}>
            Dismiss
          </button>
        </div>
      ) : null}
      {children}
    </>
  );
}
