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

import { REFRESH_TOKEN_KEY, secureRefreshTokenStore } from './secureStore';

describe('secureRefreshTokenStore', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('writes the refresh token with device-only, locked-device keychain access', async () => {
    await secureRefreshTokenStore.write('refresh-123');

    expect(mockSetItemAsync).toHaveBeenCalledWith(REFRESH_TOKEN_KEY, 'refresh-123', {
      keychainAccessible: 'WHEN_UNLOCKED_THIS_DEVICE_ONLY',
    });
  });

  it('reads and deletes the same key', async () => {
    await secureRefreshTokenStore.read();
    await secureRefreshTokenStore.clear();

    expect(mockGetItemAsync).toHaveBeenCalledWith(REFRESH_TOKEN_KEY);
    expect(mockDeleteItemAsync).toHaveBeenCalledWith(REFRESH_TOKEN_KEY);
  });
});
