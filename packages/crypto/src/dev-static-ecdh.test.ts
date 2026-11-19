import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import type { DeviceKeyMaterial, PreKeyBundle } from './engine';
import { utf8 } from './encoding';
import { DEV_ENVELOPE_TYPE, DevStaticEcdhEngine, setLocalDeviceId } from './dev-static-ecdh';
import { MemorySecureKeyStore } from './keystore';
import { safetyNumber } from './safety-number';

function toBundle(deviceId: string, material: DeviceKeyMaterial): PreKeyBundle {
  return {
    deviceId,
    registrationId: material.registrationId,
    identityKey: material.identityKey,
    signedPreKey: material.signedPreKey,
    oneTimePreKey: material.oneTimePreKeys[0] ?? null,
  };
}

interface EnginePair {
  alice: DevStaticEcdhEngine;
  bob: DevStaticEcdhEngine;
  aliceId: string;
  bobId: string;
}

async function establishPair(): Promise<EnginePair> {
  const aliceId = 'dev-alice';
  const bobId = 'dev-bob';
  const aliceStore = new MemorySecureKeyStore();
  const bobStore = new MemorySecureKeyStore();
  await setLocalDeviceId(aliceStore, aliceId);
  await setLocalDeviceId(bobStore, bobId);

  const alice = new DevStaticEcdhEngine();
  const bob = new DevStaticEcdhEngine();
  await alice.init(aliceStore);
  await bob.init(bobStore);

  const aliceKeys = await alice.generateDeviceKeys(2);
  const bobKeys = await bob.generateDeviceKeys(2);
  await alice.establishSession(toBundle(bobId, bobKeys));
  await bob.establishSession(toBundle(aliceId, aliceKeys));

  return { alice, bob, aliceId, bobId };
}

describe('DevStaticEcdhEngine', () => {
  beforeAll(() => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  });

  afterAll(() => {
    vi.restoreAllMocks();
  });

  it('exchanges messages in both directions after establishing sessions', async () => {
    const { alice, bob, aliceId, bobId } = await establishPair();
    expect(alice.name).toBe('dev-static-ecdh');
    expect(alice.isProductionSafe).toBe(false);
    expect(await alice.hasSession(bobId)).toBe(true);
    expect(await bob.hasSession(aliceId)).toBe(true);

    const alicePlaintext = utf8('hello from Alice');
    const envelopeA = await alice.encrypt(bobId, alicePlaintext, utf8(`${aliceId}>${bobId}`));
    expect(envelopeA.envelopeType).toBe(DEV_ENVELOPE_TYPE);
    // 16-byte plaintext is padded to a full 160-byte block; iv(12) + block(160) + tag(16).
    expect(envelopeA.ciphertext.length).toBe(12 + 160 + 16);
    expect(await bob.decrypt(aliceId, envelopeA, utf8(`${aliceId}>${bobId}`))).toEqual(
      alicePlaintext,
    );

    const bobPlaintext = utf8('hello from Bob');
    const envelopeB = await bob.encrypt(aliceId, bobPlaintext, utf8(`${bobId}>${aliceId}`));
    expect(await alice.decrypt(bobId, envelopeB, utf8(`${bobId}>${aliceId}`))).toEqual(
      bobPlaintext,
    );
  });

  it('fails to decrypt tampered ciphertext', async () => {
    const { alice, bob, aliceId, bobId } = await establishPair();
    const aad = utf8(`${aliceId}>${bobId}`);
    const envelope = await alice.encrypt(bobId, utf8('do not tamper'), aad);
    const tampered = new Uint8Array(envelope.ciphertext);
    tampered[20] = (tampered[20] ?? 0) ^ 0x01;

    await expect(
      bob.decrypt(aliceId, { envelopeType: envelope.envelopeType, ciphertext: tampered }, aad),
    ).rejects.toThrow(/AES-GCM decryption failed/);
  });

  it('fails to decrypt when the AAD does not match', async () => {
    const { alice, bob, aliceId, bobId } = await establishPair();
    const envelope = await alice.encrypt(bobId, utf8('AAD matters'), utf8(`${aliceId}>${bobId}`));

    await expect(bob.decrypt(aliceId, envelope, utf8(`${aliceId}>mallory`))).rejects.toThrow(
      /AES-GCM decryption failed/,
    );
  });

  it('matches the known-answer safety number', () => {
    // Identity A = 00 01 02 ... 1f, identity B = 20 21 22 ... 3f (32 bytes each).
    const identityA = Uint8Array.from({ length: 32 }, (_, i) => i);
    const identityB = Uint8Array.from({ length: 32 }, (_, i) => i + 32);
    const expected = '65002 47532 62321 00866 48422 22733 51618 40591 40053 32719 38929 24634';
    // Expected value computed independently with node:crypto SHA-256 over sorted inputs.
    expect(safetyNumber(identityA, identityB)).toBe(expected);
    expect(safetyNumber(identityB, identityA)).toBe(expected);
    expect(new DevStaticEcdhEngine().safetyNumber(identityA, identityB)).toBe(expected);
  });
});
