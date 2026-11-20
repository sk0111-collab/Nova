import {
  ApiError,
  type ApiClient,
  type BundlesResponse,
  type Conversation,
} from '@nova/api-client';
import { describe, expect, it, vi } from 'vitest';
import { sendTextMessage, type SendDependencies } from './send';

function bundle(deviceId: string, identityKey: string): BundlesResponse {
  return {
    user_id: 'user',
    devices: [
      {
        device_id: deviceId,
        registration_id: 1,
        identity_key: identityKey,
        signed_prekey: { id: 1, public_key: 'cA==', signature: 'cA==' },
        one_time_prekey: { id: 2, public_key: 'cA==' },
      },
    ],
  };
}

const conversation: Conversation = {
  id: 'conv-1',
  type: 'direct',
  name: null,
  members: [
    { user_id: 'alice', username: 'alice', display_name: 'Alice', avatar_url: null },
    { user_id: 'bob', username: 'bob', display_name: 'Bob', avatar_url: null },
  ],
  last_message_at: null,
  unread_count: 0,
};

function mismatch(missing: string[], extra: string[]): ApiError {
  return new ApiError(409, 'device_mismatch', 'Recipient devices changed', {
    missing_devices: missing,
    extra_devices: extra,
  });
}

interface Harness {
  deps: SendDependencies;
  bundles: ReturnType<typeof vi.fn>;
  sendMessage: ReturnType<typeof vi.fn>;
  encrypt: ReturnType<typeof vi.fn>;
  establish: ReturnType<typeof vi.fn>;
  hasSession: ReturnType<typeof vi.fn>;
  observeDevices: ReturnType<typeof vi.fn>;
}

function harness(
  options: {
    bundlesByUser?: Record<string, BundlesResponse>;
    sendErrorOnce?: ApiError;
    secondSendError?: ApiError;
  } = {},
): Harness {
  const bundlesByUser = options.bundlesByUser ?? {
    alice: bundle('device-alice', 'YWxpY2U='),
    bob: bundle('device-bob', 'Ym9i'),
  };
  const encrypt = vi.fn(async (_deviceId: string, _plain: Uint8Array, aad: Uint8Array) => ({
    envelopeType: 3,
    ciphertext: new Uint8Array([1, 2, 3]),
    aad: new TextDecoder().decode(aad),
  }));
  const establish = vi.fn(async () => undefined);
  const hasSession = vi.fn(async () => true);
  const bundles = vi.fn(async (userId: string) => {
    const found = bundlesByUser[userId];
    if (found === undefined) {
      throw new Error(`No bundle for ${userId}`);
    }
    return found;
  });
  const observeDevices = vi.fn(async () => [] as string[]);
  let sendCount = 0;
  const sendMessage = vi.fn(async () => {
    sendCount += 1;
    if (sendCount === 1 && options.sendErrorOnce) {
      throw options.sendErrorOnce;
    }
    if (sendCount === 2 && options.secondSendError) {
      throw options.secondSendError;
    }
    return { message_id: 'server-1', created_at: '2026-01-01T00:00:00Z' };
  });

  return {
    bundles,
    sendMessage,
    encrypt,
    establish,
    hasSession,
    observeDevices,
    deps: {
      api: { bundles, sendMessage } as unknown as Pick<ApiClient, 'bundles' | 'sendMessage'>,
      getCrypto: (async () => ({
        engine: {
          hasSession,
          establishSession: establish,
          encrypt,
        },
      })) as unknown as SendDependencies['getCrypto'],
      observeDevices: observeDevices as unknown as SendDependencies['observeDevices'],
      newId: () => 'client-1',
    },
  };
}

const params = {
  conversation,
  text: 'hello',
  localDeviceId: 'device-alice',
  currentUserId: 'alice',
};

