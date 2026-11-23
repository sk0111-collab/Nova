import * as Crypto from 'expo-crypto';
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

export interface PickedFile {
  uri: string;
  name: string;
  type: string;
  size: number;
}

/** Expo's CSPRNG is used on device; web tests can continue to use Web Crypto. */
export const mobileRandomBytes: RandomSource = (length) => Crypto.getRandomBytes(length);

/**
 * Encrypt a picked file on device and upload only `iv || ct || tag`. The key is
 * returned only for inclusion in the encrypted message payload.
 */
export async function uploadEncryptedFile(
  api: AttachmentApi,
  conversationId: string,
  file: PickedFile,
  random: RandomSource = mobileRandomBytes,
  fetchImpl: typeof fetch = globalThis.fetch,
): Promise<MediaMetadata> {
  if (file.size <= 0) {
    throw new Error('Cannot send an empty attachment.');
  }
  if (file.size > MAX_ATTACHMENT_BYTES) {
    throw new Error('Attachments must be 100 MiB or smaller.');
  }

  const source = await fetchImpl(file.uri);
  if (!source.ok) {
    throw new Error('The selected file could not be read.');
  }
  const plaintext = new Uint8Array(await source.arrayBuffer());
  if (plaintext.length !== file.size) {
    throw new Error('The selected file changed before upload.');
  }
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
    file_name: file.name,
  };
}

/** Fetch, verify, and decrypt an attachment for local display. */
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

/** Data URI for small decrypted images; key bytes never leave the device. */
export function mediaDataUri(metadata: MediaMetadata, bytes: Uint8Array): string {
  return `data:${metadata.mime || 'application/octet-stream'};base64,${bytesToBase64(bytes)}`;
}

export { webRandomBytes };
