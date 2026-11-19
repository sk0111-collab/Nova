import { create } from 'zustand';
import { NEW_DEVICE_NOTICE, consumeNewDeviceNotice, ensureDeviceRegistered } from './device';

export type DeviceStatus = 'idle' | 'registering' | 'ready' | 'error';

interface DeviceState {
  deviceId: string | null;
  status: DeviceStatus;
  notice: string | null;
  error: string | null;
  ensure(): Promise<void>;
  retry(): Promise<void>;
  dismissNotice(): void;
}

async function provision(set: (patch: Partial<DeviceState>) => void): Promise<void> {
  set({ status: 'registering', error: null });
  try {
    const result = await ensureDeviceRegistered();
    const showNotice = await consumeNewDeviceNotice(result.isNew);
    set({
      deviceId: result.deviceId,
      status: 'ready',
      notice: showNotice ? NEW_DEVICE_NOTICE : null,
    });
  } catch (err) {
    set({
      status: 'error',
      error: err instanceof Error ? err.message : 'Unable to prepare this device.',
    });
  }
}

export const useDevice = create<DeviceState>((set, get) => ({
  deviceId: null,
  status: 'idle',
  notice: null,
  error: null,

  ensure: async () => {
    const status = get().status;
    if (status === 'ready' || status === 'registering') {
      return;
    }
    await provision(set);
  },

  retry: async () => {
    await provision(set);
  },

  dismissNotice: () => set({ notice: null }),
}));
