import { openNovaDatabase } from '@/db/database';

/** Processed envelope ids are retained for 30 days (Section 10.4). */
export const DEDUPE_TTL_MS = 30 * 24 * 60 * 60 * 1000;

/** At-least-once delivery dedupe: by envelope id and by message id. */
export interface DedupeStore {
  isProcessed(envelopeId: string, messageId: string): Promise<boolean>;
  markProcessed(envelopeId: string, messageId: string): Promise<void>;
  /** Deletes records older than the TTL and returns the number removed. */
  prune(): Promise<number>;
}

/** In-memory implementation used by unit tests. */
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
    return messageAt !== undefined && !this.isExpired(messageAt);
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

/** Persistent dedupe store backed by the encrypted local SQLite database. */
export class SqliteDedupeStore implements DedupeStore {
  constructor(
    private readonly ttlMs: number = DEDUPE_TTL_MS,
    private readonly now: () => number = Date.now,
  ) {}

  async isProcessed(envelopeId: string, messageId: string): Promise<boolean> {
    const database = await openNovaDatabase();
    const cutoff = this.now() - this.ttlMs;
    const byEnvelope = await database.getFirstAsync<{ processed_at: number }>(
      'SELECT processed_at FROM processed_envelopes WHERE envelope_id = ?',
      envelopeId,
    );
    if (byEnvelope !== null && byEnvelope.processed_at > cutoff) {
      return true;
    }
    const byMessage = await database.getFirstAsync<{ id: string }>(
      'SELECT id FROM messages WHERE id = ?',
      messageId,
    );
    return byMessage !== null;
  }

  async markProcessed(envelopeId: string, messageId: string): Promise<void> {
    const database = await openNovaDatabase();
    await database.runAsync(
      'INSERT OR REPLACE INTO processed_envelopes (envelope_id, message_id, processed_at) VALUES (?, ?, ?)',
      envelopeId,
      messageId,
      this.now(),
    );
  }

  async prune(): Promise<number> {
    const database = await openNovaDatabase();
    const result = await database.runAsync(
      'DELETE FROM processed_envelopes WHERE processed_at <= ?',
      this.now() - this.ttlMs,
    );
    return result.changes;
  }
}
