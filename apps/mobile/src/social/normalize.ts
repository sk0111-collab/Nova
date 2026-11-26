import type { NotificationList, Page, Post, SearchUser, Story, StoryFeed } from '@nova/api-client';

type RecordValue = Record<string, unknown>;

function asRecord(value: unknown): RecordValue | null {
  return typeof value === 'object' && value !== null ? (value as RecordValue) : null;
}

function stringField(source: RecordValue | null, keys: string[]): string | null {
  if (!source) {
    return null;
  }
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'string' && value.length > 0) {
      return value;
    }
  }
  return null;
}

function numberField(source: RecordValue | null, keys: string[]): number | null {
  if (!source) {
    return null;
  }
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'number' && Number.isFinite(value)) {
      return value;
    }
  }
  return null;
}

function boolField(source: RecordValue | null, keys: string[]): boolean | null {
  if (!source) {
    return null;
  }
  for (const key of keys) {
    const value = source[key];
    if (typeof value === 'boolean') {
      return value;
    }
  }
  return null;
}

function arrayField(source: RecordValue | null, keys: string[]): unknown[] {
  if (!source) {
    return [];
  }
  for (const key of keys) {
    const value = source[key];
    if (Array.isArray(value)) {
      return value;
    }
  }
  return [];
}

export function errorMessage(err: unknown, fallback: string): string {
  return err instanceof Error && err.message.length > 0 ? err.message : fallback;
}

/** Accepts the documented `{items, next_cursor}` page and harmless key aliases. */
export function normalizePage<T>(value: Page<T> | unknown): Page<T> {
  if (Array.isArray(value)) {
    return { items: value as T[], next_cursor: null };
  }
  const record = asRecord(value);
  const items = arrayField(record, ['items', 'posts', 'results']);
  const cursor = stringField(record, ['next_cursor', 'nextCursor']);
  return { items: items as T[], next_cursor: cursor };
}

/** Post search and hashtag search both return full `Post` pages (Section 8.9). */
export function normalizePostPage(value: Page<Post> | Post[] | unknown): Page<Post> {
  return normalizePage<Post>(value);
}

export interface StoryItem {
  id: string;
  authorId: string;
  authorName: string;
  username: string;
  avatarUrl: string | null;
  storageKey: string | null;
  url: string | null;
  kind: 'image' | 'video';
  audience: 'public' | 'followers';
  createdAt: string;
  expiresAt: string;
  viewed: boolean;
}

export interface StoryGroup {
  authorId: string;
  displayName: string;
  username: string;
  avatarUrl: string | null;
  viewed: boolean;
  stories: StoryItem[];
}

interface StoryAuthorHint {
  authorId?: string;
  displayName?: string;
  username?: string;
  avatarUrl?: string | null;
}

function storyFrom(value: unknown, hint: StoryAuthorHint = {}): StoryItem | null {
  const record = asRecord(value);
  const id = stringField(record, ['id', 'story_id', 'storyId']);
  if (!record || !id) {
    return null;
  }
  const authorId = stringField(record, ['author_id', 'authorId', 'user_id']) ?? hint.authorId ?? '';
  const kind = stringField(record, ['kind', 'media_kind']) === 'video' ? 'video' : 'image';
  const audience =
    stringField(record, ['audience', 'visibility']) === 'public' ? 'public' : 'followers';
  return {
    id,
    authorId,
    authorName:
      stringField(record, ['author_display_name', 'display_name', 'authorName']) ??
      hint.displayName ??
      'Nova user',
    username: stringField(record, ['author_username', 'username', 'handle']) ?? hint.username ?? '',
    avatarUrl: stringField(record, ['author_avatar_url', 'avatar_url']) ?? hint.avatarUrl ?? null,
    storageKey: stringField(record, ['storage_key', 'storageKey']),
    url: stringField(record, ['url', 'media_url', 'public_url', 'image_url']),
    kind,
    audience,
    createdAt: stringField(record, ['created_at', 'createdAt']) ?? '',
    expiresAt: stringField(record, ['expires_at', 'expiresAt']) ?? '',
    viewed: boolField(record, ['viewed', 'seen']) ?? false,
  };
}

function groupFrom(value: unknown): { group: StoryGroup | null; story: StoryItem | null } {
  const record = asRecord(value);
  if (!record) {
    return { group: null, story: null };
  }
  const rawStories = arrayField(record, ['stories', 'items', 'media']);
  if (rawStories.length === 0) {
    return { group: null, story: storyFrom(record) };
  }
  const authorId = stringField(record, ['author_id', 'authorId', 'user_id', 'id']) ?? '';
  const displayName =
    stringField(record, ['display_name', 'author_display_name', 'name']) ?? 'Nova user';
  const username = stringField(record, ['username', 'handle']) ?? '';
  const avatarUrl = stringField(record, ['avatar_url', 'avatarUrl']);
  const hint: StoryAuthorHint = { authorId, displayName, username, avatarUrl };
  const stories = rawStories
    .map((entry) => storyFrom(entry, hint))
    .filter((entry): entry is StoryItem => entry !== null);
  if (stories.length === 0) {
    return { group: null, story: null };
  }
  return {
    story: null,
    group: {
      authorId: stories[0]?.authorId || authorId,
      displayName,
      username,
      avatarUrl,
      viewed: stories.every((story) => story.viewed),
      stories,
    },
  };
}

