const mockGetItemAsync = jest.fn<Promise<string | null>, [string]>(async () => null);
const mockSetItemAsync = jest.fn<Promise<void>, [string, string, object?]>(async () => {});
const mockDeleteItemAsync = jest.fn<Promise<void>, [string]>(async () => {});

jest.mock('expo-secure-store', () => ({
  getItemAsync: (...args: Parameters<typeof mockGetItemAsync>) => mockGetItemAsync(...args),
  setItemAsync: (...args: Parameters<typeof mockSetItemAsync>) => mockSetItemAsync(...args),
  deleteItemAsync: (...args: Parameters<typeof mockDeleteItemAsync>) =>
    mockDeleteItemAsync(...args),
  WHEN_UNLOCKED_THIS_DEVICE_ONLY: 'WHEN_UNLOCKED_THIS_DEVICE_ONLY',
}));

import { secureKeyStore } from './keystore';

describe('secureKeyStore', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('writes key bytes as hex with device-only, locked-device keychain access', async () => {
    await secureKeyStore.put('nova:identity_private', new Uint8Array([0x00, 0x7f, 0xff]));

    expect(mockSetItemAsync).toHaveBeenCalledWith('nova:identity_private', '007fff', {
      keychainAccessible: 'WHEN_UNLOCKED_THIS_DEVICE_ONLY',
    });
  });

  it('reads back the exact bytes and returns null for missing keys', async () => {
    mockGetItemAsync.mockResolvedValueOnce('00ff10');
    await expect(secureKeyStore.get('nova:key')).resolves.toEqual(
      new Uint8Array([0x00, 0xff, 0x10]),
    );

    mockGetItemAsync.mockResolvedValueOnce(null);
    await expect(secureKeyStore.get('nova:missing')).resolves.toBeNull();
  });

  it('deletes keys from the same keystore', async () => {
    await secureKeyStore.delete('nova:key');
    expect(mockDeleteItemAsync).toHaveBeenCalledWith('nova:key');
  });
});
