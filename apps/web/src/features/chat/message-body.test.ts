import { describe, expect, it } from 'vitest';

import { mediaBody, parseBody, previewText, textBody, type MediaMetadata } from './message-body';

const metadata: MediaMetadata = {
  attachment_id: 'att-1',
  key: 'AAAA',
  sha256: 'BBBB',
  mime: 'image/png',
  size: 64,
  file_name: 'photo.png',
};

describe('message bodies (Section 11.5)', () => {
  it('round trips text payloads with the spec body field', () => {
    const raw = textBody('hello bob');
    const body = parseBody(raw);

    expect(raw).toContain('"body":"hello bob"');
    expect(body?.type).toBe('text');
    expect(body?.body).toBe('hello bob');
    expect(previewText(raw)).toBe('hello bob');
  });

  it('round trips media metadata and prefers caption for previews', () => {
    const raw = mediaBody(metadata, 'look');
    const body = parseBody(raw);

    expect(body?.type).toBe('media');
    expect(body?.type === 'media' ? body.media : null).toEqual(metadata);
    expect(body?.body).toBe('look');
    expect(previewText(raw)).toBe('look');
  });

  it('falls back to the file name when a media caption is empty', () => {
    expect(previewText(mediaBody(metadata))).toBe('photo.png');
  });

  it('rejects incomplete media metadata', () => {
    const raw = JSON.stringify({ type: 'media', body: '', media: { attachment_id: 'att-1' } });
    expect(parseBody(raw)).toBeNull();
  });

  it('still reads legacy locally stored text payloads', () => {
    expect(parseBody(JSON.stringify({ type: 'text', text: 'old' }))?.body).toBe('old');
  });
});
