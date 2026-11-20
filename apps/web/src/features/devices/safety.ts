import { getCrypto } from '@/features/chat/crypto';
import { base64ToBytes } from '@/lib/crypto/encoding';
import { getKnownDevice } from './identity';

/** Computes the Section 11.3 number from this browser's public identity key. */
export async function safetyNumberForIdentity(remoteIdentity: Uint8Array): Promise<string | null> {
  try {
    const { engine, store } = await getCrypto();
    const localIdentity = await store.get('nova:identity_public');
    if (localIdentity === null) {
      return null;
    }
    return engine.safetyNumber(localIdentity, remoteIdentity);
  } catch {
    // The dev engine is unavailable in a production build; never crash the UI.
    return null;
  }
}

export async function safetyNumberForBase64(identityKey: string): Promise<string | null> {
  return safetyNumberForIdentity(base64ToBytes(identityKey));
}

/** Uses the locally pinned identity so no extra bundle request is needed. */
export async function safetyNumberForDevice(deviceId: string): Promise<string | null> {
  try {
    const record = await getKnownDevice(deviceId);
    return record === null ? null : safetyNumberForBase64(record.identityKey);
  } catch {
    return null;
  }
}
