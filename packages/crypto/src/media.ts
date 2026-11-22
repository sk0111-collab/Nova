import { gcm } from '@noble/ciphers/aes.js';
import { sha256 } from '@noble/hashes/sha2.js';

import { concatBytes, constantTimeEqualBytes } from './encoding';

/** Section 11.6: fresh 32-byte media key and 12-byte IV per attachment. */
export const MEDIA_KEY_BYTES = 32;
export const MEDIA_IV_BYTES = 12;
/** AES-GCM authentication tag appended by @noble/ciphers. */
export const MEDIA_TAG_BYTES = 16;

/** Random bytes source. Web uses `crypto.getRandomValues`; mobile injects `expo-crypto`. */
export type RandomSource = (length: number) => Uint8Array;

export interface EncryptedMedia {
  /** Raw 32-byte key. Put it in the encrypted message payload; never send it to the API. */
  key: Uint8Array;
  /** `iv || ciphertext || tag`, the bytes uploaded to the private bucket. */
  blob: Uint8Array;
  /** SHA-256 of `blob`, included in the encrypted message payload. */
  sha256: Uint8Array;
}

function assertLength(name: string, bytes: Uint8Array, expected: number): void {
  if (bytes.length !== expected) {
    throw new Error(`${name}: expected ${expected} bytes, got ${bytes.length}`);
  }
}

/** Default browser/Node random source. Never falls back to Math.random. */
export function webRandomBytes(length: number): Uint8Array {
  const cryptoObject = globalThis.crypto;
  if (!cryptoObject || typeof cryptoObject.getRandomValues !== 'function') {
    throw new Error('webRandomBytes: crypto.getRandomValues is unavailable; inject a secure RNG');
  }
  const bytes = new Uint8Array(length);
  cryptoObject.getRandomValues(bytes);
  return bytes;
}

/** Generate a fresh AES-256 media key. */
export function generateMediaKey(random: RandomSource = webRandomBytes): Uint8Array {
  return random(MEDIA_KEY_BYTES);
}

/**
 * Encrypt file bytes with AES-256-GCM and return `iv || ciphertext || tag`.
 * The caller supplies the key and IV so tests can be deterministic and mobile
 * can use its own CSPRNG.
 */
export function encryptMedia(plaintext: Uint8Array, key: Uint8Array, iv: Uint8Array): Uint8Array {
  assertLength('media key', key, MEDIA_KEY_BYTES);
  assertLength('media IV', iv, MEDIA_IV_BYTES);
  return concatBytes(iv, gcm(key, iv).encrypt(plaintext));
}

/** Convenience flow: fresh key and IV, ciphertext blob, and its SHA-256 digest. */
export function encryptMediaWithNewKey(
  plaintext: Uint8Array,
  random: RandomSource = webRandomBytes,
): EncryptedMedia {
  const key = generateMediaKey(random);
  const iv = random(MEDIA_IV_BYTES);
  assertLength('media IV', iv, MEDIA_IV_BYTES);
  const blob = encryptMedia(plaintext, key, iv);
  return { key, blob, sha256: sha256(blob) };
}

/**
 * Verify the blob digest, then decrypt with AES-256-GCM. A wrong key fails
 * authentication; a modified blob fails either the digest check or GCM tag.
 */
export function decryptMedia(
  blob: Uint8Array,
  key: Uint8Array,
  expectedSha256?: Uint8Array,
): Uint8Array {
  assertLength('media key', key, MEDIA_KEY_BYTES);
  if (blob.length < MEDIA_IV_BYTES + MEDIA_TAG_BYTES) {
    throw new Error('decryptMedia: blob is too short');
  }
  if (expectedSha256 !== undefined && !constantTimeEqualBytes(sha256(blob), expectedSha256)) {
    throw new Error('decryptMedia: SHA-256 mismatch');
  }
  const iv = blob.slice(0, MEDIA_IV_BYTES);
  const ciphertext = blob.slice(MEDIA_IV_BYTES);
  return gcm(key, iv).decrypt(ciphertext);
}
