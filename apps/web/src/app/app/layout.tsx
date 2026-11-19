'use client';

import { useRouter } from 'next/navigation';
import { useEffect, type ReactNode } from 'react';
import { useDevice } from '@/features/devices/device-store';
import { startRealtime, stopRealtime, useRealtime } from '@/features/realtime/realtime';
import { useSession } from '@/features/auth/session';
import type { ConnectionState } from '@/lib/ws/manager';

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
  const deviceId = useDevice((state) => state.deviceId);
  const ensureDevice = useDevice((state) => state.ensure);
  const retryDevice = useDevice((state) => state.retry);
  const dismissNotice = useDevice((state) => state.dismissNotice);
  const realtimeState = useRealtime((state) => state.state);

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

  useEffect(() => {
    if (sessionStatus === 'authenticated' && deviceStatus === 'ready' && deviceId !== null) {
      startRealtime(deviceId);
    } else {
      stopRealtime();
    }
    return () => stopRealtime();
  }, [sessionStatus, deviceStatus, deviceId]);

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
      <div
        aria-live="polite"
        style={{
          padding: 'var(--space-1) var(--space-4)',
          color: 'var(--muted)',
          fontSize: '0.8rem',
          textAlign: 'right',
        }}
      >
        {realtimeLabel(realtimeState)}
      </div>
      {children}
    </>
  );
}

function realtimeLabel(state: ConnectionState): string {
  switch (state) {
    case 'connected':
      return 'Live';
    case 'reconnecting':
      return 'Reconnecting…';
    case 'closed':
      return 'Offline';
    default:
      return 'Connecting…';
  }
}
