import type { RegisterDeviceRequest } from '@nova/api-client';
import {
  DEVICE_ID_STORE_KEY,
  MemorySecureKeyStore,
  utf8Decode,
  type E2EEEngine,
} from '@nova/crypto';
import { createDeviceRegistration, DEVICE_ID_KEY } from './device';

function makeHarness(platform: 'ios' | 'android' = 'android') {
  const store = new MemorySecureKeyStore();
  const generateDeviceKeys = jest.fn(async () => ({
    registrationId: 424242,
    identityKey: new Uint8Array([1, 2, 3]),
    signedPreKey: {
      id: 7,
      publicKey: new Uint8Array([4, 5, 6]),
      signature: new Uint8Array([7, 8, 9]),
    },
    oneTimePreKeys: [{ id: 10, publicKey: new Uint8Array([11, 12]) }],
  }));
  const engine = { generateDeviceKeys } as unknown as E2EEEngine;
  const createEngine = jest.fn(async () => ({ engine }));
  const registerDevice = jest.fn<Promise<{ device_id: string }>, [RegisterDeviceRequest]>(
    async () => ({ device_id: 'nova-device-1' }),
  );
  const service = createDeviceRegistration({
    store,
    api: { registerDevice },
    createEngine,
    platform,
    deviceName: platform === 'ios' ? 'iOS device' : 'Android device',
  });
  return { store, generateDeviceKeys, createEngine, registerDevice, service };
}

describe('createDeviceRegistration', () => {
  it('returns null before registration and persists the server-issued id afterwards', async () => {
    const { store, service } = makeHarness();

    await expect(service.getLocalDeviceId()).resolves.toBeNull();
    await expect(service.ensureDeviceRegistered()).resolves.toEqual({
      deviceId: 'nova-device-1',
      isNew: true,
    });
    await expect(service.getLocalDeviceId()).resolves.toBe('nova-device-1');

    const engineId = await store.get(DEVICE_ID_STORE_KEY);
    const marker = await store.get(DEVICE_ID_KEY);
    expect(engineId === null ? null : utf8Decode(engineId)).toBe('nova-device-1');
    expect(marker === null ? null : utf8Decode(marker)).toBe('nova-device-1');
  });

  it('uploads public keys as base64 with the platform and one-time prekeys', async () => {
    const { generateDeviceKeys, registerDevice, service } = makeHarness('ios');

    await service.ensureDeviceRegistered();

    expect(generateDeviceKeys).toHaveBeenCalledWith(20);
    expect(registerDevice).toHaveBeenCalledTimes(1);
    expect(registerDevice.mock.calls[0]?.[0]).toEqual({
      name: 'iOS device',
      platform: 'ios',
      registration_id: 424242,
      identity_key: 'AQID',
      signed_prekey: { id: 7, public_key: 'BAUG', signature: 'BwgJ' },
      one_time_prekeys: [{ id: 10, public_key: 'Cww=' }],
    });
  });

  it('does not re-register on a second call (device-id dedupe)', async () => {
    const { registerDevice, service } = makeHarness();

    const first = await service.ensureDeviceRegistered();
    const second = await service.ensureDeviceRegistered();

    expect(first).toEqual({ deviceId: 'nova-device-1', isNew: true });
    expect(second).toEqual({ deviceId: 'nova-device-1', isNew: false });
    expect(registerDevice).toHaveBeenCalledTimes(1);
  });

  it('shares one in-flight registration across concurrent callers', async () => {
    const deferred: { resolve: ((value: { device_id: string }) => void) | null } = {
      resolve: null,
    };
    const { registerDevice, service } = makeHarness();
    registerDevice.mockImplementation(
      () =>
        new Promise<{ device_id: string }>((resolve) => {
          deferred.resolve = resolve;
        }),
    );

    const first = service.ensureDeviceRegistered();
    const second = service.ensureDeviceRegistered();
    await new Promise<void>((resolve) => setImmediate(resolve));
    expect(registerDevice).toHaveBeenCalledTimes(1);

    deferred.resolve?.({ device_id: 'nova-device-1' });
    await expect(Promise.all([first, second])).resolves.toEqual([
      { deviceId: 'nova-device-1', isNew: true },
      { deviceId: 'nova-device-1', isNew: true },
    ]);
  });

  it('allows a retry after a failed registration', async () => {
    const { registerDevice, service } = makeHarness();
    registerDevice
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ device_id: 'nova-device-1' });

    await expect(service.ensureDeviceRegistered()).rejects.toThrow('offline');
    await expect(service.ensureDeviceRegistered()).resolves.toEqual({
      deviceId: 'nova-device-1',
      isNew: true,
    });
    expect(registerDevice).toHaveBeenCalledTimes(2);
  });
});
