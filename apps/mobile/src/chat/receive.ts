import type { BundlesResponse } from '@nova/api-client';
import { utf8Decode } from '@nova/crypto';
import { mobileSessionApi } from '@/api/client';
import { base64ToBytes } from '@/crypto/encoding';
import { storeIncomingMessage } from '@/db/messages';
import type { EnvelopeFrame } from '@/ws/frames';
import { aadFor, getCrypto, toEngineBundle } from './crypto';
import { emitChatEvent, getActiveConversation } from './events';
import { decryptFailureBody, parseBody, textBody } from './message-body';

export interface ReceiveDependencies {
  getCrypto: typeof getCrypto;
  bundles: (userId: string) => Promise<BundlesResponse>;
  store: typeof storeIncomingMessage;
  markRead: (conversationId: string, messageId: string) => Promise<void>;
  activeConversation: () => string | null;
  emit: typeof emitChatEvent;
}

const defaultDependencies: ReceiveDependencies = {
  getCrypto,
  bundles: (userId) => mobileSessionApi.api.bundles(userId),
  store: storeIncomingMessage,
  markRead: (conversationId, messageId) => mobileSessionApi.api.markRead(conversationId, messageId),
  activeConversation: getActiveConversation,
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
      // The first message from a device arrives before this install has a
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
