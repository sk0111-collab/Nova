import { DevStaticEcdhEngine, type E2EEEngine } from '@nova/crypto';
import { IndexedDbSecureKeyStore } from '@/lib/db/keystore';

/** One-time prekeys uploaded on first registration (API allows 1..100). */
export const ONE_TIME_PREKEY_COUNT = 20;

export interface LocalCrypto {
  engine: E2EEEngine;
  store: IndexedDbSecureKeyStore;
}

/**
 * Creates the browser's E2EE engine backed by the persistent IndexedDB store.
 * The development engine is only available in development; production crypto
 * selection is a P12 human decision and must never silently fall back to it.
 */
export async function createCryptoEngine(): Promise<LocalCrypto> {
  if (process.env.NODE_ENV === 'production') {
    throw new Error(
      'Production E2EE engine is not selected yet (P12); the development engine cannot be shipped.',
    );
  }
  const store = new IndexedDbSecureKeyStore();
  const engine = new DevStaticEcdhEngine();
  await engine.init(store);
  return { engine, store };
}
