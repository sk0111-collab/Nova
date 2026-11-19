import { describe, expect, it } from 'vitest';
import { base64ToBytes, bytesToBase64 } from './encoding';

describe('key encoding', () => {
  it('round-trips arbitrary key bytes through base64', () => {
    const key = new Uint8Array([0, 1, 2, 127, 128, 254, 255]);
    expect(base64ToBytes(bytesToBase64(key))).toEqual(key);
  });

  it('produces standard base64 without line breaks', () => {
    expect(bytesToBase64(new Uint8Array([0x00, 0xff, 0x80]))).toBe('AP+A');
  });
});
