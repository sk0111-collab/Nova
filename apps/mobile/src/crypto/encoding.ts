/** Base64 for public key material sent to the API (React Native has no btoa/atob). */

const ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
const LOOKUP = new Map([...ALPHABET].map((character, index) => [character, index] as const));

export function bytesToBase64(bytes: Uint8Array): string {
  let result = '';
  for (let offset = 0; offset < bytes.length; offset += 3) {
    const first = bytes[offset] ?? 0;
    const second = bytes[offset + 1];
    const third = bytes[offset + 2];
    result += ALPHABET[first >> 2] ?? '';
    result += ALPHABET[((first & 0x03) << 4) | ((second ?? 0) >> 4)] ?? '';
    result +=
      second === undefined ? '=' : (ALPHABET[((second & 0x0f) << 2) | ((third ?? 0) >> 6)] ?? '');
    result += third === undefined ? '=' : (ALPHABET[third & 0x3f] ?? '');
  }
  return result;
}

export function base64ToBytes(value: string): Uint8Array {
  const clean = value.replace(/=+$/, '');
  const bytes: number[] = [];
  for (let offset = 0; offset < clean.length; offset += 4) {
    const first = LOOKUP.get(clean[offset] ?? '') ?? 0;
    const second = LOOKUP.get(clean[offset + 1] ?? '') ?? 0;
    const third =
      clean[offset + 2] === undefined ? null : (LOOKUP.get(clean[offset + 2] ?? '') ?? 0);
    const fourth =
      clean[offset + 3] === undefined ? null : (LOOKUP.get(clean[offset + 3] ?? '') ?? 0);
    bytes.push((first << 2) | (second >> 4));
    if (third !== null) {
      bytes.push(((second & 0x0f) << 4) | (third >> 2));
    }
    if (fourth !== null) {
      bytes.push((((third ?? 0) & 0x03) << 6) | fourth);
    }
  }
  return new Uint8Array(bytes);
}
