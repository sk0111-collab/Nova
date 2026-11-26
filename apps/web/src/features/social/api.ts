import type { ApiClient, Page, Post } from '@nova/api-client';
import { api } from '@/lib/api/client';
import { asRecord, readArray, readNumber, readPage, readString } from './shape';

/** Cursor/limit options shared by every paginated social read. */
export interface PageQuery {
  cursor?: string;
  limit?: number;
}

export interface SearchUserWire {
  id: string;
  username: string;
  display_name: string;
  avatar_url: string | null;
}

export interface HashtagWire {
  tag: string;
  count: number;
}

export interface HashtagSearchResults {
  tags: HashtagWire[];
  page: Page<Post>;
}

export interface NotificationWire {
  id: string;
  type: string;
  actor_id?: string | null;
  entity_type?: string | null;
  entity_id?: string | null;
  created_at: string;
  read_at?: string | null;
  unread?: boolean;
  is_unread?: boolean;
}

export interface NotificationListWire {
  items: NotificationWire[];
  next_cursor: string | null;
  unread_count: number;
}

/**
 * The API client is gaining first-class social methods in parallel with this
 * UI. Prefer them when present, but keep a typed endpoint fallback so the web
 * app builds and runs against older client builds too.
 */
type SocialApiClient = ApiClient &
  Partial<{
    homeFeed(page?: PageQuery): Promise<Page<Post> | unknown>;
    exploreFeed(page?: PageQuery): Promise<Page<Post> | unknown>;
    searchUsers(query: string): Promise<unknown>;
    searchPosts(query: string, page?: PageQuery): Promise<Page<Post> | unknown>;
    searchHashtags(tag: string, page?: PageQuery): Promise<unknown>;
    notifications(page?: PageQuery): Promise<NotificationListWire | unknown>;
    markNotificationsRead(upToId?: string): Promise<void>;
  }>;

const socialApi = api as SocialApiClient;

function queryOf(values: Record<string, string | number | undefined>): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined) {
      params.set(key, String(value));
    }
  }
  const encoded = params.toString();
  return encoded === '' ? '' : `?${encoded}`;
}

function pageQueryOf(page?: PageQuery): string {
  return queryOf({ limit: page?.limit, cursor: page?.cursor });
}

/** Accepts the documented `{items, next_cursor}` page and harmless aliases. */
export function normalizePage<T>(value: unknown): Page<T> {
  const page = readPage(value);
  return { items: page.items as T[], next_cursor: page.nextCursor };
}

export function normalizeSearchUsers(value: unknown): SearchUserWire[] {
  const record = asRecord(value);
  const raw = Array.isArray(value)
    ? value
    : readArray(record?.items ?? record?.users ?? record?.results);
  return raw.flatMap((entry): SearchUserWire[] => {
    const item = asRecord(entry);
    const id = readString(item?.id);
    if (item === null || id === null || id === '') {
      return [];
    }
    return [
      {
        id,
        username: readString(item.username) ?? '',
        display_name: readString(item.display_name) ?? 'Nova user',
        avatar_url: readString(item.avatar_url),
      },
    ];
  });
}

/**
 * Hashtag search has shipped as both a post page (Section 8.9) and a
 * `{tag, count}` result list. Render whichever shape the server returns.
 */
export function normalizeHashtagResults(value: unknown): HashtagSearchResults {
  const record = asRecord(value);
  const raw = Array.isArray(value) ? value : readArray(record?.items ?? record?.results);
  const tags = raw.flatMap((entry): HashtagWire[] => {
    const item = asRecord(entry);
    const tag = readString(item?.tag);
    if (item === null || tag === null || tag === '') {
      return [];
    }
    return [{ tag: tag.replace(/^#/, ''), count: readNumber(item.count) ?? 0 }];
  });
  if (raw.length > 0 && tags.length === raw.length) {
    return { tags, page: { items: [], next_cursor: null } };
  }
  return { tags: [], page: normalizePage<Post>(value) };
}

export function normalizeNotifications(value: unknown): NotificationListWire {
  const record = asRecord(value);
  const raw = Array.isArray(value) ? value : readArray(record?.items ?? record?.notifications);
  const meta = asRecord(record?.meta);
  const items = raw.flatMap((entry): NotificationWire[] => {
    const item = asRecord(entry);
    const id = readString(item?.id);
    if (item === null || id === null || id === '') {
      return [];
    }
    return [
      {
        id,
        type: readString(item.type) ?? 'notification',
        actor_id: readString(item.actor_id),
        entity_type: readString(item.entity_type),
        entity_id: readString(item.entity_id),
        created_at: readString(item.created_at) ?? '',
        read_at: readString(item.read_at),
        unread:
          typeof item.unread === 'boolean'
            ? item.unread
            : typeof item.is_unread === 'boolean'
              ? item.is_unread
              : readString(item.read_at) === null,
      },
    ];
  });
  const unreadCount =
    readNumber(meta?.unread_count) ??
    readNumber(record?.unread_count) ??
    items.filter((item) => item.unread).length;
  return {
    items,
    next_cursor: readString(record?.next_cursor) ?? readString(record?.nextCursor),
    unread_count: unreadCount,
  };
}

export async function loadHomeFeed(page?: PageQuery): Promise<Page<Post>> {
  const value =
    socialApi.homeFeed !== undefined
      ? await socialApi.homeFeed(page)
      : await api.request<unknown>(`/feed/home${pageQueryOf(page)}`, { auth: true });
  return normalizePage<Post>(value);
}

export async function loadExploreFeed(page?: PageQuery): Promise<Page<Post>> {
  const value =
    socialApi.exploreFeed !== undefined
      ? await socialApi.exploreFeed(page)
      : await api.request<unknown>(`/feed/explore${pageQueryOf(page)}`, { auth: true });
  return normalizePage<Post>(value);
}

export async function loadSearchUsers(query: string): Promise<SearchUserWire[]> {
  const value =
    socialApi.searchUsers !== undefined
      ? await socialApi.searchUsers(query)
      : await api.request<unknown>(`/search/users${queryOf({ q: query })}`, { auth: true });
  return normalizeSearchUsers(value);
}

export async function loadSearchPosts(query: string, page?: PageQuery): Promise<Page<Post>> {
  const value =
    socialApi.searchPosts !== undefined
      ? await socialApi.searchPosts(query, page)
      : await api.request<unknown>(`/search/posts${queryOf({ q: query, ...page })}`, {
          auth: true,
        });
  return normalizePage<Post>(value);
}

export async function loadSearchHashtags(
  tag: string,
  page?: PageQuery,
): Promise<HashtagSearchResults> {
  const cleanTag = tag.replace(/^#/, '');
  const value =
    socialApi.searchHashtags !== undefined
      ? await socialApi.searchHashtags(cleanTag, page)
      : await api.request<unknown>(
          `/search/hashtags/${encodeURIComponent(cleanTag)}${pageQueryOf(page)}`,
          { auth: true },
        );
  return normalizeHashtagResults(value);
}

export async function loadNotifications(page?: PageQuery): Promise<NotificationListWire> {
  const value =
    socialApi.notifications !== undefined
      ? await socialApi.notifications(page)
      : await api.request<unknown>(`/notifications${pageQueryOf(page)}`, { auth: true });
  return normalizeNotifications(value);
}

export async function markNotificationsRead(upToId?: string): Promise<void> {
  if (socialApi.markNotificationsRead !== undefined) {
    await socialApi.markNotificationsRead(upToId);
    return;
  }
  await api.request<void>('/notifications/read', {
    method: 'POST',
    auth: true,
    body: upToId === undefined ? {} : { up_to_id: upToId },
  });
}
