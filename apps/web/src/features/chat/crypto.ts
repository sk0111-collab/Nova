import type { DeviceBundle } from '@nova/api-client';
import { utf8, type E2EEEngine, type PreKeyBundle } from '@nova/crypto';
import { base64ToBytes } from '@/lib/crypto/encoding';
import { createCryptoEngine, type LocalCrypto } from '@/lib/crypto/engine';

let cryptoPromise: Promise<LocalCrypto> | null = null;

/** Lazily creates one engine for the browser, sharing the persistent key store. */
export function getCrypto(): Promise<LocalCrypto> {
  if (cryptoPromise === null) {
    cryptoPromise = createCryptoEngine();
  }
  return cryptoPromise;
}

/** AAD is utf8(sender_device_id + ">" + recipient_device_id) (Section 11.7). */
export function aadFor(senderDeviceId: string, recipientDeviceId: string): Uint8Array {
  return utf8(`${senderDeviceId}>${recipientDeviceId}`);
}

export function toEngineBundle(bundle: DeviceBundle): PreKeyBundle {
  return {
    deviceId: bundle.device_id,
    registrationId: bundle.registration_id,
    identityKey: base64ToBytes(bundle.identity_key),
    signedPreKey: {
      id: bundle.signed_prekey.id,
      publicKey: base64ToBytes(bundle.signed_prekey.public_key),
      signature: base64ToBytes(bundle.signed_prekey.signature),
    },
    oneTimePreKey:
      bundle.one_time_prekey === null
        ? null
        : {
            id: bundle.one_time_prekey.id,
            publicKey: base64ToBytes(bundle.one_time_prekey.public_key),
          },
  };
}

export type { E2EEEngine, LocalCrypto };
