import { openDatabaseAsync, type SQLiteDatabase } from 'expo-sqlite';

export const DATABASE_NAME = 'nova.db';

const SCHEMA = `
CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY NOT NULL,
  conversation_id TEXT NOT NULL,
  sender_user_id TEXT NOT NULL,
  sender_device_id TEXT NOT NULL,
  body_json TEXT NOT NULL,
  sent_at INTEGER NOT NULL,
  state TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages (conversation_id, sent_at);
CREATE TABLE IF NOT EXISTS processed_envelopes (
  envelope_id TEXT PRIMARY KEY NOT NULL,
  processed_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS secure_state (
  key TEXT PRIMARY KEY NOT NULL,
  nonce TEXT NOT NULL,
  ciphertext TEXT NOT NULL
);
`;

let databasePromise: Promise<SQLiteDatabase> | null = null;

/** Opens (once) the local store, creating the Section 12.3 tables on first run. */
export function openNovaDatabase(): Promise<SQLiteDatabase> {
  if (databasePromise === null) {
    databasePromise = openDatabaseAsync(DATABASE_NAME)
      .then(async (database) => {
        await database.execAsync(SCHEMA);
        return database;
      })
      .catch((error: unknown) => {
        databasePromise = null;
        throw error;
      });
  }
  return databasePromise;
}
