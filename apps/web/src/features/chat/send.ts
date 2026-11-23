import {
  ApiError,
  type ApiClient,
  type BundlesResponse,
  type Conversation,
} from '@nova/api-client';
import { utf8 } from '@nova/crypto';
import { observeContactDevices } from '@/features/devices/identity';
import { api } from '@/lib/api/client';
import { bytesToBase64 } from '@/lib/crypto/encoding';
import { aadFor, getCrypto, toEngineBundle } from './crypto';
import { textBody } from './message-body';

/** Section 11.7 limits device_mismatch rebuilds to three attempts. */
export const MAX_SEND_ATTEMPTS = 3;

export interface SendResult {
  messageId: string;
  createdAt: string;
  clientMessageId: string;
}

export interface SendDependencies {
  api: Pick<ApiClient, 'bundles' | 'sendMessage'>;
  getCrypto: typeof getCrypto;
  observeDevices: typeof observeContactDevices;
  newId(): string;
}

const defaultDependencies: SendDependencies = {
  api,
  getCrypto,
  observeDevices: observeContactDevices,
  newId: () => crypto.randomUUID(),
};

interface DeviceMismatchDetails {
  missing_devices?: unknown;
  extra_devices?: unknown;
}

function stringArray(value: unknown): string[] {
  return Array.isArray(value)
    ? value.filter((item): item is string => typeof item === 'string')
    : [];
}

function isDeviceMismatch(error: unknown): error is ApiError {
  return error instanceof ApiError && error.status === 409 && error.code === 'device_mismatch';
}

/**
 * Implements the Section 11.7 send algorithm: resolve each member's active
 * devices, establish a session per device, encrypt with device-specific AAD,
 * and rebuild on 409 device_mismatch (at most MAX_SEND_ATTEMPTS times).
 */
export function sendTextMessage(
  params: {
    conversation: Conversation;
    text: string;
    localDeviceId: string;
    currentUserId: string;
    clientMessageId?: string;
  },
  deps: SendDependencies = defaultDependencies,
): Promise<SendResult> {
  return sendEncryptedBody({ ...params, bodyJson: textBody(params.text) }, deps);
}

/**
 * Send an already-serialized Section 11.5 payload. Media callers build the
 * body with `mediaBody()` after uploading ciphertext; the API never sees keys.
 */
export async function sendEncryptedBody(
  params: {
    conversation: Conversation;
    bodyJson: string;
    localDeviceId: string;
    currentUserId: string;
    clientMessageId?: string;
  },
  deps: SendDependencies = defaultDependencies,
): Promise<SendResult> {
  const clientMessageId = params.clientMessageId ?? deps.newId();
  const { engine } = await deps.getCrypto();
  const plaintext = utf8(params.bodyJson);

  // The caller may be absent from the member list returned by older servers;
  // including it is required to reach the caller's own other devices.
  const memberIds = new Set(
    params.conversation.members.map((member) => member.user_id).filter(Boolean),
  );
  memberIds.add(params.currentUserId);

  const bundleCache = new Map<string, BundlesResponse>();
  const extraDevices = new Set<string>();

  // A bundle fetch is the earliest reliable place to notice that a contact has
  // another device. Observation is best-effort: it must never block sending.
  const observeBundles = async (userId: string, response: BundlesResponse): Promise<void> => {
    if (userId === params.currentUserId) {
      return;
    }
    try {
      const member = params.conversation.members.find((item) => item.user_id === userId);
      await deps.observeDevices({
        userId,
        currentUserId: params.currentUserId,
        displayName: member?.display_name || member?.username || 'Your contact',
        devices: response.devices,
        conversationId: params.conversation.id,
      });
    } catch {
      // A TOFU/system-message failure must not prevent an encrypted send.
    }
  };

  let lastMismatch: ApiError | null = null;
  for (let attempt = 0; attempt < MAX_SEND_ATTEMPTS; attempt += 1) {
    const deviceBundles = [];
    for (const userId of memberIds) {
      let response = bundleCache.get(userId);
      if (response === undefined) {
        response = await deps.api.bundles(userId);
        bundleCache.set(userId, response);
        await observeBundles(userId, response);
      }
      deviceBundles.push(...response.devices);
    }

    const targets = deviceBundles.filter(
      (device) => device.device_id !== params.localDeviceId && !extraDevices.has(device.device_id),
    );

    const envelopes = [];
    for (const target of targets) {
      if (!(await engine.hasSession(target.device_id))) {
        await engine.establishSession(toEngineBundle(target));
      }
      const encrypted = await engine.encrypt(
        target.device_id,
        plaintext,
        aadFor(params.localDeviceId, target.device_id),
      );
      envelopes.push({
        recipient_device_id: target.device_id,
        envelope_type: encrypted.envelopeType,
        ciphertext: bytesToBase64(encrypted.ciphertext),
      });
    }

    try {
      const result = await deps.api.sendMessage({
        conversation_id: params.conversation.id,
        sender_device_id: params.localDeviceId,
        client_message_id: clientMessageId,
        envelopes,
      });
      return {
        messageId: result.message_id,
        createdAt: result.created_at,
        clientMessageId,
      };
    } catch (error) {
      if (!isDeviceMismatch(error)) {
        throw error;
      }
      lastMismatch = error;
      if (attempt === MAX_SEND_ATTEMPTS - 1) {
        break;
      }
      const details = error.details as DeviceMismatchDetails | undefined;
      for (const deviceId of stringArray(details?.extra_devices)) {
        extraDevices.add(deviceId);
      }
      // Refetch bundles so newly added devices are included in the rebuild.
      bundleCache.clear();
    }
  }

  throw new Error(
    `Recipient devices still mismatched after ${MAX_SEND_ATTEMPTS} attempts: ${lastMismatch?.message ?? ''}`.trim(),
  );
}