describe('sendTextMessage', () => {
  it("encrypts for other members and the caller's other devices with device-specific AAD", async () => {
    const h = harness({
      bundlesByUser: {
        alice: {
          user_id: 'alice',
          devices: [
            ...bundle('device-alice', 'YWxpY2U=').devices,
            ...bundle('device-alice-web2', 'YWxpY2Uy').devices,
          ],
        },
        bob: bundle('device-bob', 'Ym9i'),
      },
    });

    const result = await sendTextMessage(params, h.deps);

    expect(result).toEqual({
      messageId: 'server-1',
      createdAt: '2026-01-01T00:00:00Z',
      clientMessageId: 'client-1',
    });
    expect(h.hasSession).toHaveBeenCalledTimes(2);
    expect(h.encrypt.mock.calls.map((call) => call[0])).toEqual([
      'device-alice-web2',
      'device-bob',
    ]);
    expect(
      h.encrypt.mock.calls.map((call) => call[2] && new TextDecoder().decode(call[2])),
    ).toEqual(['device-alice>device-alice-web2', 'device-alice>device-bob']);
    expect(h.sendMessage).toHaveBeenCalledWith({
      conversation_id: 'conv-1',
      sender_device_id: 'device-alice',
      client_message_id: 'client-1',
      envelopes: [
        {
          recipient_device_id: 'device-alice-web2',
          envelope_type: 3,
          ciphertext: 'AQID',
        },
        {
          recipient_device_id: 'device-bob',
          envelope_type: 3,
          ciphertext: 'AQID',
        },
      ],
    });
  });

  it('observes contact bundles for new devices but skips the caller', async () => {
    const h = harness({
      bundlesByUser: {
        alice: {
          user_id: 'alice',
          devices: [
            ...bundle('device-alice', 'YWxpY2U=').devices,
            ...bundle('device-alice-web2', 'YWxpY2Uy').devices,
          ],
        },
        bob: bundle('device-bob', 'Ym9i'),
      },
    });

    await sendTextMessage(params, h.deps);

    expect(h.observeDevices).toHaveBeenCalledTimes(1);
    expect(h.observeDevices).toHaveBeenCalledWith(
      expect.objectContaining({
        userId: 'bob',
        currentUserId: 'alice',
        displayName: 'Bob',
        conversationId: 'conv-1',
        devices: expect.arrayContaining([
          expect.objectContaining({ device_id: 'device-bob', identity_key: 'Ym9i' }),
        ]),
      }),
    );
  });

  it('establishes a session when one is missing', async () => {
    const h = harness();
    h.hasSession.mockResolvedValue(false);

    await sendTextMessage(params, h.deps);

    expect(h.establish).toHaveBeenCalledTimes(1);
    expect(h.establish.mock.calls[0]?.[0]).toMatchObject({ deviceId: 'device-bob' });
  });

  it('rebuilds on device_mismatch: adds missing devices and drops extra ones', async () => {
    const h = harness({
      sendErrorOnce: mismatch(['device-bob-new'], ['device-bob']),
      bundlesByUser: {
        alice: bundle('device-alice', 'YWxpY2U='),
        bob: {
          user_id: 'bob',
          devices: [
            ...bundle('device-bob', 'Ym9i').devices,
            ...bundle('device-bob-new', 'bmV3').devices,
          ],
        },
      },
    });

    await sendTextMessage(params, h.deps);

    expect(h.bundles).toHaveBeenCalledTimes(4); // two users, fetched again after mismatch
    expect(h.sendMessage).toHaveBeenCalledTimes(2);
    const secondCall = h.sendMessage.mock.calls[1]?.[0] as {
      envelopes: { recipient_device_id: string }[];
    };
    expect(secondCall.envelopes.map((item) => item.recipient_device_id)).toEqual([
      'device-bob-new',
    ]);
  });

  it('gives up after three device_mismatch responses', async () => {
    const h = harness({ sendErrorOnce: mismatch([], []) });
    h.sendMessage.mockRejectedValue(mismatch([], []));

    await expect(sendTextMessage(params, h.deps)).rejects.toThrow(/after 3 attempts/);
    expect(h.sendMessage).toHaveBeenCalledTimes(3);
  });

  it('propagates non-mismatch errors without retrying', async () => {
    const h = harness({
      sendErrorOnce: new ApiError(400, 'validation', 'bad request'),
    });

    await expect(sendTextMessage(params, h.deps)).rejects.toMatchObject({ code: 'validation' });
    expect(h.sendMessage).toHaveBeenCalledTimes(1);
  });
});
