import { DevStaticEcdhEngine, type E2EEEngine } from '@nova/crypto';
import { secureKeyStore } from './keystore';

/** One-time prekeys uploaded on first registration (API allows 1..100). */
export const ONE_TIME_PREKEY_COUNT = 20;

export interface LocalCrypto {
  engine: E2EEEngine;
}

/**
 * Creates the mobile E2EE engine backed by the device keystore. The development
 * engine is only available in development; a production build must never
 * silently fall back to it (Section 11.2).
 */
export async function createCryptoEngine(): Promise<LocalCrypto> {
  const engine = new DevStaticEcdhEngine();
  if (process.env.NODE_ENV === 'production' && !engine.isProductionSafe) {
    throw new Error(
      'Production E2EE engine is not selected yet (P12); the development engine cannot be shipped.',
    );
  }
  await engine.init(secureKeyStore);
  return { engine };
}
