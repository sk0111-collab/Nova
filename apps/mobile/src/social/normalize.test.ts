import type { Post } from '@nova/api-client';
import {
  normalizeNotifications,
  normalizePage,
  normalizePostPage,
  normalizeSearchUsers,
  normalizeStoryFeed,
  normalizeStoryViews,
} from './normalize';

describe('social wire normalizers', () => {
  it('keeps cursor pagination fields', () => {
    expect(normalizePage({ items: [1, 2], next_cursor: 'abc' })).toEqual({
      items: [1, 2],
      next_cursor: 'abc',
    });
    expect(normalizePage({ items: [], next_cursor: null }).next_cursor).toBeNull();
  });

  it('keeps hashtag search results as full Post pages', () => {
    const posts: Post[] = [
      {
        id: 'p1',
        author_id: 'u1',
        body: '#nova first',
        visibility: 'public',
        media: [],
        hashtags: ['nova'],
        like_count: 1,
        comment_count: 0,
        created_at: '2026-01-01',
      },
      {
        id: 'p2',
        author_id: 'u2',
        body: '#nova second',
        visibility: 'public',
        media: [],
        hashtags: ['nova'],
        like_count: 2,
        comment_count: 1,
        created_at: '2026-01-02',
      },
    ];

    expect(normalizePostPage({ items: posts, next_cursor: 'cursor-2' })).toEqual({
      items: posts,
      next_cursor: 'cursor-2',
    });
    expect(normalizePostPage({ items: [posts[1]], next_cursor: null }).items[0]?.id).toBe('p2');
  });

  it('groups stories and marks viewed rows', () => {
    const groups = normalizeStoryFeed({
      groups: [
        {
          author_id: 'user-1',
          display_name: 'Ada',
          username: 'ada',
          stories: [
            { id: 's1', storage_key: 'media/a.jpg', kind: 'image', viewed: true },
            { id: 's2', storage_key: 'media/b.jpg', kind: 'image', viewed: false },
          ],
        },
      ],
    });
    expect(groups).toHaveLength(1);
    expect(groups[0]?.authorId).toBe('user-1');
    expect(groups[0]?.displayName).toBe('Ada');
    expect(groups[0]?.stories.map((story) => story.id)).toEqual(['s1', 's2']);
    expect(groups[0]?.viewed).toBe(false);
  });

  it('groups a flat story list by author id', () => {
    const groups = normalizeStoryFeed([
      { id: 's1', author_id: 'u1', storage_key: 'a' },
      { id: 's2', author_id: 'u2', storage_key: 'b' },
      { id: 's3', author_id: 'u1', storage_key: 'c' },
    ]);
    expect(groups.map((group) => group.stories.length)).toEqual([2, 1]);
    expect(groups[0]?.stories.map((story) => story.id)).toEqual(['s1', 's3']);
  });

  it('reads unread count from notification meta', () => {
    const result = normalizeNotifications({
      items: [
        { id: 'n1', type: 'like', actor_id: 'u2', created_at: 'now' },
        { id: 'n2', type: 'follow', actor_id: 'u3', read_at: 'then' },
      ],
      meta: { unread_count: 1 },
      next_cursor: null,
    });
    expect(result.unreadCount).toBe(1);
    expect(result.items[0]?.label).toBe('Liked your post');
    expect(result.items[1]?.unread).toBe(false);
  });

  it('normalizes search users and story viewers', () => {
    expect(
      normalizeSearchUsers({
        items: [{ id: 'u1', username: 'ada', display_name: 'Ada', avatar_url: null }],
      }),
    ).toEqual([{ id: 'u1', username: 'ada', displayName: 'Ada', avatarUrl: null }]);
    expect(normalizeStoryViews({ items: [{ viewer_id: 'u2', viewed_at: '2026-01-01' }] })).toEqual([
      { id: 'u2', viewerId: 'u2', viewedAt: '2026-01-01' },
    ]);
  });
});
