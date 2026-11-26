import type { PublicMediaContentType } from '@nova/api-client';
import { api } from '@/lib/api/client';

/**
 * Stable, public-bucket URL for a media storage key. Private attachments never
 * appear here: social media is deliberately plaintext in its own bucket.
 */
export function publicMediaUrl(storageKey: string): string | null {
  if (storageKey === '') {
    return null;
  }
  if (/^https?:\/\//i.test(storageKey)) {
    return storageKey;
  }
  const origin = (process.env.NEXT_PUBLIC_MEDIA_ORIGIN ?? 'http://localhost:9000').replace(
    /\/$/,
    '',
  );
  const bucket = process.env.NEXT_PUBLIC_PUBLIC_MEDIA_BUCKET ?? 'nova-public';
  const key = storageKey.split('/').map(encodeURIComponent).join('/');
  if (origin.endsWith(`/${bucket}`)) {
    return `${origin}/${key}`;
  }
  return `${origin}/${encodeURIComponent(bucket)}/${key}`;
}

export interface UploadedMedia {
  storageKey: string;
  kind: 'image' | 'video';
}

export const MAX_PUBLIC_IMAGE_BYTES = 10 * 1024 * 1024;
export const MAX_PUBLIC_VIDEO_BYTES = 100 * 1024 * 1024;

const IMAGE_TYPES = ['image/jpeg', 'image/png', 'image/webp'] as const;
const VIDEO_TYPES = ['video/mp4'] as const;

export function isSupportedMediaType(type: string): type is PublicMediaContentType {
  return (
    (IMAGE_TYPES as readonly string[]).includes(type) ||
    (VIDEO_TYPES as readonly string[]).includes(type)
  );
}

/** Request a presigned PUT, upload the bytes, then verify magic bytes server-side. */
export async function uploadPublicMedia(
  file: File,
  purpose: 'post' | 'story',
): Promise<UploadedMedia> {
  if (!isSupportedMediaType(file.type)) {
    throw new Error('Use a JPEG, PNG, WebP, or MP4 file.');
  }
  const maxBytes = file.type === 'video/mp4' ? MAX_PUBLIC_VIDEO_BYTES : MAX_PUBLIC_IMAGE_BYTES;
  if (file.size <= 0 || file.size > maxBytes) {
    throw new Error(
      file.type === 'video/mp4'
        ? 'Videos must be 100 MiB or smaller and cannot be empty.'
        : 'Images must be 10 MiB or smaller and cannot be empty.',
    );
  }
  const upload = await api.uploadPublicMedia({
    content_type: file.type,
    size: file.size,
    purpose,
  });
  const put = await fetch(upload.upload_url, {
    method: 'PUT',
    headers: { 'Content-Type': file.type },
    body: file,
  });
  if (!put.ok) {
    throw new Error(`Upload failed (${put.status}).`);
  }
  await api.completePublicMedia(upload.storage_key);
  return {
    storageKey: upload.storage_key,
    kind: file.type === 'video/mp4' ? 'video' : 'image',
  };
}
