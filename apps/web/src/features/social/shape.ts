/** Defensive readers for wire shapes that may carry optional metadata. */

export function errorMessage(err: unknown, fallback: string): string {
  return err instanceof Error && err.message.length > 0 ? err.message : fallback;
}

export function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

export function readString(value: unknown): string | null {
  return typeof value === 'string' ? value : null;
}

export function readNumber(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value;
  }
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value);
    if (Number.isFinite(parsed)) {
      return parsed;
    }
  }
  return null;
}

export function readArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

export function readPage(value: unknown): { items: unknown[]; nextCursor: string | null } {
  const record = asRecord(value);
  if (record === null) {
    return { items: [], nextCursor: null };
  }
  return {
    items: readArray(record.items),
    nextCursor: readString(record.next_cursor) ?? readString(record.nextCursor),
  };
}

export function readUnreadCount(value: unknown): number {
  const record = asRecord(value);
  if (record === null) {
    return 0;
  }
  const direct = readNumber(record.unread_count) ?? readNumber(record.unreadCount);
  if (direct !== null) {
    return direct;
  }
  const meta = asRecord(record.meta);
  return (meta !== null ? readNumber(meta.unread_count) : null) ?? 0;
}
