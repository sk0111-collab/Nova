import { base64ToBytes, bytesToBase64 } from './encoding';

describe('base64 helpers', () => {
  it.each([
    [new Uint8Array([]), ''],
    [new Uint8Array([1, 2, 3]), 'AQID'],
    [new Uint8Array([4, 5, 6]), 'BAUG'],
    [new Uint8Array([11, 12]), 'Cww='],
    [new Uint8Array([255]), '/w=='],
    [new Uint8Array([0xde, 0xad, 0xbe, 0xef]), '3q2+7w=='],
  ])('encodes %p to %p and round-trips', (bytes, encoded) => {
    expect(bytesToBase64(bytes)).toBe(encoded);
    expect(base64ToBytes(encoded)).toEqual(bytes);
  });

  it('round-trips random-looking key bytes', () => {
    const bytes = new Uint8Array(32);
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = (i * 37 + 11) % 256;
    }
    expect(base64ToBytes(bytesToBase64(bytes))).toEqual(bytes);
  });
});
