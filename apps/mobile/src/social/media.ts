import type {
  ApiClient,
  PostMediaInput,
  PostMediaKind,
  PublicMediaContentType,
} from '@nova/api-client';
import Constants from 'expo-constants';
import * as ImagePicker from 'expo-image-picker';
import { Platform } from 'react-native';

/** Social media lives in the public bucket (Section 8.7); chat media stays encrypted. */
export const MAX_PUBLIC_IMAGE_BYTES = 10 * 1024 * 1024;
export const MAX_PUBLIC_VIDEO_BYTES = 100 * 1024 * 1024;

const ALLOWED_TYPES = new Set<string>(['image/jpeg', 'image/png', 'image/webp', 'video/mp4']);

export interface PickedSocialMedia {
  uri: string;
  name: string;
  type: PublicMediaContentType;
  size: number;
  kind: PostMediaKind;
  width?: number;
  height?: number;
}

type SocialMediaApi = Pick<ApiClient, 'uploadPublicMedia' | 'completePublicMedia'>;

interface ExpoSocialExtra {
  apiUrl?: string;
  /** Optional explicit public-bucket origin, e.g. http://localhost:9000/nova-public. */
  publicMediaUrl?: string;
  publicBucket?: string;
}

/**
 * Reads stable public objects. The default matches the local .env.example
 * MinIO path-style URL; production builds should set `extra.publicMediaUrl`.
 * Presigned upload URLs are never stored here and never logged.
 */
export function resolvePublicMediaBaseUrl(): string {
  const extra = Constants.expoConfig?.extra as ExpoSocialExtra | undefined;
  if (extra?.publicMediaUrl) {
    return extra.publicMediaUrl.replace(/\/$/, '');
  }
  const bucket = extra?.publicBucket ?? 'nova-public';
  return Platform.OS === 'android'
    ? `http://10.0.2.2:9000/${bucket}`
    : `http://localhost:9000/${bucket}`;
}

export function publicMediaUrl(storageKey: string | undefined | null): string | null {
  if (!storageKey) {
    return null;
  }
  const encodedKey = storageKey
    .split('/')
    .map((segment) => encodeURIComponent(segment))
    .join('/');
  return `${resolvePublicMediaBaseUrl()}/${encodedKey}`;
}

/** Pick images/videos from the library. Permission is requested explicitly. */
export async function pickSocialMedia(
  purpose: 'post' | 'story',
  limit = purpose === 'post' ? 10 : 1,
): Promise<PickedSocialMedia[]> {
  const permission = await ImagePicker.requestMediaLibraryPermissionsAsync();
  if (!permission.granted) {
    throw new Error('Photo library access is required to attach media.');
  }
  const result = await ImagePicker.launchImageLibraryAsync({
    mediaTypes: ['images', 'videos'],
    allowsEditing: false,
    quality: 1,
  });
  if (result.canceled) {
    return [];
  }
  const assets = result.assets.slice(0, limit);
  return assets.map((asset, index) => {
    const type = asset.mimeType ?? '';
    if (!ALLOWED_TYPES.has(type)) {
      throw new Error('Choose a JPEG, PNG, WebP, or MP4 file.');
    }
    const size = asset.fileSize ?? 0;
    const max = type === 'video/mp4' ? MAX_PUBLIC_VIDEO_BYTES : MAX_PUBLIC_IMAGE_BYTES;
    if (size <= 0 || size > max) {
      throw new Error(
        type === 'video/mp4'
          ? 'Videos must be 100 MiB or smaller and cannot be empty.'
          : 'Images must be 10 MiB or smaller and cannot be empty.',
      );
    }
    return {
      uri: asset.uri,
      name: asset.fileName ?? `${purpose}-${Date.now()}-${index}`,
      type: type as PublicMediaContentType,
      size,
      kind: type === 'video/mp4' ? 'video' : 'image',
      ...(asset.width > 0 ? { width: asset.width } : {}),
      ...(asset.height > 0 ? { height: asset.height } : {}),
    };
  });
}

/** Upload to the public bucket with `upload_url`, then confirm with `complete`. */
export async function uploadSocialMedia(
  api: SocialMediaApi,
  file: PickedSocialMedia,
  purpose: 'post' | 'story',
  fetchImpl: typeof fetch = globalThis.fetch,
): Promise<PostMediaInput> {
  const created = await api.uploadPublicMedia({
    content_type: file.type,
    size: file.size,
    purpose,
  });
  const source = await fetchImpl(file.uri);
  if (!source.ok) {
    throw new Error('The selected media could not be read.');
  }
  const bytes = new Uint8Array(await source.arrayBuffer());
  if (bytes.length !== file.size) {
    throw new Error('The selected media changed before upload.');
  }
  const upload = await fetchImpl(created.upload_url, {
    method: 'PUT',
    headers: { 'Content-Type': file.type },
    body: bytes as unknown as BodyInit,
  });
  if (!upload.ok) {
    throw new Error(`Public media upload failed (${upload.status}).`);
  }
  await api.completePublicMedia(created.storage_key);
  return {
    storage_key: created.storage_key,
    kind: file.kind,
    ...(file.width !== undefined ? { width: file.width } : {}),
    ...(file.height !== undefined ? { height: file.height } : {}),
  };
}
