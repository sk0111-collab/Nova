interface StoredRow {
  key: string;
  nonce: string;
  ciphertext: string;
}

const mockRows = new Map<string, StoredRow>();
const mockKeystoreEntries = new Map<string, Uint8Array>();
let mockNonceCounter = 0;

const mockRunAsync = jest.fn<Promise<object>, [string, ...unknown[]]>(
  async (_source, key, nonce, ciphertext) => {
    mockRows.set(key as string, {
      key: key as string,
      nonce: nonce as string,
      ciphertext: ciphertext as string,
    });
    return {};
  },
);
const mockGetFirstAsync = jest.fn<Promise<StoredRow | null>, [string, string]>(
  async (_source, key) => mockRows.get(key) ?? null,
);
const mockDatabase = { runAsync: mockRunAsync, getFirstAsync: mockGetFirstAsync };

jest.mock('@/crypto/keystore', () => ({
  secureKeyStore: {
    get: async (key: string) => mockKeystoreEntries.get(key) ?? null,
    put: async (key: string, value: Uint8Array) => {
      mockKeystoreEntries.set(key, value);
    },
    delete: async (key: string) => {
      mockKeystoreEntries.delete(key);
    },
  },
}));

jest.mock('expo-crypto', () => ({
  getRandomBytes: (count: number) => {
    const bytes = new Uint8Array(count);
    if (count === 32) {
      bytes.fill(0x42);
    } else {
      mockNonceCounter += 1;
      bytes[0] = mockNonceCounter;
    }
    return bytes;
  },
}));

jest.mock('./database', () => ({
  openNovaDatabase: async () => mockDatabase,
}));

import { readSecureState, writeSecureState } from './encryptedState';

function hexToBytes(value: string): Uint8Array {
  const bytes = new Uint8Array(value.length / 2);
  for (let i = 0; i < bytes.length; i += 1) {
    bytes[i] = Number.parseInt(value.slice(i * 2, i * 2 + 2), 16);
  }
  return bytes;
}

function bytesToHex(bytes: Uint8Array): string {
  return [...bytes].map((byte) => byte.toString(16).padStart(2, '0')).join('');
}

describe('encrypted SQLite state', () => {
  beforeEach(() => {
    mockRows.clear();
    mockKeystoreEntries.clear();
    mockNonceCounter = 0;
    mockRunAsync.mockClear();
    mockGetFirstAsync.mockClear();
  });

  it('returns null when nothing has been stored', async () => {
    await expect(readSecureState('session')).resolves.toBeNull();
  });

  it('round-trips plaintext through AES-GCM ciphertext in SQLite', async () => {
    const plaintext = 'conversation cursor: 42';
    await writeSecureState('session', plaintext);

    expect(mockRows.has('session')).toBe(true);
    const row = mockRows.get('session');
    expect(row?.nonce).toHaveLength(24);
    expect(row?.ciphertext).not.toContain(plaintext);
    expect(hexToBytes(row?.ciphertext ?? '')).toHaveLength(
      new TextEncoder().encode(plaintext).length + 16,
    );
    await expect(readSecureState('session')).resolves.toBe(plaintext);
  });

  it('returns null when the ciphertext is tampered with', async () => {
    await writeSecureState('session', 'secret');
    const row = mockRows.get('session');
    expect(row).toBeDefined();
    const bytes = hexToBytes(row?.ciphertext ?? '');
    bytes[0] = (bytes[0] ?? 0) ^ 0xff;
    if (row !== undefined) {
      row.ciphertext = bytesToHex(bytes);
    }

    await expect(readSecureState('session')).resolves.toBeNull();
  });

  it('uses a fresh nonce when overwriting the same key', async () => {
    await writeSecureState('session', 'first');
    const firstNonce = mockRows.get('session')?.nonce;
    await writeSecureState('session', 'second');
    const secondNonce = mockRows.get('session')?.nonce;

    expect(secondNonce).not.toBe(firstNonce);
    await expect(readSecureState('session')).resolves.toBe('second');
  });
});
