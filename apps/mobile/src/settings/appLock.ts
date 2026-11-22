import * as LocalAuthentication from 'expo-local-authentication';
import * as SecureStore from 'expo-secure-store';

export const APP_LOCK_KEY = 'app:lock_enabled';

/** Minimal platform surfaces so the gate logic can be unit-tested without native modules. */
export interface LocalAuth {
  hasHardwareAsync(): Promise<boolean>;
  isEnrolledAsync(): Promise<boolean>;
  authenticateAsync(options?: {
    promptMessage?: string;
    cancelLabel?: string;
  }): Promise<{ success: boolean; error?: string }>;
}

export interface AppLockStore {
  read(): Promise<boolean>;
  write(enabled: boolean): Promise<void>;
}

const secureAppLockStore: AppLockStore = {
  async read() {
    return (await SecureStore.getItemAsync(APP_LOCK_KEY)) === '1';
  },
  async write(enabled) {
    await SecureStore.setItemAsync(APP_LOCK_KEY, enabled ? '1' : '0');
  },
};

export interface AppLock {
  isAvailable(): Promise<boolean>;
  isEnabled(): Promise<boolean>;
  enable(): Promise<void>;
  disable(): Promise<void>;
  unlock(): Promise<boolean>;
}

function authFailure(action: string): Error {
  return new Error(`Biometric authentication was not completed while ${action}.`);
}

/**
 * Local app lock (Section 12.3). The toggle is only persisted after a successful
 * biometric/passcode prompt, so a stray tap cannot lock the user out. Device
 * fallback remains enabled: users without biometrics can still use their PIN.
 */
export function createAppLock(auth: LocalAuth, store: AppLockStore): AppLock {
  return {
    async isAvailable() {
      return (await auth.hasHardwareAsync()) && (await auth.isEnrolledAsync());
    },
    async isEnabled() {
      return store.read();
    },
    async enable() {
      if (!(await this.isAvailable())) {
        throw new Error('This device has no enrolled biometric or passcode.');
      }
      const result = await auth.authenticateAsync({
        promptMessage: 'Confirm to enable app lock',
        cancelLabel: 'Cancel',
      });
      if (!result.success) {
        throw authFailure('enabling app lock');
      }
      await store.write(true);
    },
    async disable() {
      const result = await auth.authenticateAsync({
        promptMessage: 'Confirm to disable app lock',
        cancelLabel: 'Cancel',
      });
      if (!result.success) {
        throw authFailure('disabling app lock');
      }
      await store.write(false);
    },
    async unlock() {
      const result = await auth.authenticateAsync({
        promptMessage: 'Unlock Nova',
        cancelLabel: 'Cancel',
      });
      return result.success;
    },
  };
}

export const appLock = createAppLock(LocalAuthentication, secureAppLockStore);
