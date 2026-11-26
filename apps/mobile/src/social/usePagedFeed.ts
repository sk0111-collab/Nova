import { useCallback, useEffect, useRef, useState } from 'react';
import type { Page } from '@nova/api-client';
import { errorMessage, normalizePage } from './normalize';

export interface PagedFeed<T> {
  items: T[];
  hasMore: boolean;
  loading: boolean;
  loadingMore: boolean;
  error: string | null;
  reload(): Promise<void>;
  loadMore(): Promise<void>;
}

/** Cursor pagination shared by home, explore, search, and profile feeds. */
export function usePagedFeed<T>(load: (cursor?: string) => Promise<Page<T>>): PagedFeed<T> {
  const [items, setItems] = useState<T[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const cursorRef = useRef<string | undefined>(undefined);
  const busyRef = useRef(false);

  const reload = useCallback(async () => {
    busyRef.current = true;
    setLoading(true);
    setError(null);
    cursorRef.current = undefined;
    try {
      const page = normalizePage<T>(await load(undefined));
      setItems(page.items);
      cursorRef.current = page.next_cursor ?? undefined;
      setNextCursor(page.next_cursor);
    } catch (err) {
      setItems([]);
      setNextCursor(null);
      setError(errorMessage(err, 'Unable to load this feed.'));
    } finally {
      setLoading(false);
      busyRef.current = false;
    }
  }, [load]);

  const loadMore = useCallback(async () => {
    if (busyRef.current || cursorRef.current === undefined) {
      return;
    }
    busyRef.current = true;
    setLoadingMore(true);
    setError(null);
    const requested = cursorRef.current;
    try {
      const page = normalizePage<T>(await load(requested));
      setItems((current) => [...current, ...page.items]);
      cursorRef.current = page.next_cursor ?? undefined;
      setNextCursor(page.next_cursor);
    } catch (err) {
      setError(errorMessage(err, 'Unable to load more posts.'));
    } finally {
      setLoadingMore(false);
      busyRef.current = false;
    }
  }, [load]);

  useEffect(() => {
    void reload();
  }, [reload]);

  return {
    items,
    hasMore: nextCursor !== null,
    loading,
    loadingMore,
    error,
    reload,
    loadMore,
  };
}
