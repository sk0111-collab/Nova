/** Public key material returned by `generateDeviceKeys()`; only the public parts go to the server. */
export interface DeviceKeyMaterial {
  registrationId: number;
  identityKey: Uint8Array; // public
  signedPreKey: { id: number; publicKey: Uint8Array; signature: Uint8Array };
  oneTimePreKeys: { id: number; publicKey: Uint8Array }[];
}

/** Public bundle fetched from the server for a remote device. */
export interface PreKeyBundle {
  deviceId: string;
  registrationId: number;
  identityKey: Uint8Array;
  signedPreKey: { id: number; publicKey: Uint8Array; signature: Uint8Array };
  oneTimePreKey: { id: number; publicKey: Uint8Array } | null;
}

/** Opaque ciphertext envelope stored by the server and delivered to recipients. */
export interface EncryptedEnvelope {
  envelopeType: number;
  ciphertext: Uint8Array;
}

/** End-to-end encryption engine. `signal` is reserved for the production (P12) engine. */
export interface E2EEEngine {
  readonly name: string; // 'dev-static-ecdh' | 'signal'
  readonly isProductionSafe: boolean; // false for the dev engine
  init(store: SecureKeyStore): Promise<void>;
  generateDeviceKeys(oneTimeCount: number): Promise<DeviceKeyMaterial>;
  replenishOneTimePreKeys(count: number): Promise<{ id: number; publicKey: Uint8Array }[]>;
  rotateSignedPreKey(): Promise<DeviceKeyMaterial['signedPreKey']>;
  hasSession(remoteDeviceId: string): Promise<boolean>;
  establishSession(bundle: PreKeyBundle): Promise<void>;
  encrypt(
    remoteDeviceId: string,
    plaintext: Uint8Array,
    aad: Uint8Array,
  ): Promise<EncryptedEnvelope>;
  decrypt(
    remoteDeviceId: string,
    envelope: EncryptedEnvelope,
    aad: Uint8Array,
  ): Promise<Uint8Array>;
  safetyNumber(localIdentity: Uint8Array, remoteIdentity: Uint8Array): string;
}

/** Platform-specific persistent storage for key material and session state. */
export interface SecureKeyStore {
  get(key: string): Promise<Uint8Array | null>;
  put(key: string, value: Uint8Array): Promise<void>;
  delete(key: string): Promise<void>;
}
