import type { ApiClient } from '@nova/api-client';
import {
  base64ToBytes,
  bytesToBase64,
  decryptMedia,
  encryptMediaWithNewKey,
  type RandomSource,
  webRandomBytes,
} from '@nova/crypto';

import type { MediaMetadata } from './message-body';

/** Section 8.6 caps ciphertext at 100 MiB. */
export const MAX_ATTACHMENT_BYTES = 100 * 1024 * 1024;

type AttachmentApi = Pick<ApiClient, 'createAttachment' | 'completeAttachment' | 'getAttachment'>;

/**
 * Encrypt a file in the browser, upload only `iv || ct || tag`, and return the
 * metadata that belongs inside the encrypted message payload. The media key
 * never leaves this function except in that encrypted payload.
 */
export async function uploadEncryptedFile(
  api: AttachmentApi,
  conversationId: string,
  file: Blob & { name?: string },
  random: RandomSource = webRandomBytes,
  fetchImpl: typeof fetch = globalThis.fetch,
): Promise<MediaMetadata> {
  if (file.size <= 0) {
    throw new Error('Cannot send an empty attachment.');
  }
  if (file.size > MAX_ATTACHMENT_BYTES) {
    throw new Error('Attachments must be 100 MiB or smaller.');
  }

  const plaintext = new Uint8Array(await file.arrayBuffer());
  const encrypted = encryptMediaWithNewKey(plaintext, random);
  const created = await api.createAttachment({
    conversation_id: conversationId,
    size: encrypted.blob.length,
  });

  const upload = await fetchImpl(created.upload_url, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/octet-stream' },
    body: encrypted.blob as unknown as BodyInit,
  });
  if (!upload.ok) {
    throw new Error(`Attachment upload failed (${upload.status}).`);
  }
  await api.completeAttachment(created.attachment_id);

  return {
    attachment_id: created.attachment_id,
    key: bytesToBase64(encrypted.key),
    sha256: bytesToBase64(encrypted.sha256),
    mime: file.type || 'application/octet-stream',
    size: encrypted.blob.length,
    file_name: file.name ?? 'attachment',
  };
}

/** Fetch, verify, and decrypt an attachment for local preview. */
export async function downloadAndDecryptMedia(
  api: AttachmentApi,
  metadata: MediaMetadata,
  fetchImpl: typeof fetch = globalThis.fetch,
): Promise<Uint8Array> {
  const link = await api.getAttachment(metadata.attachment_id);
  const response = await fetchImpl(link.download_url);
  if (!response.ok) {
    throw new Error(`Attachment download failed (${response.status}).`);
  }
  const bytes = new Uint8Array(await response.arrayBuffer());
  return decryptMedia(bytes, base64ToBytes(metadata.key), base64ToBytes(metadata.sha256));
}
