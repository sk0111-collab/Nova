import type { SecureKeyStore } from './engine';

/** In-memory `SecureKeyStore` for tests and demos (never use for real key material in production). */
export class MemorySecureKeyStore implements SecureKeyStore {
  private readonly entries = new Map<string, Uint8Array>();

  async get(key: string): Promise<Uint8Array | null> {
    const value = this.entries.get(key);
    return value === undefined ? null : new Uint8Array(value);
  }

  async put(key: string, value: Uint8Array): Promise<void> {
    this.entries.set(key, new Uint8Array(value));
  }

  async delete(key: string): Promise<void> {
    this.entries.delete(key);
  }
}
