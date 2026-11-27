import { AppState, type AppStateStatus, type NativeEventSubscription } from 'react-native';
import { create } from 'zustand';
import { applyReceipt } from '@/db/messages';
import { useNotificationCount } from '@/social/notificationStore';
import { useSession } from '@/session/session';
import { SqliteDedupeStore } from '@/ws/dedupe';
import { RealtimeManager, type ConnectionState, type RealtimeHandlers } from '@/ws/manager';
import { emitChatEvent } from './events';
import { receiveEnvelope } from './receive';

interface RealtimeState {
  state: ConnectionState;
}

export const useRealtime = create<RealtimeState>(() => ({ state: 'idle' }));

let manager: RealtimeManager | null = null;
let appStateSubscription: NativeEventSubscription | null = null;

function onAppState(status: AppStateStatus): void {
  if (status === 'background') {
    manager?.pause();
  } else if (status === 'active') {
    manager?.resume();
  }
}

/** Starts (or reuses) the single realtime connection for a provisioned device. */
export function startRealtime(deviceId: string): void {
  if (manager !== null) {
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
    // The frame carries only an id; the badge ticks and the open inbox refetches.
    onNotification: () => useNotificationCount.getState().received(),
    onDeviceAdded: () => emitChatEvent({ kind: 'devices-changed' }),
    onDeviceRevoked: () => emitChatEvent({ kind: 'devices-changed' }),
    onSessionRevoked: () => {
      stopRealtime();
      void useSession.getState().logout();
    },
  };
  manager = new RealtimeManager({ deviceId, dedupe: new SqliteDedupeStore(), handlers });
  if (appStateSubscription === null) {
    appStateSubscription = AppState.addEventListener('change', onAppState);
  }
  useRealtime.setState({ state: 'connecting' });
  manager.start();
}

/** Permanently closes the realtime connection (sign-out, unmount, revocation). */
export function stopRealtime(): void {
  manager?.stop();
  manager = null;
  appStateSubscription?.remove();
  appStateSubscription = null;
  useRealtime.setState({ state: 'closed' });
}
