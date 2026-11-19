/** PKCS#7-style padding inside the engine layer (Section 11.5), block size 160 bytes. */
const BLOCK_SIZE = 160;

export function padPlaintext(plaintext: Uint8Array): Uint8Array {
  const padLength = BLOCK_SIZE - (plaintext.length % BLOCK_SIZE); // always 1..160
  const padded = new Uint8Array(plaintext.length + padLength);
  padded.set(plaintext, 0);
  padded.fill(padLength, plaintext.length);
  return padded;
}

export function unpadPlaintext(padded: Uint8Array): Uint8Array {
  if (padded.length === 0 || padded.length % BLOCK_SIZE !== 0) {
    throw new Error('Invalid padded plaintext length');
  }
  const padLength = padded[padded.length - 1] ?? 0;
  if (padLength < 1 || padLength > BLOCK_SIZE || padded.length < padLength) {
    throw new Error('Invalid PKCS#7 padding');
  }
  for (let i = padded.length - padLength; i < padded.length; i += 1) {
    if (padded[i] !== padLength) {
      throw new Error('Invalid PKCS#7 padding');
    }
  }
  return padded.slice(0, padded.length - padLength);
}
