'use client';

import { useCallback } from 'react';
import { loadHomeFeed } from './api';
import { PostFeed } from './post-feed';
import { SocialShell } from './social-shell';
import { usePagedFeed } from './use-paged-feed';

/** Authenticated home feed: followees plus the caller's own posts. */
export function FeedScreen() {
  const load = useCallback(
    (cursor?: string) => loadHomeFeed(cursor === undefined ? undefined : { cursor }),
    [],
  );
  const feed = usePagedFeed(load);

  return (
    <SocialShell title="Feed" lede="Posts from people you follow, plus your own.">
      <div data-testid="feed-page">
        {feed.error !== null ? (
          <p className="form-error" role="alert">
            {feed.error}
          </p>
        ) : null}
        {feed.loading ? <p className="social-empty">Loading feed…</p> : null}
        {!feed.loading ? (
          <PostFeed
            posts={feed.items}
            nextCursor={feed.nextCursor}
            loadingMore={feed.loadingMore}
            emptyLabel="Follow someone or create a post to start your feed."
            onMore={() => void feed.loadMore()}
            onDeleted={() => void feed.reload()}
          />
        ) : null}
      </div>
    </SocialShell>
  );
}
