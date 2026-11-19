import { p256 } from '@noble/curves/nist.js';
import { hkdf } from '@noble/hashes/hkdf.js';
import { sha256 } from '@noble/hashes/sha2.js';
import type {
  DeviceKeyMaterial,
  E2EEEngine,
  EncryptedEnvelope,
  PreKeyBundle,
  SecureKeyStore,
} from './engine';
import { bytesToHex, compareBytes, concatBytes, utf8, utf8Decode } from './encoding';
import { padPlaintext, unpadPlaintext } from './padding';
import { safetyNumber as computeSafetyNumber } from './safety-number';

/**
 * The engine has no device-id parameter in its interface, so the local device id is read from
 * the SecureKeyStore under this reserved key. Call `setLocalDeviceId(store, id)` before
 * `init()` / session setup. If the key is absent, `init()` writes a stable fallback derived from
 * SHA-256 of the local identity public key, so two fresh engines can still exchange messages.
 */
export const DEVICE_ID_STORE_KEY = 'nova:device_id';

const IDENTITY_PRIVATE_KEY = 'nova:identity_private';
const IDENTITY_PUBLIC_KEY = 'nova:identity_public';
const SIGNING_PRIVATE_KEY = 'nova:identity_signing_private';
const SIGNED_PREKEY_PRIVATE = 'nova:signed_prekey_private';
const SIGNED_PREKEY_ID = 'nova:signed_prekey_id';
const REGISTRATION_ID_KEY = 'nova:registration_id';
const ONETIME_NEXT_ID_KEY = 'nova:onetime_next_id';

const onetimePrivateKey = (id: number): string => `nova:onetime:${id}`;
const sessionKey = (deviceId: string): string => `nova:session:${deviceId}`;
const pinnedIdentityKey = (deviceId: string): string => `nova:pinned_identity:${deviceId}`;

const HKDF_SALT = new Uint8Array(32); // 32 zero bytes, per Section 11.3
const HKDF_INFO_PREFIX = 'nova-dev-v1';
const IV_LENGTH = 12;
const GCM_TAG_LENGTH = 16;
/** Envelope type for dev-static-ecdh messages (Section 11.3). */
export const DEV_ENVELOPE_TYPE = 3;

export async function setLocalDeviceId(store: SecureKeyStore, deviceId: string): Promise<void> {
  await store.put(DEVICE_ID_STORE_KEY, utf8(deviceId));
}

function randomUint32(): number {
  return crypto.getRandomValues(new Uint32Array(1))[0] ?? 0;
}

function randomPositiveId(): number {
  return randomUint32() & 0x7fffffff || 1;
}

function uint32ToBytes(value: number): Uint8Array {
  return new Uint8Array([
    (value >>> 24) & 0xff,
    (value >>> 16) & 0xff,
    (value >>> 8) & 0xff,
    value & 0xff,
  ]);
}

function bytesToUint32(bytes: Uint8Array): number {
  return (
    (((bytes[0] ?? 0) << 24) |
      ((bytes[1] ?? 0) << 16) |
      ((bytes[2] ?? 0) << 8) |
      (bytes[3] ?? 0)) >>>
    0
  );
}

async function requireValue(
  store: SecureKeyStore,
  key: string,
  label: string,
): Promise<Uint8Array> {
  const value = await store.get(key);
  if (value === null) {
    throw new Error(`Missing ${label} in secure key store (${key})`);
  }
  return value;
}

function hkdfInfo(deviceIdA: string, deviceIdB: string): Uint8Array {
  const first = deviceIdA <= deviceIdB ? deviceIdA : deviceIdB;
  const second = deviceIdA <= deviceIdB ? deviceIdB : deviceIdA;
  return utf8(`${HKDF_INFO_PREFIX}|${first}|${second}`);
}

/**
 * DEVELOPMENT ONLY. Static ECDH + AES-256-GCM, with no forward secrecy and no
 * post-compromise security. Never ship this engine to production users.
 */
