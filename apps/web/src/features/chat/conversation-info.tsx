'use client';

import Link from 'next/link';
import { useCallback, useEffect, useState } from 'react';
import type { BundlesResponse, Conversation } from '@nova/api-client';
import { useSession } from '@/features/auth/session';
import { useDevice } from '@/features/devices/device-store';
import {
  getKnownDevice,
  isDeviceVerified,
  listKnownDevices,
  markDeviceVerified,
  observeContactDevices,
} from '@/features/devices/identity';
import { safetyNumberForBase64 } from '@/features/devices/safety';
import { SafetyNumberCard } from '@/features/devices/safety-number-card';
import { api } from '@/lib/api/client';
import { emitChatEvent, subscribeChatEvents } from './events';
import { GroupManagement } from './group-management';

interface DeviceRow {
  deviceId: string;
  label: string;
  number: string | null;
  verified: boolean;
}

/** Section 11.8 screen plus the P9 group management panel. */
export function ConversationInfo({ conversationId }: { conversationId: string }) {
  const user = useSession((state) => state.user);
  const localDeviceId = useDevice((state) => state.deviceId);
  const [conversation, setConversation] = useState<Conversation | null>(null);
  const [title, setTitle] = useState('Conversation info');
  const [members, setMembers] = useState<string[]>([]);
  const [rows, setRows] = useState<DeviceRow[]>([]);
  const [loadState, setLoadState] = useState<'loading' | 'ready' | 'error'>('loading');
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoadState('loading');
    setError(null);
    try {
      const loaded: Conversation = await api.conversation(conversationId);
      const others = loaded.members.filter((member) => member.user_id !== user?.id);
      const deviceRows: DeviceRow[] = [];

      if (loaded.type === 'group') {
        // Never burn one-time prekeys just to render an info screen. Groups use
        // identities already pinned from messages (Section 11.8 TOFU).
        for (const member of others) {
          const known = await listKnownDevices(member.user_id);
          deviceRows.push(...(await buildRowsFromKnown(known, localDeviceId)));
        }
      } else {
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
        for (const response of responses) {
          deviceRows.push(...(await buildRows(response, localDeviceId)));
        }
      }

      setConversation(loaded);
      setTitle(loaded.name ?? 'Conversation info');
      setMembers(others.map((member) => member.display_name || member.username).filter(Boolean));
      setRows(deviceRows);
      setLoadState('ready');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to load conversation info.');
      setLoadState('error');
    }
  }, [conversationId, localDeviceId, user?.id]);

  useEffect(() => {
    void load();
    return subscribeChatEvents((event) => {
      if (
        event.kind === 'devices-changed' ||
        event.kind === 'identity-change' ||
        (event.kind === 'group-changed' && event.conversationId === conversationId)
      ) {
        void load();
      }
    });
  }, [conversationId, load]);

  const verify = async (deviceId: string): Promise<void> => {
    await markDeviceVerified(deviceId);
    setRows((current) =>
      current.map((row) => (row.deviceId === deviceId ? { ...row, verified: true } : row)),
    );
    emitChatEvent({ kind: 'devices-changed' });
  };

  function onGroupChanged(updated: Conversation): void {
    setConversation(updated);
    setTitle(updated.name ?? 'Conversation info');
    setMembers(
      updated.members
        .filter((member) => member.user_id !== user?.id)
        .map((member) => member.display_name || member.username)
        .filter(Boolean),
    );
  }

  return (
    <main className="app-shell">
      <header className="chat-topbar">
        <Link href={`/app/chats/${conversationId}`} className="back-link" aria-label="Back to chat">
          ‹
        </Link>
        <strong>{conversation?.type === 'group' ? 'Group info' : 'Safety numbers'}</strong>
      </header>
      <section className="info-page">
        <h1>{title}</h1>
        {members.length > 0 ? <p className="info-members">Members: {members.join(', ')}</p> : null}

        {loadState === 'loading' ? (
          <p role="status">Loading conversation info…</p>
        ) : loadState === 'error' ? (
          <p role="alert">{error}</p>
        ) : (
          <>
            {conversation?.type === 'group' && user?.id !== undefined ? (
              <GroupManagement
                conversation={conversation}
                currentUserId={user.id}
                onChanged={onGroupChanged}
              />
            ) : null}

            <section className="group-panel" aria-label="Safety numbers">
              <h2>Safety numbers</h2>
              {rows.length === 0 ? (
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
          </>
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

async function buildRowsFromKnown(
  known: Awaited<ReturnType<typeof listKnownDevices>>,
  localDeviceId: string | null,
): Promise<DeviceRow[]> {
  const rows: DeviceRow[] = [];
  for (const device of known) {
    const number = await safetyNumberForBase64(device.identityKey);
    rows.push({
      deviceId: device.deviceId,
      label:
        device.deviceId === localDeviceId ? 'This device' : `Device ${device.deviceId.slice(0, 8)}`,
      number,
      verified: await isDeviceVerified(device.deviceId),
    });
  }
  return rows;
}
