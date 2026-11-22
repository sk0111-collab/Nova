import { gcm } from '@noble/ciphers/aes.js';
import { bytesToHex, hexToBytes, utf8, utf8Decode } from '@nova/crypto';
import { getRandomBytes } from 'expo-crypto';
import { secureKeyStore } from '@/crypto/keystore';
import { openNovaDatabase } from './database';

const STATE_KEY_ID = 'nova:sqlite_state_key';
const NONCE_BYTES = 12;

async function stateKey(): Promise<Uint8Array> {
  const existing = await secureKeyStore.get(STATE_KEY_ID);
  if (existing !== null) {
    return existing;
  }
  const key = getRandomBytes(32);
  await secureKeyStore.put(STATE_KEY_ID, key);
  return key;
}

/**
 * Stores larger session state as AES-GCM ciphertext. The key never leaves the
 * device keystore; SQLite only ever holds the nonce and ciphertext.
 */
export async function writeSecureState(key: string, value: string): Promise<void> {
  const database = await openNovaDatabase();
  const cipherKey = await stateKey();
  const nonce = getRandomBytes(NONCE_BYTES);
  const ciphertext = gcm(cipherKey, nonce).encrypt(utf8(value));

  await database.runAsync(
    `INSERT INTO secure_state (key, nonce, ciphertext) VALUES (?, ?, ?)
     ON CONFLICT(key) DO UPDATE SET nonce = excluded.nonce, ciphertext = excluded.ciphertext`,
    key,
    bytesToHex(nonce),
    bytesToHex(ciphertext),
  );
}

export async function readSecureState(key: string): Promise<string | null> {
  const database = await openNovaDatabase();
  const row = await database.getFirstAsync<{ nonce: string; ciphertext: string }>(
    'SELECT nonce, ciphertext FROM secure_state WHERE key = ?',
    key,
  );
  if (row === null) {
    return null;
  }
  const cipherKey = await stateKey();
  try {
    return utf8Decode(gcm(cipherKey, hexToBytes(row.nonce)).decrypt(hexToBytes(row.ciphertext)));
  } catch {
    return null;
  }
}
