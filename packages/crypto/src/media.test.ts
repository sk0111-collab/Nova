import { describe, expect, it } from 'vitest';

import { base64ToBytes, bytesToBase64, constantTimeEqualBytes, utf8 } from './encoding';
import {
  decryptMedia,
  encryptMedia,
  encryptMediaWithNewKey,
  MEDIA_IV_BYTES,
  MEDIA_KEY_BYTES,
  MEDIA_TAG_BYTES,
  type RandomSource,
  webRandomBytes,
} from './media';

function counterRandom(start = 1): RandomSource {
  let next = start;
  return (length) => {
    const bytes = new Uint8Array(length);
    for (let i = 0; i < length; i += 1) {
      bytes[i] = next & 0xff;
      next += 1;
    }
    return bytes;
  };
}

describe('encrypted media (Section 11.6)', () => {
  it('generates a fresh 32-byte key from a CSPRNG', () => {
    const random = webRandomBytes;
    const first = random(MEDIA_KEY_BYTES);
    const second = random(MEDIA_KEY_BYTES);
    expect(first).toHaveLength(MEDIA_KEY_BYTES);
    expect(constantTimeEqualBytes(first, second)).toBe(false);
  });

  it('round trips plaintext as iv || ciphertext || tag', () => {
    const key = counterRandom(10)(MEDIA_KEY_BYTES);
    const iv = counterRandom(90)(MEDIA_IV_BYTES);
    const plaintext = utf8('image bytes\x00\x01\xff');

    const blob = encryptMedia(plaintext, key, iv);

    expect(blob.length).toBe(MEDIA_IV_BYTES + plaintext.length + MEDIA_TAG_BYTES);
    expect(blob.slice(0, MEDIA_IV_BYTES)).toEqual(iv);
    expect(decryptMedia(blob, key)).toEqual(plaintext);
  });

  it('encrypts with a fresh key and verifies sha256 on receipt', () => {
    const plaintext = utf8('voice note bytes');
    const encrypted = encryptMediaWithNewKey(plaintext, counterRandom(0xa0));

    expect(encrypted.key).toHaveLength(MEDIA_KEY_BYTES);
    expect(encrypted.sha256).toHaveLength(32);
    expect(decryptMedia(encrypted.blob, encrypted.key, encrypted.sha256)).toEqual(plaintext);
    expect(bytesToBase64(encrypted.key)).toHaveLength(44);
    expect(bytesToBase64(encrypted.sha256)).toHaveLength(44);
  });

  it('rejects a wrong key', () => {
    const encrypted = encryptMediaWithNewKey(utf8('private file'), counterRandom(0xb0));
    const wrongKey = counterRandom(0xf0)(MEDIA_KEY_BYTES);

    expect(() => decryptMedia(encrypted.blob, wrongKey, encrypted.sha256)).toThrow();
  });

  it('rejects a hash mismatch', () => {
    const encrypted = encryptMediaWithNewKey(utf8('private file'), counterRandom(0xc0));
    const wrongHash = counterRandom(0xd0)(32);

    expect(() => decryptMedia(encrypted.blob, encrypted.key, wrongHash)).toThrow(
      /SHA-256 mismatch/,
    );
  });

  it('rejects a tampered blob even without an expected hash', () => {
    const encrypted = encryptMediaWithNewKey(utf8('private file'), counterRandom(0xe0));
    const tampered = encrypted.blob.slice();
    tampered[tampered.length - 1] = (tampered[tampered.length - 1] ?? 0) ^ 0xff;

    expect(() => decryptMedia(tampered, encrypted.key)).toThrow();
  });

  it('round trips base64 used by the encrypted message payload', () => {
    const bytes = counterRandom(0x77)(32);
    const encoded = bytesToBase64(bytes);

    expect(encoded).toHaveLength(44);
    expect(base64ToBytes(encoded)).toEqual(bytes);
  });
});
