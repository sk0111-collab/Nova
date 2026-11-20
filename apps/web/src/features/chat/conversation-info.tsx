'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState } from 'react';
import type { BundlesResponse, Conversation } from '@nova/api-client';
import { useSession } from '@/features/auth/session';
import { useDevice } from '@/features/devices/device-store';
import {
  getKnownDevice,
  isDeviceVerified,
  markDeviceVerified,
  observeContactDevices,
} from '@/features/devices/identity';
import { safetyNumberForBase64 } from '@/features/devices/safety';
import { SafetyNumberCard } from '@/features/devices/safety-number-card';
import { api } from '@/lib/api/client';
import { emitChatEvent, subscribeChatEvents } from './events';

interface DeviceRow {
  deviceId: string;
  label: string;
  number: string | null;
  verified: boolean;
}

/** Section 11.8 screen: every remote device with its number, QR, and pin flag. */
export function ConversationInfo({ conversationId }: { conversationId: string }) {
  const user = useSession((state) => state.user);
  const localDeviceId = useDevice((state) => state.deviceId);
  const [title, setTitle] = useState('Conversation info');
  const [members, setMembers] = useState<string[]>([]);
  const [rows, setRows] = useState<DeviceRow[]>([]);
  const [loadState, setLoadState] = useState<'loading' | 'ready' | 'error'>('loading');
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadState('loading');
    setError(null);
    try {
      const conversation: Conversation = await api.conversation(conversationId);
      const others = conversation.members.filter((member) => member.user_id !== user?.id);
      const responses = await Promise.all(others.map((member) => api.bundles(member.user_id)));

      for (const response of responses) {
        const member = others.find((item) => item.user_id === response.user_id);
        await observeContactDevices({
          userId: response.user_id,
          currentUserId: user?.id ?? '',
          displayName: member?.display_name || member?.username || 'Your contact',
          devices: response.devices,
          conversationId,
        });
      }

      const deviceRows: DeviceRow[] = [];
      for (const response of responses) {
        deviceRows.push(...(await buildRows(response, localDeviceId)));
      }
      setTitle(conversation.name ?? 'Conversation info');
      setMembers(others.map((member) => member.display_name || member.username).filter(Boolean));
      setRows(deviceRows);
      setLoadState('ready');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to load safety numbers.');
      setLoadState('error');
    }
  }, [conversationId, localDeviceId, user?.id]);

  useEffect(() => {
    void load();
    return subscribeChatEvents((event) => {
      if (event.kind === 'devices-changed' || event.kind === 'identity-change') {
        void load();
      }
    });
  }, [load]);

  const verify = async (deviceId: string): Promise<void> => {
    await markDeviceVerified(deviceId);
    setRows((current) =>
      current.map((row) => (row.deviceId === deviceId ? { ...row, verified: true } : row)),
    );
    emitChatEvent({ kind: 'devices-changed' });
  };

  return (
    <main className="app-shell">
      <header className="chat-topbar">
        <Link href={`/app/chats/${conversationId}`} className="back-link" aria-label="Back to chat">
          ‹
        </Link>
        <strong>Safety numbers</strong>
      </header>
      <section className="info-page">
        <h1>{title}</h1>
        {members.length > 0 ? <p className="info-members">Members: {members.join(', ')}</p> : null}

        {loadState === 'loading' ? (
          <p role="status">Loading safety numbers…</p>
        ) : loadState === 'error' ? (
          <p role="alert">{error}</p>
        ) : rows.length === 0 ? (
          <p>No remote devices are available yet.</p>
        ) : (
          <div className="info-devices">
            {rows.map((row, index) => (
              <article className="info-device" key={row.deviceId}>
                <h2>{row.label || `Device ${index + 1}`}</h2>
                <p className="info-device-id">ID: {row.deviceId}</p>
                {row.number === null ? (
                  <p role="status">Safety number unavailable on this device.</p>
                ) : (
                  <SafetyNumberCard
                    number={row.number}
                    verified={row.verified}
                    onVerify={row.verified ? undefined : () => void verify(row.deviceId)}
                    title={`Safety number for ${row.label || `device ${index + 1}`}`}
                  />
                )}
              </article>
            ))}
          </div>
        )}
      </section>
    </main>
  );
}

async function buildRows(
  response: BundlesResponse,
  localDeviceId: string | null,
): Promise<DeviceRow[]> {
  const rows: DeviceRow[] = [];
  for (const device of response.devices) {
    // The pinned key wins: if it ever changes, the displayed number must stay
    // the one this browser verified on first sight (Section 11.8 TOFU).
    const pinned = await getKnownDevice(device.device_id);
    const number = await safetyNumberForBase64(pinned?.identityKey ?? device.identity_key);
    rows.push({
      deviceId: device.device_id,
      label:
        device.device_id === localDeviceId
          ? 'This device'
          : `Device ${device.device_id.slice(0, 8)}`,
      number,
      verified: await isDeviceVerified(device.device_id),
    });
  }
  return rows;
}
