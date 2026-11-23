import type { BundlesResponse } from '@nova/api-client';
import type { E2EEEngine, PreKeyBundle } from '@nova/crypto';
import { utf8, utf8Decode } from '@nova/crypto';
import { mediaBody, parseBody, type MediaMetadata } from './message-body';
import { receiveEnvelope } from './receive';
import type { EnvelopeFrame } from '@/ws/frames';

function frame(overrides: Partial<EnvelopeFrame> = {}): EnvelopeFrame {
  return {
    type: 'envelope',
    envelope_id: 'env-1',
    message_id: 'msg-1',
    conversation_id: 'conv-1',
    sender_user_id: 'them',
    sender_device_id: 'their-phone',
    envelope_type: 3,
    ciphertext: 'Y2lwaGVydGV4dA==',
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function setup(hasSession: boolean, decryptImpl?: () => Uint8Array) {
  const established: string[] = [];
  const engine = {
    hasSession: async () => hasSession,
    establishSession: async (bundle: PreKeyBundle) => {
      established.push(bundle.deviceId);
    },
    decrypt: async (_deviceId: string, envelope: { ciphertext: Uint8Array }, aad: Uint8Array) => {
      if (decryptImpl !== undefined) {
        return decryptImpl();
      }
      return utf8(` decrypted-with-${utf8Decode(aad)}`);
    },
  } as unknown as E2EEEngine;
  const getCrypto = jest.fn(async () => ({ engine }));
  const bundles = jest.fn(async (): Promise<BundlesResponse> => ({
    user_id: 'them',
    devices: [
      {
        device_id: 'their-phone',
        registration_id: 1,
        identity_key: 'AQID',
        signed_prekey: { id: 1, public_key: 'BAUG', signature: 'BwgJ' },
        one_time_prekey: null,
      },
    ],
  }));
  const store = jest.fn<Promise<void>, [{ bodyJson: string }]>(async () => undefined);
  const markRead = jest.fn(async () => undefined);
  const emit = jest.fn();
  return { getCrypto, bundles, store, markRead, emit, established };
}

const metadata: MediaMetadata = {
  attachment_id: 'att-1',
  key: 'AAAA',
  sha256: 'BBBB',
  mime: 'image/png',
  size: 64,
  file_name: 'photo.png',
};

describe('receiveEnvelope', () => {
  it('establishes a session from the bundle, decrypts, persists and emits', async () => {
    const fake = setup(false);

    await receiveEnvelope(frame(), 'my-phone', {
      getCrypto: fake.getCrypto,
      bundles: fake.bundles,
      store: fake.store,
      markRead: fake.markRead,
      activeConversation: () => null,
      emit: fake.emit,
    });

    expect(fake.established).toEqual(['their-phone']);
    expect(fake.store).toHaveBeenCalledWith(
      expect.objectContaining({
        messageId: 'msg-1',
        ciphertext: 'Y2lwaGVydGV4dA==',
        bodyJson: expect.any(String),
      }),
    );
    const stored = fake.store.mock.calls[0]?.[0] as { bodyJson: string };
    expect(parseBody(stored.bodyJson)).toMatchObject({
      type: 'text',
      body: ' decrypted-with-their-phone>my-phone',
    });
    expect(fake.emit).toHaveBeenCalledWith({ kind: 'message', conversationId: 'conv-1' });
    expect(fake.markRead).not.toHaveBeenCalled();
  });

  it('persists a Section 11.5 media payload without wrapping it as text', async () => {
    const payload = mediaBody(metadata, 'look');
    const fake = setup(true, () => utf8(payload));

    await receiveEnvelope(frame(), 'my-phone', {
      getCrypto: fake.getCrypto,
      bundles: fake.bundles,
      store: fake.store,
      markRead: fake.markRead,
      activeConversation: () => null,
      emit: fake.emit,
    });

    const stored = fake.store.mock.calls[0]?.[0] as { bodyJson: string };
    expect(stored.bodyJson).toBe(payload);
    expect(parseBody(stored.bodyJson)).toMatchObject({
      type: 'media',
      body: 'look',
      media: metadata,
    });
  });

  it('stores a decrypt-failure placeholder so the envelope can be acked', async () => {
    const fake = setup(true, () => {
      throw new Error('bad ciphertext');
    });

    await receiveEnvelope(frame(), 'my-phone', {
      getCrypto: fake.getCrypto,
      bundles: fake.bundles,
      store: fake.store,
      markRead: fake.markRead,
      activeConversation: () => null,
      emit: fake.emit,
    });

    const stored = fake.store.mock.calls[0]?.[0] as { bodyJson: string };
    expect(parseBody(stored.bodyJson)).toMatchObject({
      type: 'system',
      body: "Couldn't decrypt this message",
    });
  });

  it('marks the message read when its conversation is on screen', async () => {
    const fake = setup(true);

    await receiveEnvelope(frame(), 'my-phone', {
      getCrypto: fake.getCrypto,
      bundles: fake.bundles,
      store: fake.store,
      markRead: fake.markRead,
      activeConversation: () => 'conv-1',
      emit: fake.emit,
    });

    expect(fake.markRead).toHaveBeenCalledWith('conv-1', 'msg-1');
  });
});
