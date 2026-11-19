import { sha256 } from '@noble/hashes/sha2.js';
import { compareBytes, concatBytes } from './encoding';

/**
 * Section 11.3 safety number:
 * SHA-256(sort([localIdentity, remoteIdentity]) concatenated), first 24 bytes,
 * interpreted as twelve big-endian 16-bit integers, each zero-padded to 5 digits.
 * Sorting is byte-wise lexicographic, so the result is symmetric.
 */
export function safetyNumber(localIdentity: Uint8Array, remoteIdentity: Uint8Array): string {
  const localFirst = compareBytes(localIdentity, remoteIdentity) <= 0;
  const digest = sha256(
    concatBytes(
      localFirst ? localIdentity : remoteIdentity,
      localFirst ? remoteIdentity : localIdentity,
    ),
  );

  const groups: string[] = [];
  for (let i = 0; i < 12; i += 1) {
    const high = digest[i * 2] ?? 0;
    const low = digest[i * 2 + 1] ?? 0;
    groups.push(((high << 8) | low).toString().padStart(5, '0'));
  }
  return groups.join(' ');
}
