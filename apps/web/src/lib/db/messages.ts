import { openDB, type DBSchema, type IDBPDatabase } from 'idb';

export const MESSAGES_DB_NAME = 'nova-messages';
export const MESSAGES_DB_VERSION = 1;
export const MESSAGES_STORE = 'messages';

export type MessageState = 'pending' | 'sent' | 'delivered' | 'read' | 'failed';

/**
 * Local message record. `body_json` is the only source of message content and
 * is filled after decryption; `ciphertext` is retained until then so an
 * envelope can be persisted before its ack is sent (Sections 11.7 and 12.2).
 */
export interface LocalMessage {
  id: string;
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
    indexes: { byConversationSentAt: [string, string] };
  };
}

let database: Promise<IDBPDatabase<NovaMessagesSchema>> | null = null;

export function getMessagesDb(): Promise<IDBPDatabase<NovaMessagesSchema>> {
  if (database === null) {
    database = openDB<NovaMessagesSchema>(MESSAGES_DB_NAME, MESSAGES_DB_VERSION, {
      upgrade(db) {
        if (!db.objectStoreNames.contains(MESSAGES_STORE)) {
          const store = db.createObjectStore(MESSAGES_STORE, { keyPath: 'id' });
          store.createIndex('byConversationSentAt', ['conversationId', 'sentAt']);
        }
      },
    });
  }
  return database;
}

/** Stores a received envelope locally before the caller acks it. */
export async function persistIncomingEnvelope(input: {
  messageId: string;
  conversationId: string;
  senderUserId: string;
  senderDeviceId: string;
  envelopeType: number;
  ciphertext: string;
  createdAt: string;
}): Promise<void> {
  const db = await getMessagesDb();
  const existing = await db.get(MESSAGES_STORE, input.messageId);
  if (existing !== undefined) {
    return;
  }
  const record: LocalMessage = {
    id: input.messageId,
    conversationId: input.conversationId,
    senderUserId: input.senderUserId,
    senderDeviceId: input.senderDeviceId,
    envelopeType: input.envelopeType,
    ciphertext: input.ciphertext,
    bodyJson: null,
    sentAt: input.createdAt,
    state: 'pending',
  };
  await db.put(MESSAGES_STORE, record);
}
