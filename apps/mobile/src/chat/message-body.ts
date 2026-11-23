/** Decrypted message bodies from Section 11.5, including encrypted media metadata. */

/** Key material and digest travel only inside the encrypted payload. */
export interface MediaMetadata {
  attachment_id: string;
  /** base64 of the 32-byte AES key. */
  key: string;
  /** base64 of SHA-256(blob). */
  sha256: string;
  mime: string;
  /** Ciphertext byte length (`iv || ct || tag`). */
  size: number;
  file_name: string;
}

interface PayloadBase {
  v?: 1;
  sent_at?: string;
  reply_to?: string | null;
}

/** Section 11.5 calls the user-visible string `body`. */
export type MessageBody =
  | (PayloadBase & { type: 'text'; body: string; media?: null })
  | (PayloadBase & { type: 'media'; body: string; media: MediaMetadata })
  | { type: 'system'; body: string };

export const DECRYPT_FAILURE_TEXT = "Couldn't decrypt this message";

export function textBody(body: string): string {
  return JSON.stringify({
    v: 1,
    type: 'text',
    body,
    sent_at: new Date().toISOString(),
    reply_to: null,
  } satisfies MessageBody);
}

export function mediaBody(media: MediaMetadata, caption = ''): string {
  return JSON.stringify({
    v: 1,
    type: 'media',
    body: caption,
    sent_at: new Date().toISOString(),
    reply_to: null,
    media,
  } satisfies MessageBody);
}

export function decryptFailureBody(): string {
  return JSON.stringify({ type: 'system', body: DECRYPT_FAILURE_TEXT } satisfies MessageBody);
}

export function systemBody(body: string): string {
  return JSON.stringify({ type: 'system', body } satisfies MessageBody);
}

function isMediaMetadata(value: unknown): value is MediaMetadata {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const media = value as Record<string, unknown>;
  return (
    typeof media.attachment_id === 'string' &&
    typeof media.key === 'string' &&
    typeof media.sha256 === 'string' &&
    typeof media.mime === 'string' &&
    typeof media.size === 'number' &&
    Number.isInteger(media.size) &&
    typeof media.file_name === 'string'
  );
}

/**
 * Parse a locally stored plaintext payload. A legacy raw string is wrapped by
 * the receive path before it reaches here; accepting the old `text` key keeps
 * already-stored development conversations readable.
 */
export function parseBody(raw: string | null): MessageBody | null {
  if (raw === null) {
    return null;
  }
  try {
    const value = JSON.parse(raw) as Record<string, unknown>;
    const body = typeof value.body === 'string' ? value.body : value.text;
    if (typeof body !== 'string') {
      return null;
    }
    if (value.type === 'system') {
      return { type: 'system', body };
    }
    if (
      (value.type === 'text' || value.type === 'media') &&
      (value.type === 'text' || isMediaMetadata(value.media))
    ) {
      return { ...value, body } as MessageBody;
    }
  } catch {
    // Fall through to a safe empty body; user content is never rendered as HTML.
  }
  return null;
}

export function previewText(raw: string | null): string {
  const body = parseBody(raw);
  if (body === null) {
    return '';
  }
  if (body.type === 'media') {
    return body.body !== '' ? body.body : body.media.file_name;
  }
  return body.body;
}
