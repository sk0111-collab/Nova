import { utf8 } from '@nova/crypto';
import { describe, expect, it, vi } from 'vitest';
import type { EnvelopeFrame } from '@/lib/ws/frames';
import { receiveEnvelope, type ReceiveDependencies } from './receive';

const frame: EnvelopeFrame = {
  type: 'envelope',
  envelope_id: 'env-1',
  message_id: 'msg-1',
  conversation_id: 'conv-1',
  sender_user_id: 'alice',
  sender_device_id: 'device-alice',
  envelope_type: 3,
  ciphertext: 'Y2lwaGVydGV4dA==',
  created_at: '2026-01-01T00:00:00Z',
};

function harness(options: { hasSession?: boolean; decryptError?: boolean; active?: string } = {}) {
  const establish = vi.fn(async () => undefined);
  const decrypt = vi.fn(async () =>
    options.decryptError ? Promise.reject(new Error('bad key')) : utf8('hello bob'),
  );
  const bundles = vi.fn(async () => ({
    user_id: 'alice',
    devices: [
      {
        device_id: 'device-alice',
        registration_id: 1,
        identity_key: 'YWxpY2U=',
        signed_prekey: { id: 1, public_key: 'cA==', signature: 'cA==' },
        one_time_prekey: null,
      },
    ],
  }));
  const store = vi.fn(async () => undefined);
  const observeDevices = vi.fn(async () => [] as string[]);
  const markRead = vi.fn(async () => undefined);
  const emit = vi.fn();
  const deps: ReceiveDependencies = {
    getCrypto: (async () => ({
      engine: {
        hasSession: vi.fn(async () => options.hasSession ?? false),
        establishSession: establish,
        decrypt,
      },
    })) as unknown as ReceiveDependencies['getCrypto'],
    bundles: bundles as unknown as ReceiveDependencies['bundles'],
    conversation: (async () => ({
      id: 'conv-1',
      type: 'direct',
      name: null,
      members: [
        {
          user_id: 'alice',
          username: 'alice',
          display_name: 'Alice',
          avatar_url: null,
        },
      ],
      last_message_at: null,
      unread_count: 0,
    })) as unknown as ReceiveDependencies['conversation'],
    store: store as unknown as ReceiveDependencies['store'],
    observeDevices: observeDevices as unknown as ReceiveDependencies['observeDevices'],
    markRead,
    activeConversation: () => options.active ?? null,
    currentUserId: () => 'bob',
    emit,
  };
  return { deps, establish, decrypt, bundles, store, observeDevices, markRead, emit };
}

describe('receiveEnvelope', () => {
  it('establishes a session from the sender bundle, decrypts, and persists plaintext', async () => {
    const h = harness({ active: 'conv-1' });

    await receiveEnvelope(frame, 'device-bob', h.deps);

    expect(h.bundles).toHaveBeenCalledWith('alice');
    expect(h.observeDevices).toHaveBeenCalledWith(
      expect.objectContaining({
        userId: 'alice',
        currentUserId: 'bob',
        displayName: 'Alice',
        conversationId: 'conv-1',
        occurredAt: frame.created_at,
      }),
    );
    expect(h.establish).toHaveBeenCalledTimes(1);
    expect(h.decrypt).toHaveBeenCalledWith(
      'device-alice',
      expect.objectContaining({ envelopeType: 3 }),
      utf8('device-alice>device-bob'),
    );
    expect(h.store).toHaveBeenCalledWith(
      expect.objectContaining({
        messageId: 'msg-1',
        bodyJson: JSON.stringify({ type: 'text', text: 'hello bob' }),
      }),
    );
    expect(h.markRead).toHaveBeenCalledWith('conv-1', 'msg-1');
    expect(h.emit).toHaveBeenCalledWith({ kind: 'message', conversationId: 'conv-1' });
  });

  it('reuses an existing session without refetching the bundle', async () => {
    const h = harness({ hasSession: true });

    await receiveEnvelope(frame, 'device-bob', h.deps);

    expect(h.bundles).not.toHaveBeenCalled();
    expect(h.establish).not.toHaveBeenCalled();
    expect(h.decrypt).toHaveBeenCalledTimes(1);
    expect(h.markRead).not.toHaveBeenCalled();
  });

  it('persists a placeholder and still acks when decryption fails', async () => {
    const h = harness({ decryptError: true, active: 'conv-1' });

    await expect(receiveEnvelope(frame, 'device-bob', h.deps)).resolves.toBeUndefined();
    expect(h.store).toHaveBeenCalledWith(
      expect.objectContaining({
        bodyJson: JSON.stringify({ type: 'system', text: "Couldn't decrypt this message" }),
      }),
    );
    expect(h.markRead).toHaveBeenCalled();
  });
});