export class DevStaticEcdhEngine implements E2EEEngine {
  readonly name = 'dev-static-ecdh' as const;
  readonly isProductionSafe = false as const;

  private store: SecureKeyStore | null = null;

  async init(store: SecureKeyStore): Promise<void> {
    this.store = store;
    console.warn('NOVA DEV CRYPTO ACTIVE — NOT FOR PRODUCTION');

    if ((await store.get(IDENTITY_PRIVATE_KEY)) === null) {
      const { secretKey, publicKey } = p256.keygen();
      await store.put(IDENTITY_PRIVATE_KEY, secretKey);
      await store.put(IDENTITY_PUBLIC_KEY, publicKey);
    }
    if ((await store.get(SIGNING_PRIVATE_KEY)) === null) {
      const { secretKey } = p256.keygen();
      await store.put(SIGNING_PRIVATE_KEY, secretKey);
    }
    if ((await store.get(DEVICE_ID_STORE_KEY)) === null) {
      const identityPublic = await requireValue(store, IDENTITY_PUBLIC_KEY, 'identity public key');
      const fallback = `nova-${bytesToHex(sha256(identityPublic).subarray(0, 16))}`;
      await store.put(DEVICE_ID_STORE_KEY, utf8(fallback));
    }
  }

  async generateDeviceKeys(oneTimeCount: number): Promise<DeviceKeyMaterial> {
    const store = this.getStore();
    const identityPrivate = await requireValue(store, IDENTITY_PRIVATE_KEY, 'identity private key');
    const identityKey = p256.getPublicKey(identityPrivate);
    await store.put(IDENTITY_PUBLIC_KEY, identityKey);

    // The API stores registration_id in a signed 32-bit integer column.
    const registrationId = randomPositiveId();
    await store.put(REGISTRATION_ID_KEY, uint32ToBytes(registrationId));

    const signedPreKey = await this.createSignedPreKey();
    const oneTimePreKeys = await this.createOneTimePreKeys(oneTimeCount);
    return { registrationId, identityKey, signedPreKey, oneTimePreKeys };
  }

  async replenishOneTimePreKeys(count: number): Promise<{ id: number; publicKey: Uint8Array }[]> {
    return this.createOneTimePreKeys(count);
  }

  async rotateSignedPreKey(): Promise<DeviceKeyMaterial['signedPreKey']> {
    return this.createSignedPreKey();
  }

  async hasSession(remoteDeviceId: string): Promise<boolean> {
    return (await this.getStore().get(sessionKey(remoteDeviceId))) !== null;
  }

  async establishSession(bundle: PreKeyBundle): Promise<void> {
    const store = this.getStore();
    const identityPrivate = await requireValue(store, IDENTITY_PRIVATE_KEY, 'identity private key');

    // TOFU: pin the remote identity key on first sight and reject later changes.
    const pinned = await store.get(pinnedIdentityKey(bundle.deviceId));
    if (pinned !== null && compareBytes(pinned, bundle.identityKey) !== 0) {
      throw new Error(`Remote identity key changed for device ${bundle.deviceId}`);
    }
    await store.put(pinnedIdentityKey(bundle.deviceId), bundle.identityKey);

    const sharedSecret = p256.getSharedSecret(identityPrivate, bundle.identityKey);
    const localDeviceId = await this.getLocalDeviceId();
    const sessionKeyBytes = hkdf(
      sha256,
      sharedSecret,
      HKDF_SALT,
      hkdfInfo(localDeviceId, bundle.deviceId),
      32,
    );
    await store.put(sessionKey(bundle.deviceId), sessionKeyBytes);
  }

