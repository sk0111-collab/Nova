import { create } from 'zustand';
import { useSession } from '@/features/auth/session';
import { applyReceipt } from '@/lib/db/messages';
import { IndexedDbDedupeStore } from '@/lib/ws/dedupe';
import { RealtimeManager, type ConnectionState, type RealtimeHandlers } from '@/lib/ws/manager';
import { emitChatEvent } from '@/features/chat/events';
import { receiveEnvelope } from '@/features/chat/receive';
import { forgetRevokedDevice } from '@/features/devices/identity';
import { useNotificationCount } from '@/features/social/notification-count';

interface RealtimeState {
  state: ConnectionState;
}

export const useRealtime = create<RealtimeState>(() => ({ state: 'idle' }));

let manager: RealtimeManager | null = null;

/** Starts (or reuses) the single realtime connection for a provisioned device. */
export function startRealtime(deviceId: string): void {
  if (manager !== null && manager.getState() !== 'closed') {
    return;
  }
  const handlers: RealtimeHandlers = {
    onEnvelope: (frame) => receiveEnvelope(frame, deviceId),
    onReceipt: (frame) => {
      void applyReceipt(frame.conversation_id, frame.message_id, frame.kind).then(() => {
        emitChatEvent({
          kind: 'receipt',
          conversationId: frame.conversation_id,
          messageId: frame.message_id,
        });
      });
    },
    onStateChange: (state) => useRealtime.setState({ state }),
    // Section 10.2 carries only the notification id. The open inbox refetches
    // the authoritative unread count; the badge ticks immediately.
    onNotification: () => useNotificationCount.getState().received(),
    // Section 10.2 device frames refresh the local TOFU/safety view. The
    // system message for a contact's new device is produced when their bundle
    // is observed on send/receive, not here (these frames are self-directed).
    onDeviceAdded: () => emitChatEvent({ kind: 'devices-changed' }),
    onDeviceRevoked: (frame) => {
      void forgetRevokedDevice(frame.device_id)
        .catch(() => undefined)
        .finally(() => emitChatEvent({ kind: 'devices-changed' }));
    },
    onSessionRevoked: () => {
      stopRealtime();
      void useSession.getState().logout();
    },
  };
  manager = new RealtimeManager({
    deviceId,
    dedupe: new IndexedDbDedupeStore(),
    handlers,
  });
  useRealtime.setState({ state: 'connecting' });
  manager.start();
}

/** Permanently closes the realtime connection (sign-out, unmount, revocation). */
export function stopRealtime(): void {
  manager?.stop();
  manager = null;
  useRealtime.setState({ state: 'closed' });
}
