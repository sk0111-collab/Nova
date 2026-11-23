'use client';

import { useEffect, useState } from 'react';

import { api } from '@/lib/api/client';
import { downloadAndDecryptMedia } from './media';
import type { MediaMetadata } from './message-body';

type PreviewState =
  { kind: 'loading' } | { kind: 'ready'; url: string } | { kind: 'error'; message: string };

/** Lazily fetch, verify, decrypt, and preview one attachment after receipt. */
export function MediaPreview({ metadata }: { metadata: MediaMetadata }) {
  const [state, setState] = useState<PreviewState>({ kind: 'loading' });

  useEffect(() => {
    let active = true;
    let objectUrl: string | undefined;
    setState({ kind: 'loading' });

    void downloadAndDecryptMedia(api, metadata)
      .then((bytes) => {
        if (!active) {
          return;
        }
        objectUrl = URL.createObjectURL(
          new Blob([bytes.slice()], { type: metadata.mime || 'application/octet-stream' }),
        );
        setState({ kind: 'ready', url: objectUrl });
      })
      .catch((error: unknown) => {
        if (active) {
          setState({
            kind: 'error',
            message: error instanceof Error ? error.message : 'Attachment could not be opened.',
          });
        }
      });

    return () => {
      active = false;
      if (objectUrl !== undefined) {
        URL.revokeObjectURL(objectUrl);
      }
    };
  }, [metadata.attachment_id, metadata.key, metadata.sha256, metadata.mime]);

  if (state.kind === 'loading') {
    return <span className="media-loading">Loading attachment…</span>;
  }
  if (state.kind === 'error') {
    return (
      <span className="media-error" role="alert">
        {state.message}
      </span>
    );
  }

  if (metadata.mime.startsWith('image/')) {
    return (
      // Decrypted bytes are rendered locally; object URLs never reach the server.
      <img className="media-image" src={state.url} alt={metadata.file_name} />
    );
  }
  if (metadata.mime.startsWith('audio/')) {
    return (
      <audio className="media-audio" controls src={state.url} aria-label={metadata.file_name} />
    );
  }
  return (
    <a className="media-file" href={state.url} download={metadata.file_name}>
      📎 {metadata.file_name}
    </a>
  );
}
