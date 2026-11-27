import type { MessageMeta } from '@nova/api-client';
import { DEV_ENVELOPE_TYPE } from '@nova/crypto';
import { openDB, type DBSchema, type IDBPDatabase } from 'idb';
import { systemBody } from '@/features/chat/message-body';

export const MESSAGES_DB_NAME = 'nova-messages';
export const MESSAGES_DB_VERSION = 2;
export const MESSAGES_STORE = 'messages';

export type MessageState = 'pending' | 'sending' | 'sent' | 'delivered' | 'read' | 'failed';

/**
 * Local message record. `body_json` is the only source of message content and
 * lives exclusively in IndexedDB; the server stores ciphertext only (Section
 * 11.7 / 12.2). Outgoing messages use `id = client_message_id` until the server
 * confirms them, then `server_message_id` links them to meta/receipt frames.
 */
export interface LocalMessage {
  id: string;
  serverMessageId: string | null;
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  envelopeType: number;
  ciphertext: string | null;
  bodyJson: string | null;
  sentAt: string;
  state: MessageState;
}

interface NovaMessagesSchema extends DBSchema {
  messages: {
    key: string;
    value: LocalMessage;
    indexes: {
      byConversationSentAt: [string, string];
      byServerMessageId: string;
    };
  };
}

let database: Promise<IDBPDatabase<NovaMessagesSchema>> | null = null;

/**
 * Receipt frames can arrive before `sendMessage` returns and links the client
 * id to the server id. Buffer them until `markMessageSent` performs that link.
 * The map is mirrored in localStorage because Next dev/builds can load this
 * module more than once; an in-only map would be lost across instances.
 */
const PENDING_RECEIPTS_KEY = 'nova:pending-receipts';
const memoryReceipts = new Map<string, 'delivered' | 'read'>();

function receiptKey(conversationId: string, serverMessageId: string): string {
  return `${conversationId}\u0000${serverMessageId}`;
}

function loadPendingReceipts(): Map<string, 'delivered' | 'read'> {
  const result = new Map(memoryReceipts);
  if (typeof localStorage === 'undefined') {
    return result;
  }
  try {
    const raw = localStorage.getItem(PENDING_RECEIPTS_KEY);
    if (raw !== null) {
      const entries = JSON.parse(raw) as [string, 'delivered' | 'read'][];
      for (const [key, kind] of entries) {
        if (kind === 'delivered' || kind === 'read') {
          result.set(key, kind);
        }
      }
    }
  } catch {
    // Storage may be disabled; the in-memory copy still works.
  }
  return result;
}

function savePendingReceipts(receipts: Map<string, 'delivered' | 'read'>): void {
  memoryReceipts.clear();
  for (const [key, kind] of receipts) {
    memoryReceipts.set(key, kind);
  }
  if (typeof localStorage === 'undefined') {
    return;
  }
  try {
    localStorage.setItem(PENDING_RECEIPTS_KEY, JSON.stringify([...receipts]));
  } catch {
    // Storage may be disabled; the in-memory copy still works.
  }
}

export function getMessagesDb(): Promise<IDBPDatabase<NovaMessagesSchema>> {
  if (database === null) {
    database = openDB<NovaMessagesSchema>(MESSAGES_DB_NAME, MESSAGES_DB_VERSION, {
      async upgrade(db, oldVersion, _newVersion, tx) {
        if (oldVersion < 1 || !db.objectStoreNames.contains(MESSAGES_STORE)) {
          const store = db.createObjectStore(MESSAGES_STORE, { keyPath: 'id' });
          store.createIndex('byConversationSentAt', ['conversationId', 'sentAt']);
        }
        if (oldVersion < 2) {
          const store = tx.objectStore(MESSAGES_STORE);
          // Records written before v2 used the message id as the server id and
          // 'pending' for decrypted incoming messages.
          let cursor = await store.openCursor();
          while (cursor !== null) {
            const value = cursor.value as LocalMessage;
            await cursor.update({
              ...value,
              serverMessageId: value.serverMessageId ?? value.id,
              state: value.state === 'pending' ? 'sent' : value.state,
            });
            cursor = await cursor.continue();
          }
          if (!store.indexNames.contains('byServerMessageId')) {
            store.createIndex('byServerMessageId', 'serverMessageId');
          }
        }
      },
    });
  }
  return database;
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
  const db = await getMessagesDb();
  const record: LocalMessage = {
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
  };
  await db.put(MESSAGES_STORE, record);
}

