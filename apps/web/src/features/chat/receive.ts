import { utf8Decode } from '@nova/crypto';
import { useSession } from '@/features/auth/session';
import { observeContactDevices } from '@/features/devices/identity';
import { api } from '@/lib/api/client';
import { base64ToBytes } from '@/lib/crypto/encoding';
import { storeIncomingMessage } from '@/lib/db/messages';
import type { EnvelopeFrame } from '@/lib/ws/frames';
import { aadFor, getCrypto, toEngineBundle } from './crypto';
import { emitChatEvent, getActiveConversation } from './events';
import { decryptFailureBody, parseBody, textBody } from './message-body';

export interface ReceiveDependencies {
  getCrypto: typeof getCrypto;
  bundles: typeof api.bundles;
  conversation: typeof api.conversation;
  store: typeof storeIncomingMessage;
  observeDevices: typeof observeContactDevices;
  markRead: (conversationId: string, messageId: string) => Promise<void>;
  activeConversation: () => string | null;
  currentUserId: () => string | null;
  emit: typeof emitChatEvent;
}

const defaultDependencies: ReceiveDependencies = {
  getCrypto,
  bundles: (userId) => api.bundles(userId),
  conversation: (id) => api.conversation(id),
  store: storeIncomingMessage,
  observeDevices: observeContactDevices,
  markRead: (conversationId, messageId) => api.markRead(conversationId, messageId),
  activeConversation: getActiveConversation,
  currentUserId: () => useSession.getState().user?.id ?? null,
  emit: emitChatEvent,
};

/**
 * Section 11.7 receive path: ensure a session with the sender, decrypt with the
 * sender/recipient AAD, persist the plaintext locally (never on the server),
 * then notify views. A missing session or corrupt ciphertext becomes a
 * placeholder so the message is acked once instead of retried forever.
 */
export async function receiveEnvelope(
  frame: EnvelopeFrame,
  localDeviceId: string,
  deps: ReceiveDependencies = defaultDependencies,
): Promise<void> {
  let bodyJson: string;
  try {
    const { engine } = await deps.getCrypto();
    if (!(await engine.hasSession(frame.sender_device_id))) {
      // The first message from a device arrives before this browser has any
      // session for it; fetch the sender's public bundle to derive the same
      // static-ECDH key the sender used (Section 11.3/11.7).
      const response = await deps.bundles(frame.sender_user_id);
      const senderDevice = response.devices.find(
        (device) => device.device_id === frame.sender_device_id,
      );
      if (senderDevice === undefined) {
        throw new Error(`No bundle for sender device ${frame.sender_device_id}`);
      }
      await engine.establishSession(toEngineBundle(senderDevice));

      // The bundle is also the first place a contact's new device becomes
      // visible. Pin it (TOFU) and warn locally when it is an extra device.
      try {
        const currentUserId = deps.currentUserId();
        if (currentUserId !== null && currentUserId !== frame.sender_user_id) {
          const conversation = await deps.conversation(frame.conversation_id);
          const member = conversation.members.find((m) => m.user_id === frame.sender_user_id);
          await deps.observeDevices({
            userId: frame.sender_user_id,
            currentUserId,
            displayName: member?.display_name || member?.username || 'Your contact',
            devices: response.devices,
            conversationId: frame.conversation_id,
            occurredAt: frame.created_at,
          });
        }
      } catch {
        // A failed identity check must never block message delivery or the ack.
      }
    }
    const plaintext = await engine.decrypt(
      frame.sender_device_id,
      {
        envelopeType: frame.envelope_type,
        ciphertext: base64ToBytes(frame.ciphertext),
      },
      aadFor(frame.sender_device_id, localDeviceId),
    );
    const decoded = utf8Decode(plaintext);
    // P7 sends the full Section 11.5 JSON payload inside the E2EE envelope.
    // Older P5 messages were raw text, so only wrap those when parsing fails.
    bodyJson = parseBody(decoded) !== null ? decoded : textBody(decoded);
  } catch {
    bodyJson = decryptFailureBody();
  }

  await deps.store({
    messageId: frame.message_id,
    conversationId: frame.conversation_id,
    senderUserId: frame.sender_user_id,
    senderDeviceId: frame.sender_device_id,
    envelopeType: frame.envelope_type,
    ciphertext: frame.ciphertext,
    bodyJson,
    createdAt: frame.created_at,
  });
  deps.emit({ kind: 'message', conversationId: frame.conversation_id });

  // Reading the conversation advances the sender's ticks. Failures are
  // non-fatal: the local message is already persisted before the ack.
  if (deps.activeConversation() === frame.conversation_id) {
    try {
      await deps.markRead(frame.conversation_id, frame.message_id);
    } catch {
      // A transient receipt failure must not block delivery/ack.
    }
  }
}
