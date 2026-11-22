interface EnvelopeRow {
  envelope_id: string;
  message_id: string;
  processed_at: number;
}

const mockEnvelopes: EnvelopeRow[] = [];
const mockMessageIds = new Set<string>();
let mockNow = 1_000_000;

jest.mock('@/db/database', () => ({
  openNovaDatabase: async () => ({
    getFirstAsync: async (sql: string, param: string) => {
      if (sql.includes('processed_envelopes')) {
        return mockEnvelopes.find((row) => row.envelope_id === param) ?? null;
      }
      return mockMessageIds.has(param) ? { id: param } : null;
    },
    runAsync: async (sql: string, ...params: unknown[]) => {
      if (sql.startsWith('INSERT')) {
        mockEnvelopes.push({
          envelope_id: params[0] as string,
          message_id: params[1] as string,
          processed_at: params[2] as number,
        });
      } else if (sql.startsWith('DELETE')) {
        const cutoff = params[0] as number;
        const kept = mockEnvelopes.filter((row) => row.processed_at > cutoff);
        const removed = mockEnvelopes.length - kept.length;
        mockEnvelopes.length = 0;
        mockEnvelopes.push(...kept);
        return { changes: removed };
      }
      return { changes: 0 };
    },
  }),
}));

import { DEDUPE_TTL_MS, MemoryDedupeStore, SqliteDedupeStore } from './dedupe';

describe('MemoryDedupeStore', () => {
  it('deduplicates by envelope id and by message id', async () => {
    const store = new MemoryDedupeStore();
    await expect(store.isProcessed('env-1', 'msg-1')).resolves.toBe(false);
    await store.markProcessed('env-1', 'msg-1');

    await expect(store.isProcessed('env-1', 'msg-2')).resolves.toBe(true);
    await expect(store.isProcessed('env-2', 'msg-1')).resolves.toBe(true);
    await expect(store.isProcessed('env-2', 'msg-2')).resolves.toBe(false);
  });

  it('expires records after the 30-day TTL and prunes them', async () => {
    let now = 1_000_000;
    const store = new MemoryDedupeStore(DEDUPE_TTL_MS, () => now);
    await store.markProcessed('env-1', 'msg-1');

    now += DEDUPE_TTL_MS - 1;
    await expect(store.isProcessed('env-1', 'msg-1')).resolves.toBe(true);
    now += 2;
    await expect(store.isProcessed('env-1', 'msg-1')).resolves.toBe(false);
    await expect(store.prune()).resolves.toBe(2);
    await expect(store.prune()).resolves.toBe(0);
  });
});

describe('SqliteDedupeStore', () => {
  beforeEach(() => {
    mockEnvelopes.length = 0;
    mockMessageIds.clear();
    mockNow = 1_000_000;
  });

  it('persists processed ids and reports stale rows on prune', async () => {
    const store = new SqliteDedupeStore(DEDUPE_TTL_MS, () => mockNow);

    await expect(store.isProcessed('env-1', 'msg-1')).resolves.toBe(false);
    await store.markProcessed('env-1', 'msg-1');
    await expect(store.isProcessed('env-1', 'msg-2')).resolves.toBe(true);

    mockNow += DEDUPE_TTL_MS + 1;
    await expect(store.prune()).resolves.toBe(1);
    expect(mockEnvelopes).toHaveLength(0);

    mockMessageIds.add('msg-9');
    await expect(store.isProcessed('env-9', 'msg-9')).resolves.toBe(true);
  });
});
