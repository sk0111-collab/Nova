'use client';

import { useEffect, useState } from 'react';
import type { Post } from '@nova/api-client';
import { loadAuthors, type AuthorInfo } from './authors';
import { PostCard } from './post-card';

interface PostFeedProps {
  posts: Post[];
  nextCursor: string | null;
  loadingMore?: boolean;
  emptyLabel?: string;
  onMore(cursor: string): void;
  onDeleted(id: string): void;
}

export function PostFeed({
  posts,
  nextCursor,
  loadingMore = false,
  emptyLabel = 'No posts yet.',
  onMore,
  onDeleted,
}: PostFeedProps) {
  const [authors, setAuthors] = useState<Record<string, AuthorInfo>>({});

  useEffect(() => {
    let active = true;
    if (posts.length === 0) {
      setAuthors({});
      return () => {
        active = false;
      };
    }
    void loadAuthors(posts).then((loaded) => {
      if (active) {
        setAuthors(loaded);
      }
    });
    return () => {
      active = false;
    };
  }, [posts]);

  if (posts.length === 0) {
    return <p className="social-empty">{emptyLabel}</p>;
  }

  return (
    <div className="post-feed">
      {posts.map((post) => (
        <PostCard
          key={post.id}
          post={post}
          author={authors[post.author_id]}
          onDeleted={onDeleted}
        />
      ))}
      {nextCursor !== null ? (
        <button
          className="btn btn-secondary social-load-more"
          type="button"
          disabled={loadingMore}
          onClick={() => onMore(nextCursor)}
        >
          {loadingMore ? 'Loading…' : 'Load more'}
        </button>
      ) : null}
    </div>
  );
}