  async encrypt(
    remoteDeviceId: string,
    plaintext: Uint8Array,
    aad: Uint8Array,
  ): Promise<EncryptedEnvelope> {
    const store = this.getStore();
    const keyBytes = await requireValue(
      store,
      sessionKey(remoteDeviceId),
      `session key for ${remoteDeviceId}`,
    );
    const key = await crypto.subtle.importKey(
      'raw',
      new Uint8Array(keyBytes),
      { name: 'AES-GCM' },
      false,
      ['encrypt'],
    );
    const iv = crypto.getRandomValues(new Uint8Array(IV_LENGTH));
    const encrypted = await crypto.subtle.encrypt(
      { name: 'AES-GCM', iv, additionalData: new Uint8Array(aad) },
      key,
      new Uint8Array(padPlaintext(plaintext)),
    );
    // WebCrypto appends the 128-bit tag to the ciphertext.
    return {
      envelopeType: DEV_ENVELOPE_TYPE,
      ciphertext: concatBytes(iv, new Uint8Array(encrypted)),
    };
  }

  async decrypt(
    remoteDeviceId: string,
    envelope: EncryptedEnvelope,
    aad: Uint8Array,
  ): Promise<Uint8Array> {
    if (envelope.envelopeType !== DEV_ENVELOPE_TYPE) {
      throw new Error(`Unsupported envelope type ${envelope.envelopeType}`);
    }
    if (envelope.ciphertext.length < IV_LENGTH + GCM_TAG_LENGTH) {
      throw new Error('Ciphertext is too short');
    }
    const store = this.getStore();
    const keyBytes = await requireValue(
      store,
      sessionKey(remoteDeviceId),
      `session key for ${remoteDeviceId}`,
    );
    const key = await crypto.subtle.importKey(
      'raw',
      new Uint8Array(keyBytes),
      { name: 'AES-GCM' },
      false,
      ['decrypt'],
    );

    let decrypted: ArrayBuffer;
    try {
      decrypted = await crypto.subtle.decrypt(
        {
          name: 'AES-GCM',
          iv: new Uint8Array(envelope.ciphertext.subarray(0, IV_LENGTH)),
          additionalData: new Uint8Array(aad),
        },
        key,
        new Uint8Array(envelope.ciphertext.subarray(IV_LENGTH)),
      );
    } catch (cause) {
      throw new Error('AES-GCM decryption failed (bad key, AAD, or ciphertext)', { cause });
    }
    return unpadPlaintext(new Uint8Array(decrypted));
  }

  safetyNumber(localIdentity: Uint8Array, remoteIdentity: Uint8Array): string {
    return computeSafetyNumber(localIdentity, remoteIdentity);
  }

  private getStore(): SecureKeyStore {
    if (this.store === null) {
      throw new Error('DevStaticEcdhEngine.init() must be called before use');
    }
    return this.store;
  }

  private async getLocalDeviceId(): Promise<string> {
    return utf8Decode(await requireValue(this.getStore(), DEVICE_ID_STORE_KEY, 'local device id'));
  }

  private async createSignedPreKey(): Promise<DeviceKeyMaterial['signedPreKey']> {
    const store = this.getStore();
    const signingPrivate = await requireValue(
      store,
      SIGNING_PRIVATE_KEY,
      'identity signing private key',
    );
    const { secretKey, publicKey } = p256.keygen();
    // ECDSA-P256 signature by a separate identity signing key over the signed prekey public bytes.
    const signature = p256.sign(publicKey, signingPrivate);
    const id = randomPositiveId();
    await store.put(SIGNED_PREKEY_PRIVATE, secretKey);
    await store.put(SIGNED_PREKEY_ID, uint32ToBytes(id));
    return { id, publicKey, signature };
  }

  private async createOneTimePreKeys(
    count: number,
  ): Promise<{ id: number; publicKey: Uint8Array }[]> {
    const store = this.getStore();
    const counter = await store.get(ONETIME_NEXT_ID_KEY);
    let nextId = counter === null ? 1 : bytesToUint32(counter);
    const keys: { id: number; publicKey: Uint8Array }[] = [];
    for (let i = 0; i < count; i += 1) {
      const { secretKey, publicKey } = p256.keygen();
      const id = nextId;
      nextId += 1;
      await store.put(onetimePrivateKey(id), secretKey);
      keys.push({ id, publicKey });
    }
    await store.put(ONETIME_NEXT_ID_KEY, uint32ToBytes(nextId));
    return keys;
  }
}
