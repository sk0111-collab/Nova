'use client';

import { useCallback, useEffect, useState } from 'react';
import type { FollowStatus, FullPublicProfile, Post, PublicProfile } from '@nova/api-client';
import { api } from '@/lib/api/client';
import { PostFeed } from './post-feed';
import { errorMessage } from './shape';
import { SocialShell } from './social-shell';
import { usePagedFeed } from './use-paged-feed';

type Profile = PublicProfile | FullPublicProfile;

function hasCounts(profile: Profile): profile is FullPublicProfile {
  return 'counts' in profile;
}

function withStatus(profile: Profile, follow_status: FollowStatus): Profile {
  return { ...profile, follow_status };
}

interface ProfileScreenProps {
  username: string;
}

/** Public/private profile with counts, follow state, block controls, and posts. */
export function ProfileScreen({ username }: ProfileScreenProps) {
  const [profile, setProfile] = useState<Profile | null>(null);
  const [blockedIds, setBlockedIds] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError(null);
    void api
      .profileByUsername(username)
      .then((result) => {
        if (active) {
          setProfile(result);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          setProfile(null);
          setError(errorMessage(err, 'Unable to load this profile.'));
        }
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [username]);

  useEffect(() => {
    let active = true;
    void api
      .blocks()
      .then((result) => {
        if (active) {
          setBlockedIds(new Set(result.items.map((entry) => entry.blocked_id)));
        }
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  const loadPosts = useCallback(
    (cursor?: string): Promise<{ items: Post[]; next_cursor: string | null }> => {
      if (profile === null) {
        return Promise.resolve({ items: [], next_cursor: null });
      }
      return api.listUserPosts(profile.id, cursor === undefined ? undefined : { cursor });
    },
    [profile],
  );
  const feed = usePagedFeed(loadPosts);

  const isSelf = profile?.follow_status === 'self';
  const isBlocked = profile !== null && blockedIds.has(profile.id);
  const full = profile !== null && hasCounts(profile);
  const postsVisible = full || profile?.follow_status === 'accepted';

  async function toggleFollow(): Promise<void> {
    if (profile === null || busy || isSelf) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      if (profile.follow_status === 'accepted' || profile.follow_status === 'pending') {
        await api.unfollowUser(profile.id);
        setProfile((current) => (current === null ? null : withStatus(current, 'none')));
      } else {
        const result = await api.followUser(profile.id);
        setProfile((current) =>
          current === null ? null : withStatus(current, result.follow_status),
        );
      }
    } catch (err) {
      setError(errorMessage(err, 'Unable to update the follow state.'));
    } finally {
      setBusy(false);
    }
  }

  async function toggleBlock(): Promise<void> {
    if (profile === null || busy || isSelf) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      if (isBlocked) {
        await api.unblockUser(profile.id);
        setBlockedIds((current) => {
          const next = new Set(current);
          next.delete(profile.id);
          return next;
        });
      } else {
        await api.blockUser(profile.id);
        setBlockedIds((current) => new Set(current).add(profile.id));
        setProfile((current) => (current === null ? null : withStatus(current, 'none')));
      }
    } catch (err) {
      setError(errorMessage(err, 'Unable to update the block state.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <SocialShell title="Profile" lede="Public profile details and posts.">
      <div data-testid="profile-page">
        {error !== null ? (
          <p className="form-error" role="alert">
            {error}
          </p>
        ) : null}
        {loading ? <p className="social-empty">Loading profile…</p> : null}
        {!loading && profile === null ? <p className="social-empty">Profile unavailable.</p> : null}

        {profile !== null ? (
          <section className="card profile-card">
            <header className="profile-header">
              {profile.avatar_url ? (
                <img className="profile-avatar" src={profile.avatar_url} alt="" />
              ) : null}
              <div>
                <h2 data-testid="profile-display-name">
                  {profile.display_name || profile.username}
                </h2>
                <p className="post-meta" data-testid="profile-username">
                  @{profile.username}
                </p>
                {full && profile.bio ? <p className="profile-bio">{profile.bio}</p> : null}
              </div>
            </header>

            {full ? (
              <dl className="profile-counts" data-testid="profile-counts">
                <div>
                  <dt>Posts</dt>
                  <dd>{profile.counts.posts}</dd>
                </div>
                <div>
                  <dt>Followers</dt>
                  <dd>{profile.counts.followers}</dd>
                </div>
                <div>
                  <dt>Following</dt>
                  <dd>{profile.counts.following}</dd>
                </div>
              </dl>
            ) : (
              <p className="private-notice" data-testid="private-notice">
                This profile is private. Follow to request access to posts and counts.
              </p>
            )}

            {!isSelf ? (
              <div className="profile-actions">
                <button
                  className="btn"
                  type="button"
                  data-testid="follow-button"
                  disabled={busy}
                  onClick={() => void toggleFollow()}
                >
                  {profile.follow_status === 'accepted'
                    ? 'Following'
                    : profile.follow_status === 'pending'
                      ? 'Request sent'
                      : profile.visibility === 'private'
                        ? 'Request to follow'
                        : 'Follow'}
                </button>
                <button
                  className="btn btn-secondary"
                  type="button"
                  data-testid="block-button"
                  disabled={busy}
                  onClick={() => void toggleBlock()}
                >
                  {isBlocked ? 'Unblock' : 'Block'}
                </button>
              </div>
            ) : null}
          </section>
        ) : null}

        <section className="profile-posts" data-testid="profile-posts" aria-label="Posts by user">
          <h2>Posts</h2>
          {profile !== null && !postsVisible ? (
            <p className="social-empty">Posts are hidden until your follow request is accepted.</p>
          ) : profile !== null ? (
            <>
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
                  emptyLabel="No posts yet."
                  onMore={() => void feed.loadMore()}
                  onDeleted={() => void feed.reload()}
                />
              ) : null}
            </>
          ) : null}
        </section>
      </div>
    </SocialShell>
  );
}
