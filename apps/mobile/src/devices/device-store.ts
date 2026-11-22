import { create } from 'zustand';
import { mobileDeviceRegistration } from './device';

export type DeviceStatus = 'idle' | 'registering' | 'ready' | 'error';

interface DeviceState {
  deviceId: string | null;
  status: DeviceStatus;
  error: string | null;
  ensure(): Promise<void>;
  retry(): Promise<void>;
}

async function provision(set: (patch: Partial<DeviceState>) => void): Promise<void> {
  set({ status: 'registering', error: null });
  try {
    const result = await mobileDeviceRegistration.ensureDeviceRegistered();
    set({ deviceId: result.deviceId, status: 'ready', error: null });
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
}));
