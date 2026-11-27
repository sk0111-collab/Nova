import type { MessageMeta } from '@nova/api-client';
import { DEV_ENVELOPE_TYPE } from '@nova/crypto';
import { systemBody } from '@/chat/message-body';
import { openNovaDatabase } from './database';

export type MessageState = 'pending' | 'sending' | 'sent' | 'delivered' | 'read' | 'failed';

/** Plaintext bodies live only in local SQLite; the server stores ciphertext only (Section 11.7). */
export interface LocalMessage {
  id: string;
  serverMessageId: string | null;
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  envelopeType: number;
  ciphertext: string | null;
  bodyJson: string;
  sentAt: string;
  state: MessageState;
}

interface MessageRow {
  id: string;
  server_message_id: string | null;
  conversation_id: string;
  sender_user_id: string;
  sender_device_id: string;
  envelope_type: number;
  ciphertext: string | null;
  body_json: string;
  sent_at: string;
  state: MessageState;
}

function toLocal(row: MessageRow): LocalMessage {
  return {
    id: row.id,
    serverMessageId: row.server_message_id,
    conversationId: row.conversation_id,
    senderUserId: row.sender_user_id,
    senderDeviceId: row.sender_device_id,
    envelopeType: row.envelope_type,
    ciphertext: row.ciphertext,
    bodyJson: row.body_json,
    sentAt: row.sent_at,
    state: row.state,
  };
}

/** Receipts can race the send response; buffer until the server id is linked. */
const pendingReceipts = new Map<string, 'delivered' | 'read'>();

function receiptKey(conversationId: string, serverMessageId: string): string {
  return `${conversationId}\u0000${serverMessageId}`;
}

const STATE_RANK: Record<MessageState, number> = {
  pending: 0,
  sending: 0,
  failed: 0,
  sent: 1,
  delivered: 2,
  read: 3,
};

function rank(state: MessageState): number {
  return STATE_RANK[state] ?? 0;
}

async function findRow(id: string): Promise<MessageRow | null> {
  const database = await openNovaDatabase();
  return database.getFirstAsync<MessageRow>('SELECT * FROM messages WHERE id = ?', id);
}

