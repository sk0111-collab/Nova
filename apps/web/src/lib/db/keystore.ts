import type { SecureKeyStore } from '@nova/crypto';
import { openDB, type DBSchema, type IDBPDatabase } from 'idb';

export const NOVA_DB_NAME = 'nova';
export const NOVA_DB_VERSION = 2;
export const KEYS_STORE = 'keys';
export const PROCESSED_ENVELOPES_STORE = 'processed_envelopes';

export interface ProcessedEnvelopeRecord {
  envelopeId: string;
  messageId: string;
  processedAt: number;
}

interface NovaDbSchema extends DBSchema {
  keys: { key: string; value: Uint8Array };
  processed_envelopes: {
    key: string;
    value: ProcessedEnvelopeRecord;
    indexes: { byMessage: string; byProcessedAt: number };
  };
}

let database: Promise<IDBPDatabase<NovaDbSchema>> | null = null;

/** Opens the shared IndexedDB database, creating missing stores on upgrade. */
export function getNovaDb(): Promise<IDBPDatabase<NovaDbSchema>> {
  if (database === null) {
    database = openDB<NovaDbSchema>(NOVA_DB_NAME, NOVA_DB_VERSION, {
      upgrade(db, oldVersion) {
        if (oldVersion < 1 && !db.objectStoreNames.contains(KEYS_STORE)) {
          db.createObjectStore(KEYS_STORE);
        }
        if (oldVersion < 2 && !db.objectStoreNames.contains(PROCESSED_ENVELOPES_STORE)) {
          const store = db.createObjectStore(PROCESSED_ENVELOPES_STORE, { keyPath: 'envelopeId' });
          store.createIndex('byMessage', 'messageId');
          store.createIndex('byProcessedAt', 'processedAt');
        }
      },
    });
  }
  return database;
}

/**
 * Persistent key material for the web E2EE engine. Private keys never leave
 * this browser; only public key material is uploaded to the server (Section 12.2).
 */
export class IndexedDbSecureKeyStore implements SecureKeyStore {
  async get(key: string): Promise<Uint8Array | null> {
    const value = await (await getNovaDb()).get(KEYS_STORE, key);
    return value === undefined ? null : new Uint8Array(value);
  }

  async put(key: string, value: Uint8Array): Promise<void> {
    await (await getNovaDb()).put(KEYS_STORE, new Uint8Array(value), key);
  }

  async delete(key: string): Promise<void> {
    await (await getNovaDb()).delete(KEYS_STORE, key);
  }

  async readText(key: string): Promise<string | null> {
    const value = await this.get(key);
    return value === null ? null : new TextDecoder().decode(value);
  }

  async writeText(key: string, value: string): Promise<void> {
    await this.put(key, new TextEncoder().encode(value));
  }
}