/**
 * `storiesFeed()` groups stories by author. The extractor handles grouped and
 * flat responses so UI code never trusts an unverified shape from the wire.
 */
export function normalizeStoryFeed(feed: StoryFeed | Story[] | unknown): StoryGroup[] {
  const record = asRecord(feed);
  const rawEntries = Array.isArray(feed)
    ? feed
    : arrayField(record, ['groups', 'items', 'authors', 'stories', 'feed']);
  const groups: StoryGroup[] = [];
  const flatStories: StoryItem[] = [];

  for (const entry of rawEntries) {
    const { group, story } = groupFrom(entry);
    if (group) {
      groups.push(group);
    } else if (story) {
      flatStories.push(story);
    }
  }

  const byAuthor = new Map<string, StoryItem[]>();
  for (const story of flatStories) {
    const key = story.authorId || 'unknown';
    const list = byAuthor.get(key) ?? [];
    list.push(story);
    byAuthor.set(key, list);
  }
  for (const [authorId, stories] of byAuthor) {
    const first = stories[0];
    groups.push({
      authorId,
      displayName: first?.authorName ?? 'Nova user',
      username: first?.username ?? '',
      avatarUrl: first?.avatarUrl ?? null,
      viewed: stories.every((story) => story.viewed),
      stories,
    });
  }
  return groups.filter((group) => group.stories.length > 0);
}

export interface StoryViewerView {
  id: string;
  viewerId: string;
  viewedAt: string;
}

export function normalizeStoryViews(value: unknown): StoryViewerView[] {
  const record = asRecord(value);
  const raw = Array.isArray(value)
    ? value
    : arrayField(record, ['items', 'views', 'viewers', 'results']);
  return raw
    .map((entry) => {
      const item = asRecord(entry);
      const id = stringField(item, ['id', 'story_id', 'viewer_id']);
      const viewerId = stringField(item, ['viewer_id', 'viewerId', 'user_id', 'id']) ?? '';
      if (!id || !viewerId) {
        return null;
      }
      return {
        id,
        viewerId,
        viewedAt: stringField(item, ['viewed_at', 'viewedAt', 'created_at']) ?? '',
      };
    })
    .filter((entry): entry is StoryViewerView => entry !== null);
}

export interface NotificationView {
  id: string;
  type: string;
  actorId: string;
  entityType: string;
  entityId: string;
  createdAt: string;
  readAt: string;
  unread: boolean;
  label: string;
}

export function notificationLabel(type: string): string {
  switch (type) {
    case 'follow':
      return 'Started following you';
    case 'follow_request':
      return 'Asked to follow you';
    case 'like':
      return 'Liked your post';
    case 'comment':
      return 'Commented on your post';
    case 'new_device':
      return 'A new device signed in';
    case 'group_added':
      return 'Added you to a group';
    default:
      return 'New notification';
  }
}

export function normalizeNotifications(list: NotificationList | unknown): {
  items: NotificationView[];
  unreadCount: number;
} {
  const record = asRecord(list);
  const raw = Array.isArray(list)
    ? list
    : arrayField(record, ['items', 'notifications', 'results']);
  const meta = asRecord(record?.meta);
  const items = raw
    .map((entry): NotificationView | null => {
      const item = asRecord(entry);
      const id = stringField(item, ['id', 'notification_id']);
      if (!item || !id) {
        return null;
      }
      const type = stringField(item, ['type', 'kind']) ?? 'notification';
      const readAt = stringField(item, ['read_at', 'readAt']) ?? '';
      const unread = boolField(item, ['unread', 'is_unread']) ?? readAt.length === 0;
      return {
        id,
        type,
        actorId: stringField(item, ['actor_id', 'actorId']) ?? '',
        entityType: stringField(item, ['entity_type', 'target_type']) ?? '',
        entityId: stringField(item, ['entity_id', 'target_id']) ?? '',
        createdAt: stringField(item, ['created_at', 'createdAt']) ?? '',
        readAt,
        unread,
        label: notificationLabel(type),
      };
    })
    .filter((entry): entry is NotificationView => entry !== null);
  const unreadCount =
    numberField(meta, ['unread_count', 'unread']) ??
    numberField(record, ['unread_count', 'unread']) ??
    items.filter((item) => item.unread).length;
  return { items, unreadCount };
}

export interface SearchUserView {
  id: string;
  username: string;
  displayName: string;
  avatarUrl: string | null;
}

export function normalizeSearchUsers(value: SearchUser[] | unknown): SearchUserView[] {
  const record = asRecord(value);
  const raw = Array.isArray(value) ? value : arrayField(record, ['items', 'users', 'results']);
  return raw
    .map((entry) => {
      const item = asRecord(entry);
      const id = stringField(item, ['id', 'user_id']);
      if (!id) {
        return null;
      }
      return {
        id,
        username: stringField(item, ['username', 'handle']) ?? '',
        displayName: stringField(item, ['display_name', 'name']) ?? 'Nova user',
        avatarUrl: stringField(item, ['avatar_url']) ?? null,
      };
    })
    .filter((entry): entry is SearchUserView => entry !== null);
}
