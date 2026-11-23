import {
  ApiError,
  type ApiClient,
  type BundlesResponse,
  type Conversation,
} from '@nova/api-client';
import type { E2EEEngine, PreKeyBundle } from '@nova/crypto';
import { utf8Decode } from '@nova/crypto';
import type { LocalCrypto } from './crypto';
import { parseBody } from './message-body';
import { MAX_SEND_ATTEMPTS, sendTextMessage } from './send';

function bundle(deviceId: string): BundlesResponse['devices'][number] {
  return {
    device_id: deviceId,
    registration_id: 1,
    identity_key: 'AQID',
    signed_prekey: { id: 1, public_key: 'BAUG', signature: 'BwgJ' },
    one_time_prekey: null,
  };
}

function conversation(memberIds: string[]): Conversation {
  return {
    id: 'conv-1',
    type: 'direct',
    name: null,
    members: memberIds.map((id) => ({
      user_id: id,
      username: id,
      display_name: id,
      avatar_url: null,
    })),
    last_message_at: null,
    unread_count: 0,
  };
}

function setup(responses: BundlesResponse[], sendImpl?: () => unknown) {
  const established: string[] = [];
  const encrypted: { deviceId: string; aad: string; plaintext: string }[] = [];
  const engine = {
    hasSession: async () => false,
    establishSession: async (target: PreKeyBundle) => {
      established.push(target.deviceId);
    },
    encrypt: async (deviceId: string, plaintext: Uint8Array, aad: Uint8Array) => {
      encrypted.push({
        deviceId,
        aad: utf8Decode(aad),
        plaintext: utf8Decode(plaintext),
      });
      return { envelopeType: 3, ciphertext: new Uint8Array([1, 2, 3]) };
    },
  } as unknown as E2EEEngine;
  const getCrypto = jest.fn(async () => ({ engine }) as LocalCrypto);
  const bundles = jest.fn(async () => responses.shift() ?? { user_id: 'u1', devices: [] });
  const sendMessage = jest.fn(
    sendImpl ?? (async () => ({ message_id: 'server-msg-1', created_at: '2026-01-01T00:00:00Z' })),
  );
  const api = {
    bundles,
    sendMessage,
  } as unknown as Pick<ApiClient, 'bundles' | 'sendMessage'>;
  return { api, getCrypto, bundles, sendMessage, established, encrypted, newId: () => 'client-1' };
}

describe('sendTextMessage', () => {
  it('encrypts for every remote device with sender>recipient AAD and skips the local device', async () => {
    const fake = setup([
      {
        user_id: 'me',
        devices: [bundle('my-phone'), bundle('my-tablet')],
      },
      {
        user_id: 'them',
        devices: [bundle('their-phone')],
      },
    ]);

    const result = await sendTextMessage(
      {
        conversation: conversation(['me', 'them']),
        text: 'hello',
        localDeviceId: 'my-phone',
        currentUserId: 'me',
      },
      { ...fake, newId: () => 'client-1' },
    );

    expect(result).toEqual({
      messageId: 'server-msg-1',
      createdAt: '2026-01-01T00:00:00Z',
      clientMessageId: 'client-1',
    });
    expect(
      fake.encrypted.map(({ deviceId, aad, plaintext }) => ({
        deviceId,
        aad,
        body: parseBody(plaintext)?.body,
      })),
    ).toEqual([
      { deviceId: 'my-tablet', aad: 'my-phone>my-tablet', body: 'hello' },
      { deviceId: 'their-phone', aad: 'my-phone>their-phone', body: 'hello' },
    ]);
    expect(fake.sendMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        conversation_id: 'conv-1',
        sender_device_id: 'my-phone',
        client_message_id: 'client-1',
        envelopes: [
          {
            recipient_device_id: 'my-tablet',
            envelope_type: 3,
            ciphertext: 'AQID',
          },
          {
            recipient_device_id: 'their-phone',
            envelope_type: 3,
            ciphertext: 'AQID',
          },
        ],
      }),
    );
  });

  it('rebuilds on 409 device_mismatch, excluding extra devices, at most three times', async () => {
    const mismatch = () => {
      throw new ApiError(409, 'device_mismatch', 'devices changed', {
        extra_devices: ['stale-device'],
      });
    };
    const fake = setup(
      [
        { user_id: 'me', devices: [] },
        { user_id: 'them', devices: [bundle('stale-device'), bundle('fresh-device')] },
        { user_id: 'me', devices: [] },
        { user_id: 'them', devices: [bundle('stale-device'), bundle('fresh-device')] },
        { user_id: 'me', devices: [] },
        { user_id: 'them', devices: [bundle('stale-device'), bundle('fresh-device')] },
      ],
      mismatch,
    );

    await expect(
      sendTextMessage(
        {
          conversation: conversation(['me', 'them']),
          text: 'hello',
          localDeviceId: 'my-phone',
          currentUserId: 'me',
        },
        fake,
      ),
    ).rejects.toThrow(/still mismatched after 3 attempts/);

    expect(fake.sendMessage).toHaveBeenCalledTimes(MAX_SEND_ATTEMPTS);
    // The stale device is included on the first attempt only; once the server
    // reports it via extra_devices, the two rebuilds exclude it.
    expect(fake.encrypted.filter((entry) => entry.deviceId === 'stale-device')).toHaveLength(1);
    expect(fake.encrypted.filter((entry) => entry.deviceId === 'fresh-device')).toHaveLength(
      MAX_SEND_ATTEMPTS,
    );
  });

  it('propagates non-mismatch API errors without retrying', async () => {
    const fake = setup([{ user_id: 'me', devices: [] }], async () => {
      throw new ApiError(429, 'rate_limited', 'slow down');
    });
    await expect(
      sendTextMessage(
        {
          conversation: conversation(['me']),
          text: 'hello',
          localDeviceId: 'my-phone',
          currentUserId: 'me',
        },
        fake,
      ),
    ).rejects.toMatchObject({ code: 'rate_limited' });
    expect(fake.sendMessage).toHaveBeenCalledTimes(1);
  });
});
