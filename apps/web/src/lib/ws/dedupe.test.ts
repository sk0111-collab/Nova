import { describe, expect, it } from 'vitest';
import { DEDUPE_TTL_MS, MemoryDedupeStore } from './dedupe';

describe('MemoryDedupeStore', () => {
  it('deduplicates by envelope id and by message id', async () => {
    const store = new MemoryDedupeStore();
    await store.markProcessed('env-1', 'msg-1');

    expect(await store.isProcessed('env-1', 'msg-1')).toBe(true);
    // A redelivered message under a different envelope id is still a duplicate.
    expect(await store.isProcessed('env-2', 'msg-1')).toBe(true);
    expect(await store.isProcessed('env-2', 'msg-2')).toBe(false);
  });

  it('expires records after the 30-day TTL', async () => {
    let now = 1_000_000;
    const store = new MemoryDedupeStore(DEDUPE_TTL_MS, () => now);
    await store.markProcessed('env-1', 'msg-1');
    expect(await store.isProcessed('env-1', 'msg-1')).toBe(true);

    now += DEDUPE_TTL_MS + 1;
    expect(await store.isProcessed('env-1', 'msg-1')).toBe(false);
    expect(await store.isProcessed('env-9', 'msg-1')).toBe(false);
  });

  it('prunes only expired records', async () => {
    let now = 10_000;
    const store = new MemoryDedupeStore(1_000, () => now);
    await store.markProcessed('old-env', 'old-msg');
    now += 500;
    await store.markProcessed('new-env', 'new-msg');
    now += 600;

    expect(await store.prune()).toBe(2);
    expect(await store.isProcessed('old-env', 'old-msg')).toBe(false);
    expect(await store.isProcessed('new-env', 'new-msg')).toBe(true);
  });
});
