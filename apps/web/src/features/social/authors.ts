import type { Post } from '@nova/api-client';
import { api } from '@/lib/api/client';

export interface AuthorInfo {
  id: string;
  username: string;
  displayName: string;
  avatarUrl: string | null;
}

const authors = new Map<string, AuthorInfo>();

/** Resolves the compact author summaries that post records intentionally omit. */
export async function loadAuthors(posts: Post[]): Promise<Record<string, AuthorInfo>> {
  const ids = [...new Set(posts.map((post) => post.author_id))];
  const unknownIds = ids.filter((id) => !authors.has(id));
  await Promise.all(
    unknownIds.map(async (id) => {
      try {
        const profile = await api.profileByID(id);
        authors.set(id, {
          id,
          username: profile.username,
          displayName: profile.display_name,
          avatarUrl: profile.avatar_url || null,
        });
      } catch {
        // A blocked or unavailable author still gets a stable fallback label.
        authors.set(id, { id, username: '', displayName: 'Nova user', avatarUrl: null });
      }
    }),
  );
  return Object.fromEntries(
    ids.map((id) => [
      id,
      authors.get(id) ?? { id, username: '', displayName: 'Nova user', avatarUrl: null },
    ]),
  );
}
