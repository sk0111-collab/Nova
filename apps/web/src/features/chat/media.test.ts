import { describe, expect, it, vi } from 'vitest';

import type { ApiClient } from '@nova/api-client';
import type { RandomSource } from '@nova/crypto';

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

describe('web encrypted media flow', () => {
  it('uploads ciphertext only and round trips through the download URL', async () => {
    const plaintext = new TextEncoder().encode('private image bytes');
    const file = new File([plaintext], 'photo.png', { type: 'image/png' });
    let uploaded: Uint8Array | undefined;

    const createAttachment = vi.fn(async () => ({
      attachment_id: 'att-1',
      upload_url: 'https://blob.test/put/att-1',
      expires_in: 900,
    }));
    const completeAttachment = vi.fn(async () => undefined);
    const getAttachment = vi.fn(async () => ({
      download_url: 'https://blob.test/get/att-1',
      expires_in: 300,
    }));
    const api = { createAttachment, completeAttachment, getAttachment } as unknown as ApiClient;

    const putFetch = vi.fn(async (url: string, init?: RequestInit) => {
      expect(url).toBe('https://blob.test/put/att-1');
      expect(init?.method).toBe('PUT');
      uploaded = init?.body as Uint8Array;
      return new Response(null, { status: 200 });
    });
    const metadata = await uploadEncryptedFile(
      api,
      'conv-1',
      file,
      counterRandom(0x31),
      putFetch as unknown as typeof fetch,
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
    expect(metadata.key).toHaveLength(44);
    expect(metadata.sha256).toHaveLength(44);
    expect(new TextDecoder().decode(uploaded?.slice(0, 4) ?? new Uint8Array())).not.toBe('priv');

    const getFetch = vi.fn(async (url: string) => {
      expect(url).toBe('https://blob.test/get/att-1');
      return new Response(uploaded?.slice(), { status: 200 });
    });
    const decrypted = await downloadAndDecryptMedia(
      api,
      metadata,
      getFetch as unknown as typeof fetch,
    );

    expect(getAttachment).toHaveBeenCalledWith('att-1');
    expect(decrypted).toEqual(plaintext);
  });

  it('rejects attachments over 100 MiB before encrypting', async () => {
    const api = { createAttachment: vi.fn() } as unknown as ApiClient;
    const file = { size: 100 * 1024 * 1024 + 1, type: 'image/png', name: 'big.png' } as Blob & {
      name: string;
    };

    await expect(uploadEncryptedFile(api, 'conv-1', file)).rejects.toThrow(/100 MiB/);
    expect(api.createAttachment).not.toHaveBeenCalled();
  });
});