/**
 * Inserts a local-only system message (new device, identity change). It has no
 * server counterpart, so a deterministic id keeps repeat observations from
 * duplicating it (Section 11.8). The same device can be observed from several
 * paths (receive with a server timestamp, send/info with a local one) and those
 * observations can race, so the id must not include `occurredAt` — otherwise
 * each path writes a separate row for the same event. `occurredAt` is kept on
 * the record for display/sorting only.
 */
export async function storeSystemMessage(input: {
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  text: string;
  occurredAt: string;
  eventId?: string;
}): Promise<void> {
  const db = await getMessagesDb();
  const record: LocalMessage = {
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
  };
  await db.put(MESSAGES_STORE, record);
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
  const record: LocalMessage = {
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
  const db = await getMessagesDb();
  await db.put(MESSAGES_STORE, record);
  return record;
}

/** Advances an outgoing message to `sent` once the API returns its server id. */
export async function markMessageSent(
  clientMessageId: string,
  serverMessageId: string,
): Promise<void> {
  const db = await getMessagesDb();
  const record = await db.get(MESSAGES_STORE, clientMessageId);
  if (record === undefined) {
    return;
  }
  await db.put(MESSAGES_STORE, {
    ...record,
    serverMessageId,
    state: rank(record.state) <= rank('sending') ? 'sent' : record.state,
  });

  const key = receiptKey(record.conversationId, serverMessageId);
  const receipts = loadPendingReceipts();
  const buffered = receipts.get(key);
  if (buffered !== undefined) {
    receipts.delete(key);
    savePendingReceipts(receipts);
    await advanceState(clientMessageId, buffered);
  }
}

export async function markMessageFailed(clientMessageId: string): Promise<void> {
  const db = await getMessagesDb();
  const record = await db.get(MESSAGES_STORE, clientMessageId);
  if (record !== undefined) {
    await db.put(MESSAGES_STORE, { ...record, state: 'failed' });
  }
}

/** Returns a failed message to the optimistic 'sending' state before a retry. */
export async function markMessageSending(clientMessageId: string): Promise<void> {
  const db = await getMessagesDb();
  const record = await db.get(MESSAGES_STORE, clientMessageId);
  if (record !== undefined) {
    await db.put(MESSAGES_STORE, { ...record, state: 'sending' });
  }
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

/** Ticks only advance; a late delivered frame never downgrades a read message. */
async function advanceState(id: string, next: MessageState): Promise<void> {
  const db = await getMessagesDb();
  const record = await db.get(MESSAGES_STORE, id);
  if (record === undefined || rank(next) <= rank(record.state)) {
    return;
  }
  await db.put(MESSAGES_STORE, { ...record, state: next });
}

export async function findByServerMessageId(serverMessageId: string): Promise<LocalMessage | null> {
  const db = await getMessagesDb();
  const record = await db.getFromIndex(MESSAGES_STORE, 'byServerMessageId', serverMessageId);
  return record ?? null;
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
    const receipts = loadPendingReceipts();
    if (kind === 'read' || !receipts.has(key)) {
      receipts.set(key, kind);
      savePendingReceipts(receipts);
    }
    return;
  }
  if (record.conversationId !== conversationId) {
    return;
  }
  const receipts = loadPendingReceipts();
  if (receipts.delete(key)) {
    savePendingReceipts(receipts);
  }
  await advanceState(record.id, kind === 'read' ? 'read' : 'delivered');
}

/** Rebuilds ticks from the content-free meta endpoint after (re)opening a chat. */
export async function applyMeta(conversationId: string, metas: MessageMeta[]): Promise<void> {
  for (const meta of metas) {
    let record = await findByServerMessageId(meta.id);
    // Outgoing messages that were confirmed in a previous session are already
    // keyed by their server id.
    if (record === null) {
      const db = await getMessagesDb();
      const byId = await db.get(MESSAGES_STORE, meta.id);
      record = byId ?? null;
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

export async function listMessages(conversationId: string): Promise<LocalMessage[]> {
  const db = await getMessagesDb();
  return db.getAllFromIndex(
    MESSAGES_STORE,
    'byConversationSentAt',
    IDBKeyRange.bound([conversationId, ''], [conversationId, '\uffff']),
  );
}

/** Most recent local message, used for the content-backed chat-list preview. */
export async function latestMessage(conversationId: string): Promise<LocalMessage | null> {
  const messages = await listMessages(conversationId);
  return messages.length > 0 ? (messages[messages.length - 1] ?? null) : null;
}
