import type { ApiClient } from '@nova/api-client';
import { bytesToBase64, type RandomSource } from '@nova/crypto';

import { downloadAndDecryptMedia, uploadEncryptedFile } from './media';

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

function sourceFile(plaintext: Uint8Array) {
  return {
    uri: `data:application/octet-stream;base64,${bytesToBase64(plaintext)}`,
    name: 'photo.png',
    type: 'image/png',
    size: plaintext.length,
  };
}

describe('mobile encrypted media flow', () => {
  it('uploads ciphertext only and round trips through the download URL', async () => {
    const plaintext = new TextEncoder().encode('private image bytes');
    const file = sourceFile(plaintext);
    let uploaded: Uint8Array | undefined;

    const createAttachment = jest.fn(async () => ({
      attachment_id: 'att-1',
      upload_url: 'https://blob.test/put/att-1',
      expires_in: 900,
    }));
    const completeAttachment = jest.fn(async () => undefined);
    const getAttachment = jest.fn(async () => ({
      download_url: 'https://blob.test/get/att-1',
      expires_in: 300,
    }));
    const api = { createAttachment, completeAttachment, getAttachment } as unknown as ApiClient;

    const fetchMock = jest.fn(async (url: string, init?: RequestInit) => {
      if (url === file.uri) {
        return new Response(plaintext.slice(), { status: 200 });
      }
      if (url === 'https://blob.test/put/att-1') {
        expect(init?.method).toBe('PUT');
        uploaded = init?.body as Uint8Array;
        return new Response(null, { status: 200 });
      }
      if (url === 'https://blob.test/get/att-1') {
        return new Response(uploaded?.slice(), { status: 200 });
      }
      throw new Error(`Unexpected fetch: ${url}`);
    });

    const metadata = await uploadEncryptedFile(
      api,
      'conv-1',
      file,
      counterRandom(0x31),
      fetchMock as unknown as typeof fetch,
    );

    expect(createAttachment).toHaveBeenCalledWith({
      conversation_id: 'conv-1',
      size: metadata.size,
    });
    expect(completeAttachment).toHaveBeenCalledWith('att-1');
    expect(metadata).toMatchObject({
      attachment_id: 'att-1',
      mime: 'image/png',
      size: plaintext.length + 12 + 16,
      file_name: 'photo.png',
    });
    expect(new TextDecoder().decode(uploaded?.slice(0, 4) ?? new Uint8Array())).not.toBe('priv');

    const decrypted = await downloadAndDecryptMedia(
      api,
      metadata,
      fetchMock as unknown as typeof fetch,
    );

    expect(getAttachment).toHaveBeenCalledWith('att-1');
    expect(decrypted).toEqual(plaintext);
  });

  it('rejects attachments over 100 MiB before encrypting', async () => {
    const api = { createAttachment: jest.fn() } as unknown as ApiClient;
    const file = {
      uri: 'data:application/octet-stream;base64,',
      name: 'big.png',
      type: 'image/png',
      size: 100 * 1024 * 1024 + 1,
    };

    await expect(uploadEncryptedFile(api, 'conv-1', file)).rejects.toThrow(/100 MiB/);
    expect(api.createAttachment).not.toHaveBeenCalled();
  });
});
