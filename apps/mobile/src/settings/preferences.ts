import * as SecureStore from 'expo-secure-store';

export const HIDE_PREVIEWS_KEY = 'app:hide_message_previews';

/** Non-secret local preferences; SecureStore keeps them off plain AsyncStorage. */
export interface SettingsStore {
  get(key: string): Promise<string | null>;
  set(key: string, value: string): Promise<void>;
}

const secureSettingsStore: SettingsStore = {
  get: (key) => SecureStore.getItemAsync(key),
  set: (key, value) => SecureStore.setItemAsync(key, value),
};

export interface Preferences {
  hidePreviews(): Promise<boolean>;
  setHidePreviews(enabled: boolean): Promise<void>;
}

export function createPreferences(store: SettingsStore): Preferences {
  return {
    async hidePreviews() {
      return (await store.get(HIDE_PREVIEWS_KEY)) === '1';
    },
    async setHidePreviews(enabled) {
      await store.set(HIDE_PREVIEWS_KEY, enabled ? '1' : '0');
    },
  };
}

export const preferences = createPreferences(secureSettingsStore);
