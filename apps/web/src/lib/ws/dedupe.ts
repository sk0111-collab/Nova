import {
  getNovaDb,
  PROCESSED_ENVELOPES_STORE,
  type ProcessedEnvelopeRecord,
} from '@/lib/db/keystore';

/** Processed envelope ids are retained for 30 days (Section 10.4). */
export const DEDUPE_TTL_MS = 30 * 24 * 60 * 60 * 1000;

/** At-least-once delivery dedupe: by envelope id and by message id. */
export interface DedupeStore {
  isProcessed(envelopeId: string, messageId: string): Promise<boolean>;
  markProcessed(envelopeId: string, messageId: string): Promise<void>;
  /** Deletes records older than the TTL and returns the number removed. */
  prune(): Promise<number>;
}

/** In-memory implementation used by tests and as a fallback when IndexedDB is unavailable. */
export class MemoryDedupeStore implements DedupeStore {
  private readonly envelopes = new Map<string, number>();
  private readonly messages = new Map<string, number>();

  constructor(
    private readonly ttlMs: number = DEDUPE_TTL_MS,
    private readonly now: () => number = Date.now,
  ) {}

  async isProcessed(envelopeId: string, messageId: string): Promise<boolean> {
    const envelopeAt = this.envelopes.get(envelopeId);
    if (envelopeAt !== undefined && !this.isExpired(envelopeAt)) {
      return true;
    }
    const messageAt = this.messages.get(messageId);
    if (messageAt !== undefined && !this.isExpired(messageAt)) {
      return true;
    }
    return false;
  }

  async markProcessed(envelopeId: string, messageId: string): Promise<void> {
    const at = this.now();
    this.envelopes.set(envelopeId, at);
    this.messages.set(messageId, at);
  }

  async prune(): Promise<number> {
    let removed = 0;
    for (const [id, at] of this.envelopes) {
      if (this.isExpired(at)) {
        this.envelopes.delete(id);
        removed += 1;
      }
    }
    for (const [id, at] of this.messages) {
      if (this.isExpired(at)) {
        this.messages.delete(id);
        removed += 1;
      }
    }
    return removed;
  }

  private isExpired(at: number): boolean {
    return at <= this.now() - this.ttlMs;
  }
}

/** Persistent dedupe store backed by the shared IndexedDB database. */
export class IndexedDbDedupeStore implements DedupeStore {
  constructor(
    private readonly ttlMs: number = DEDUPE_TTL_MS,
    private readonly now: () => number = Date.now,
  ) {}

  async isProcessed(envelopeId: string, messageId: string): Promise<boolean> {
    const db = await getNovaDb();
    const cutoff = this.now() - this.ttlMs;
    const byEnvelope = await db.get(PROCESSED_ENVELOPES_STORE, envelopeId);
    if (byEnvelope !== undefined && byEnvelope.processedAt > cutoff) {
      return true;
    }
    const byMessage = await db.getAllFromIndex(PROCESSED_ENVELOPES_STORE, 'byMessage', messageId);
    return byMessage.some((record) => record.processedAt > cutoff);
  }

  async markProcessed(envelopeId: string, messageId: string): Promise<void> {
    const db = await getNovaDb();
    const record: ProcessedEnvelopeRecord = {
      envelopeId,
      messageId,
      processedAt: this.now(),
    };
    await db.put(PROCESSED_ENVELOPES_STORE, record);
  }

  async prune(): Promise<number> {
    const db = await getNovaDb();
    const cutoff = this.now() - this.ttlMs;
    const tx = db.transaction(PROCESSED_ENVELOPES_STORE, 'readwrite');
    let cursor = await tx.store.index('byProcessedAt').openCursor(IDBKeyRange.upperBound(cutoff));
    let removed = 0;
    while (cursor !== null) {
      await cursor.delete();
      removed += 1;
      cursor = await cursor.continue();
    }
    await tx.done;
    return removed;
  }
}
