'use client';

import { useCallback, useEffect, useState } from 'react';
import Link from 'next/link';
import type { Page, Post } from '@nova/api-client';
import {
  loadExploreFeed,
  loadSearchHashtags,
  loadSearchPosts,
  loadSearchUsers,
  type HashtagSearchResults,
  type SearchUserWire,
} from './api';
import { hashtagHref } from './hashtags';
import { PostFeed } from './post-feed';
import { errorMessage } from './shape';
import { SocialShell } from './social-shell';
import { usePagedFeed } from './use-paged-feed';

export type ExploreTab = 'recent' | 'users' | 'posts' | 'hashtags';

const TABS: { id: ExploreTab; label: string }[] = [
  { id: 'recent', label: 'Recent' },
  { id: 'users', label: 'Users' },
  { id: 'posts', label: 'Posts' },
  { id: 'hashtags', label: 'Hashtags' },
];

function normalizeTab(tab: string): ExploreTab {
  return TABS.some((entry) => entry.id === tab) ? (tab as ExploreTab) : 'recent';
}

interface ExploreScreenProps {
  initialTab?: string;
  initialQuery?: string;
}

/** Explore tab: recent public posts plus server-side user/post/hashtag search. */
export function ExploreScreen({ initialTab = 'recent', initialQuery = '' }: ExploreScreenProps) {
  const [tab, setTab] = useState<ExploreTab>(() => normalizeTab(initialTab));
  const [query, setQuery] = useState(initialQuery);
  const [draft, setDraft] = useState(initialQuery);
  const [users, setUsers] = useState<SearchUserWire[]>([]);
  const [usersLoading, setUsersLoading] = useState(false);
  const [usersError, setUsersError] = useState<string | null>(null);
  const [hashtagResults, setHashtagResults] = useState<HashtagSearchResults | null>(null);

  const loadPosts = useCallback(
    (cursor?: string): Promise<Page<Post>> => {
      const page = cursor === undefined ? undefined : { cursor };
      if (tab === 'recent') {
        return loadExploreFeed(page);
      }
      const term = query.trim();
      if (term === '') {
        return Promise.resolve({ items: [], next_cursor: null });
      }
      if (tab === 'hashtags') {
        if (cursor === undefined) {
          setHashtagResults(null);
        }
        return loadSearchHashtags(term, page).then((results) => {
          setHashtagResults(results);
          return results.page;
        });
      }
      return loadSearchPosts(term, page);
    },
    [query, tab],
  );
  const feed = usePagedFeed(loadPosts);

  useEffect(() => {
    if (tab !== 'users' || query.trim() === '') {
      setUsers([]);
      setUsersLoading(false);
      setUsersError(null);
      return;
    }
    let active = true;
    setUsersLoading(true);
    setUsersError(null);
    void loadSearchUsers(query.trim())
      .then((results) => {
        if (active) {
          setUsers(results);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          setUsers([]);
          setUsersError(errorMessage(err, 'Unable to search users.'));
        }
      })
      .finally(() => {
        if (active) {
          setUsersLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [query, tab]);

  const searchable = tab !== 'recent';

  return (
    <SocialShell title="Explore" lede="Discover public posts and people on Nova.">
      <div data-testid="explore-page">
        <div className="search-tabs" role="tablist" aria-label="Explore sections">
          {TABS.map((entry) => (
            <button
              key={entry.id}
              className="btn btn-secondary"
              type="button"
              role="tab"
              aria-selected={tab === entry.id}
              data-testid={`search-tab-${entry.id}`}
              onClick={() => setTab(entry.id)}
            >
              {entry.label}
            </button>
          ))}
        </div>

        {searchable ? (
          <form
            className="search-form"
            role="search"
            onSubmit={(event) => {
              event.preventDefault();
              setQuery(draft.trim());
            }}
          >
            <div className="field">
              <label htmlFor="explore-search">Search</label>
              <input
                id="explore-search"
                data-testid="search-input"
                value={draft}
                maxLength={200}
                placeholder={tab === 'hashtags' ? 'Hashtag, with or without #' : 'Search Nova'}
                onChange={(event) => setDraft(event.target.value)}
              />
            </div>
            <button className="btn" type="submit" data-testid="search-submit">
              Search
            </button>
          </form>
        ) : null}

        {tab === 'users' ? (
          <section className="search-results" aria-label="User results">
            {usersError !== null ? (
              <p className="form-error" role="alert">
                {usersError}
              </p>
            ) : null}
            {usersLoading ? <p className="social-empty">Searching…</p> : null}
            {!usersLoading && query.trim() === '' ? (
              <p className="social-empty">Enter a name or username to find people.</p>
            ) : null}
            {!usersLoading && users.length === 0 && query.trim() !== '' ? (
              <p className="social-empty">No people found.</p>
            ) : null}
            <ul className="user-results">
              {users.map((user) => (
                <li key={user.id} className="card user-result" data-testid="user-result">
                  <Link href={`/app/profile/${encodeURIComponent(user.username)}`}>
                    <strong>{user.display_name || user.username}</strong>
                    <span>@{user.username}</span>
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        ) : tab === 'hashtags' ? (
          <section className="search-results" aria-label="Hashtag results">
            {feed.error !== null ? (
              <p className="form-error" role="alert">
                {feed.error}
              </p>
            ) : null}
            {feed.loading ? <p className="social-empty">Searching hashtags…</p> : null}
            {hashtagResults !== null && hashtagResults.tags.length > 0 ? (
              <ul className="hashtag-results">
                {hashtagResults.tags.map((hashtag) => (
                  <li key={hashtag.tag} className="card user-result" data-testid="hashtag-result">
                    <Link href={hashtagHref(hashtag.tag)}>
                      <strong>#{hashtag.tag}</strong>
                      <span>
                        {hashtag.count} public post{hashtag.count === 1 ? '' : 's'}
                      </span>
                    </Link>
                  </li>
                ))}
              </ul>
            ) : null}
            {!feed.loading && feed.items.length > 0 ? (
              <PostFeed
                posts={feed.items}
                nextCursor={feed.nextCursor}
                loadingMore={feed.loadingMore}
                emptyLabel="No posts found."
                onMore={() => void feed.loadMore()}
                onDeleted={() => void feed.reload()}
              />
            ) : null}
            {!feed.loading &&
            (hashtagResults?.tags.length ?? 0) === 0 &&
            feed.items.length === 0 ? (
              <p className="social-empty">
                {query.trim() === '' ? 'Enter a hashtag to search.' : 'No hashtags found.'}
              </p>
            ) : null}
          </section>
        ) : (
          <section className="search-results" aria-label="Post results">
            {feed.error !== null ? (
              <p className="form-error" role="alert">
                {feed.error}
              </p>
            ) : null}
            {feed.loading ? <p className="social-empty">Loading posts…</p> : null}
            {!feed.loading ? (
              <PostFeed
                posts={feed.items}
                nextCursor={feed.nextCursor}
                loadingMore={feed.loadingMore}
                emptyLabel={
                  searchable && query.trim() === ''
                    ? 'Enter a search term to see results.'
                    : 'No posts found.'
                }
                onMore={() => void feed.loadMore()}
                onDeleted={() => void feed.reload()}
              />
            ) : null}
          </section>
        )}
      </div>
    </SocialShell>
  );
}
