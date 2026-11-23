import * as DocumentPicker from 'expo-document-picker';
import { File } from 'expo-file-system';
import * as ImagePicker from 'expo-image-picker';

import type { PickedFile } from './media';

/** Pickers copy to cache, so File can read metadata immediately. */
function resolveSize(uri: string, reported?: number): number {
  if (typeof reported === 'number' && reported > 0) {
    return reported;
  }
  const file = new File(uri);
  return file.exists ? (file.info().size ?? 0) : 0;
}

export async function pickImage(): Promise<PickedFile | null> {
  const permission = await ImagePicker.requestMediaLibraryPermissionsAsync();
  if (!permission.granted) {
    throw new Error('Photo library access is required to send images.');
  }
  const result = await ImagePicker.launchImageLibraryAsync({
    mediaTypes: ['images'],
    allowsEditing: false,
    quality: 1,
  });
  if (result.canceled) {
    return null;
  }
  const asset = result.assets[0];
  if (asset === undefined) {
    return null;
  }
  return {
    uri: asset.uri,
    name: asset.fileName ?? `image-${Date.now()}.jpg`,
    type: asset.mimeType ?? 'image/jpeg',
    size: resolveSize(asset.uri, asset.fileSize),
  };
}

export async function pickDocument(): Promise<PickedFile | null> {
  const result = await DocumentPicker.getDocumentAsync({
    type: '*/*',
    multiple: false,
    copyToCacheDirectory: true,
  });
  if (result.canceled) {
    return null;
  }
  const asset = result.assets[0];
  if (asset === undefined) {
    return null;
  }
  return {
    uri: asset.uri,
    name: asset.name || `attachment-${Date.now()}`,
    type: asset.mimeType ?? 'application/octet-stream',
    size: resolveSize(asset.uri, asset.size),
  };
}