async function putMessage(message: LocalMessage): Promise<void> {
  const database = await openNovaDatabase();
  await database.runAsync(
    `INSERT OR REPLACE INTO messages
       (id, server_message_id, conversation_id, sender_user_id, sender_device_id,
        envelope_type, ciphertext, body_json, sent_at, state)
     VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
    message.id,
    message.serverMessageId,
    message.conversationId,
    message.senderUserId,
    message.senderDeviceId,
    message.envelopeType,
    message.ciphertext,
    message.bodyJson,
    message.sentAt,
    message.state,
  );
}

/** Persists a decrypted incoming message before the manager sends its ack. */
export async function storeIncomingMessage(input: {
  messageId: string;
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  envelopeType: number;
  ciphertext: string;
  bodyJson: string;
  createdAt: string;
}): Promise<void> {
  await putMessage({
    id: input.messageId,
    serverMessageId: input.messageId,
    conversationId: input.conversationId,
    senderUserId: input.senderUserId,
    senderDeviceId: input.senderDeviceId,
    envelopeType: input.envelopeType,
    ciphertext: input.ciphertext,
    bodyJson: input.bodyJson,
    sentAt: input.createdAt,
    state: 'sent',
  });
}

/** Local-only system message with a deterministic id so repeat observations dedupe. */
export async function storeSystemMessage(input: {
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  text: string;
  occurredAt: string;
  eventId?: string;
}): Promise<void> {
  await putMessage({
    id: input.eventId
      ? `system:${input.conversationId}:event:${input.eventId}`
      : `system:${input.conversationId}:${input.senderDeviceId}`,
    serverMessageId: null,
    conversationId: input.conversationId,
    senderUserId: input.senderUserId,
    senderDeviceId: input.senderDeviceId,
    envelopeType: DEV_ENVELOPE_TYPE,
    ciphertext: null,
    bodyJson: systemBody(input.text),
    sentAt: input.occurredAt,
    state: 'sent',
  });
}

/** Creates the optimistic local record for an outgoing message. */
export async function storeOutgoingMessage(input: {
  clientMessageId: string;
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  bodyJson: string;
  sentAt: string;
}): Promise<LocalMessage> {
  const message: LocalMessage = {
    id: input.clientMessageId,
    serverMessageId: null,
    conversationId: input.conversationId,
    senderUserId: input.senderUserId,
    senderDeviceId: input.senderDeviceId,
    envelopeType: DEV_ENVELOPE_TYPE,
    ciphertext: null,
    bodyJson: input.bodyJson,
    sentAt: input.sentAt,
    state: 'sending',
  };
  await putMessage(message);
  return message;
}

/** Ticks only advance; a late delivered frame never downgrades a read message. */
async function advanceState(id: string, next: MessageState): Promise<void> {
  const row = await findRow(id);
  if (row === null || rank(next) <= rank(row.state)) {
    return;
  }
  await putMessage({ ...toLocal(row), state: next });
}

export async function markMessageSent(
  clientMessageId: string,
  serverMessageId: string,
): Promise<void> {
  const row = await findRow(clientMessageId);
  if (row === null) {
    return;
  }
  await putMessage({
    ...toLocal(row),
    serverMessageId,
    state: rank(row.state) <= rank('sending') ? 'sent' : row.state,
  });

  const key = receiptKey(row.conversation_id, serverMessageId);
  const buffered = pendingReceipts.get(key);
  if (buffered !== undefined) {
    pendingReceipts.delete(key);
    await advanceState(clientMessageId, buffered);
  }
}

export async function markMessageFailed(clientMessageId: string): Promise<void> {
  const row = await findRow(clientMessageId);
  if (row !== null) {
    await putMessage({ ...toLocal(row), state: 'failed' });
  }
}

/** Returns a failed message to the optimistic 'sending' state before a retry. */
export async function markMessageSending(clientMessageId: string): Promise<void> {
  const row = await findRow(clientMessageId);
  if (row !== null) {
    await putMessage({ ...toLocal(row), state: 'sending' });
  }
}

export async function findByServerMessageId(serverMessageId: string): Promise<LocalMessage | null> {
  const database = await openNovaDatabase();
  const row = await database.getFirstAsync<MessageRow>(
    'SELECT * FROM messages WHERE server_message_id = ?',
    serverMessageId,
  );
  return row === null ? null : toLocal(row);
}

/** Applies a Section 10.2 receipt frame to the matching local message. */
export async function applyReceipt(
  conversationId: string,
  serverMessageId: string,
  kind: 'delivered' | 'read',
): Promise<void> {
  const record = await findByServerMessageId(serverMessageId);
  const key = receiptKey(conversationId, serverMessageId);
  if (record === null) {
    // The sender has not linked this server id yet; keep the strongest tick so
    // it can be replayed in markMessageSent.
    if (kind === 'read' || !pendingReceipts.has(key)) {
      pendingReceipts.set(key, kind);
    }
    return;
  }
  if (record.conversationId !== conversationId) {
    return;
  }
  pendingReceipts.delete(key);
  await advanceState(record.id, kind === 'read' ? 'read' : 'delivered');
}

/** Rebuilds ticks from the content-free meta endpoint after (re)opening a chat. */
export async function applyMeta(conversationId: string, metas: MessageMeta[]): Promise<void> {
  for (const meta of metas) {
    let record = await findByServerMessageId(meta.id);
    if (record === null) {
      const row = await findRow(meta.id);
      record = row === null ? null : toLocal(row);
    }
    if (record === null || record.conversationId !== conversationId) {
      continue;
    }
    if (meta.read_at !== null) {
      await advanceState(record.id, 'read');
    } else if (meta.delivered_at !== null) {
      await advanceState(record.id, 'delivered');
    }
  }
}

/** Removes all plaintext message bodies from this device (privacy control). */
export async function clearAllMessages(): Promise<void> {
  const database = await openNovaDatabase();
  await database.runAsync('DELETE FROM messages');
}

export async function listMessages(conversationId: string): Promise<LocalMessage[]> {
  const database = await openNovaDatabase();
  const rows = await database.getAllAsync<MessageRow>(
    'SELECT * FROM messages WHERE conversation_id = ? ORDER BY sent_at ASC',
    conversationId,
  );
  return rows.map(toLocal);
}

/** Most recent local message, used for the content-backed chat-list preview. */
export async function latestMessage(conversationId: string): Promise<LocalMessage | null> {
  const database = await openNovaDatabase();
  const row = await database.getFirstAsync<MessageRow>(
    'SELECT * FROM messages WHERE conversation_id = ? ORDER BY sent_at DESC LIMIT 1',
    conversationId,
  );
  return row === null ? null : toLocal(row);
}
