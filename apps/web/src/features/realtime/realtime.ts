import { create } from 'zustand';
import { useSession } from '@/features/auth/session';
import { persistIncomingEnvelope } from '@/lib/db/messages';
import { IndexedDbDedupeStore } from '@/lib/ws/dedupe';
import { RealtimeManager, type ConnectionState, type RealtimeHandlers } from '@/lib/ws/manager';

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
    onEnvelope: (frame) =>
      persistIncomingEnvelope({
        messageId: frame.message_id,
        conversationId: frame.conversation_id,
        senderUserId: frame.sender_user_id,
        senderDeviceId: frame.sender_device_id,
        envelopeType: frame.envelope_type,
        ciphertext: frame.ciphertext,
        createdAt: frame.created_at,
      }),
    onStateChange: (state) => useRealtime.setState({ state }),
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
