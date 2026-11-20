import { emitChatEvent } from '@/features/chat/events';
import { storeSystemMessage } from '@/lib/db/messages';
import { IndexedDbSecureKeyStore } from '@/lib/db/keystore';

const KNOWN_DEVICE_PREFIX = 'nova:known_device:';
const USER_DEVICES_PREFIX = 'nova:known_user_devices:';
const IDENTITY_WARNING_PREFIX = 'nova:identity_warning:';

/** Local record for a remote device seen on first sight (Section 11.8 TOFU). */
export interface KnownDeviceRecord {
  deviceId: string;
  userId: string;
  identityKey: string;
  firstSeenAt: string;
  verified: boolean;
}

interface StoredUserDevices {
  userId: string;
  deviceIds: string[];
}

function decode<T>(raw: string | null, fallback: T): T {
  if (raw === null) {
    return fallback;
  }
  try {
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

/** Pure diff used to spot devices added since the last observation. */
export function findNewDeviceIds(
  knownIds: readonly string[],
  observedIds: readonly string[],
): string[] {
  const known = new Set(knownIds);
  const seen = new Set<string>();
  return observedIds.filter((id) => {
    if (seen.has(id)) {
      return false;
    }
    seen.add(id);
    return !known.has(id);
  });
}

async function readUserDevices(
  store: IndexedDbSecureKeyStore,
  userId: string,
): Promise<StoredUserDevices> {
  const stored = decode<StoredUserDevices | null>(
    await store.readText(USER_DEVICES_PREFIX + userId),
    null,
  );
  if (stored === null || stored.userId !== userId || !Array.isArray(stored.deviceIds)) {
    return { userId, deviceIds: [] };
  }
  return stored;
}

export async function getKnownDevice(deviceId: string): Promise<KnownDeviceRecord | null> {
  return decode<KnownDeviceRecord | null>(
    await new IndexedDbSecureKeyStore().readText(KNOWN_DEVICE_PREFIX + deviceId),
    null,
  );
}

/** All devices currently pinned for a contact, oldest pin first. */
export async function listKnownDevices(userId: string): Promise<KnownDeviceRecord[]> {
  const store = new IndexedDbSecureKeyStore();
  const list = await readUserDevices(store, userId);
  const records = await Promise.all(
    list.deviceIds.map(async (deviceId) => {
      const record = await decode<KnownDeviceRecord | null>(
        await store.readText(KNOWN_DEVICE_PREFIX + deviceId),
        null,
      );
      return record?.userId === userId ? record : null;
    }),
  );
  return records.filter((record): record is KnownDeviceRecord => record !== null);
}

export async function isDeviceVerified(deviceId: string): Promise<boolean> {
  return (await getKnownDevice(deviceId))?.verified === true;
}

/** Persists the local "Mark as verified" flag; never sent to the server. */
export async function markDeviceVerified(deviceId: string): Promise<void> {
  const store = new IndexedDbSecureKeyStore();
  const key = KNOWN_DEVICE_PREFIX + deviceId;
  const record = decode<KnownDeviceRecord | null>(await store.readText(key), null);
  if (record === null) {
    return;
  }
  await store.writeText(key, JSON.stringify({ ...record, verified: true }));
}

/** Removes a revoked device from the local TOFU registry; history is untouched. */
export async function forgetRevokedDevice(deviceId: string): Promise<void> {
  const store = new IndexedDbSecureKeyStore();
  const record = await getKnownDevice(deviceId);
  if (record === null) {
    return;
  }
  await store.delete(KNOWN_DEVICE_PREFIX + deviceId);
  const list = await readUserDevices(store, record.userId);
  await store.writeText(
    USER_DEVICES_PREFIX + record.userId,
    JSON.stringify({
      userId: record.userId,
      deviceIds: list.deviceIds.filter((id) => id !== deviceId),
    } satisfies StoredUserDevices),
  );
}

export interface ObservedBundleDevice {
  device_id: string;
  identity_key: string;
}

/**
 * Pins any previously unseen device identity (TOFU) and, when a contact gains
 * an additional device, inserts the Section 11.8 system message and emits an
 * event so the open chat shows the safety-number screen.
 *
 * The first device for a contact only establishes the pin; it is not a "new
 * device" because there is no earlier device to compare against.
 */
export async function observeContactDevices(params: {
  userId: string;
  currentUserId: string;
  displayName: string;
  devices: readonly ObservedBundleDevice[];
  conversationId: string;
  occurredAt?: string;
}): Promise<string[]> {
  if (params.userId === params.currentUserId) {
    return [];
  }
  const store = new IndexedDbSecureKeyStore();
  const known = await readUserDevices(store, params.userId);
  const newIds = findNewDeviceIds(
    known.deviceIds,
    params.devices.map((device) => device.device_id),
  );
  if (newIds.length === 0) {
    await warnOnIdentityChanges(params, store);
    return [];
  }

  const occurredAt = params.occurredAt ?? new Date().toISOString();
  const fresh = params.devices.filter((device) => newIds.includes(device.device_id));
  for (const device of fresh) {
    const record: KnownDeviceRecord = {
      deviceId: device.device_id,
      userId: params.userId,
      identityKey: device.identity_key,
      firstSeenAt: occurredAt,
      verified: false,
    };
    await store.writeText(KNOWN_DEVICE_PREFIX + device.device_id, JSON.stringify(record));
  }
  await store.writeText(
    USER_DEVICES_PREFIX + params.userId,
    JSON.stringify({
      userId: params.userId,
      deviceIds: [...known.deviceIds, ...newIds],
    } satisfies StoredUserDevices),
  );

  // The initial pin is not a change; only later additions warrant a warning.
  if (known.deviceIds.length === 0) {
    return [];
  }

  for (const device of fresh) {
    await storeSystemMessage({
      conversationId: params.conversationId,
      senderUserId: params.userId,
      senderDeviceId: device.device_id,
      text: `${params.displayName} added a new device. Verify the safety number.`,
      occurredAt,
    });
    emitChatEvent({
      kind: 'identity-change',
      conversationId: params.conversationId,
      userId: params.userId,
      deviceId: device.device_id,
      deviceName: params.displayName,
      identityKey: device.identity_key,
    });
  }
  return newIds;
}

/** A changed pinned key is a TOFU violation; warn once without overwriting the pin. */
async function warnOnIdentityChanges(
  params: {
    userId: string;
    displayName: string;
    devices: readonly ObservedBundleDevice[];
    conversationId: string;
  },
  store: IndexedDbSecureKeyStore,
): Promise<void> {
  for (const device of params.devices) {
    const record = decode<KnownDeviceRecord | null>(
      await store.readText(KNOWN_DEVICE_PREFIX + device.device_id),
      null,
    );
    if (record === null || record.identityKey === device.identity_key) {
      continue;
    }
    const warningKey = IDENTITY_WARNING_PREFIX + device.device_id;
    if ((await store.readText(warningKey)) === '1') {
      continue;
    }
    await store.writeText(warningKey, '1');
    emitChatEvent({
      kind: 'identity-change',
      conversationId: params.conversationId,
      userId: params.userId,
      deviceId: device.device_id,
      deviceName: params.displayName,
      identityKey: record.identityKey,
    });
  }
}
