const mockExecAsync = jest.fn<Promise<void>, [string]>(async () => {});
const mockDatabase = { execAsync: mockExecAsync };
const mockOpenDatabaseAsync = jest.fn<Promise<typeof mockDatabase>, [string]>(
  async () => mockDatabase,
);

jest.mock('expo-sqlite', () => ({
  openDatabaseAsync: (...args: Parameters<typeof mockOpenDatabaseAsync>) =>
    mockOpenDatabaseAsync(...args),
}));

import { DATABASE_NAME, openNovaDatabase } from './database';

describe('openNovaDatabase', () => {
  it('creates the Section 12.3 tables once and reuses one connection', async () => {
    const first = await openNovaDatabase();
    const second = await openNovaDatabase();

    expect(first).toBe(mockDatabase);
    expect(second).toBe(mockDatabase);
    expect(mockOpenDatabaseAsync).toHaveBeenCalledTimes(1);
    expect(mockOpenDatabaseAsync).toHaveBeenCalledWith(DATABASE_NAME);
    expect(DATABASE_NAME).toBe('nova.db');
    expect(mockExecAsync).toHaveBeenCalledTimes(1);

    const schema = mockExecAsync.mock.calls[0]?.[0] ?? '';
    expect(schema).toContain('CREATE TABLE IF NOT EXISTS messages');
    for (const column of [
      'conversation_id',
      'sender_user_id',
      'sender_device_id',
      'body_json',
      'sent_at',
      'state',
    ]) {
      expect(schema).toContain(column);
    }
    expect(schema).toContain('CREATE TABLE IF NOT EXISTS processed_envelopes');
    expect(schema).toContain('envelope_id');
    expect(schema).toContain('processed_at');
    expect(schema).toContain('CREATE TABLE IF NOT EXISTS secure_state');
  });
});
