# @nova/crypto

Client-side E2EE primitives for Project Nova.

> **Development only:** `DevStaticEcdhEngine` logs `NOVA DEV CRYPTO ACTIVE — NOT FOR PRODUCTION`
> on `init()`. It uses static ECDH, so it has no forward secrecy and no post-compromise security.
> Production builds must reject an engine whose `isProductionSafe` is `false`.

## API

- `E2EEEngine`, `DeviceKeyMaterial`, `PreKeyBundle`, `EncryptedEnvelope`, `SecureKeyStore` —
  TypeScript interfaces (see `src/engine.ts`).
- `DevStaticEcdhEngine` — dev engine implementing the Section 11 spec:
  P-256 identity ECDH, HKDF-SHA256 session keys, AES-256-GCM envelopes (type `3`,
  `iv || ciphertext || tag`), PKCS#7-style padding to 160-byte blocks, and TOFU identity pinning.
- `safetyNumber(localIdentity, remoteIdentity)` — deterministic 12×5-digit SHA-256 safety number;
  also available as an engine method.
- `MemorySecureKeyStore` — in-memory store for tests/demos.
- `setLocalDeviceId(store, deviceId)`, `DEVICE_ID_STORE_KEY` — local device id convention.
- Encoding helpers: `utf8`, `utf8Decode`, `bytesToHex`, `hexToBytes`, `concatBytes`, `compareBytes`.

## Local device id convention

The engine interface has no device-id argument, so the local device id is read from the
`SecureKeyStore` under the reserved key `nova:device_id` (UTF-8). Call
`setLocalDeviceId(store, deviceId)` before `init()` and session setup. If the key is absent,
`init()` writes a stable fallback id derived from the first 16 bytes of SHA-256 of the local
identity public key (`nova-<hex>`), so two fresh engines can exchange messages.

Callers supply AAD as `utf8(senderDeviceId + '>' + recipientDeviceId)` to both `encrypt()` and
`decrypt()`; mismatches fail the GCM tag check.

Run `pnpm --filter @nova/crypto test` and `pnpm --filter @nova/crypto typecheck`.
