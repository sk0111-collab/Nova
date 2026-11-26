import { useEffect, useState } from 'react';
import { mobileSessionApi } from '@/api/client';

export interface AuthorIdentity {
  id: string;
  displayName: string;
  username: string;
  avatarUrl: string | null;
}

/**
 * Author labels always come from a profile read or a server search result.
 * Post bodies and IDs are never rendered as if they proved an identity.
 */
const cache = new Map<string, AuthorIdentity>();

export function primeIdentity(
  user:
    | { id: string; username?: string; display_name?: string; avatar_url?: string | null }
    | null
    | undefined,
): AuthorIdentity | null {
  if (!user?.id) {
    return null;
  }
  const identity: AuthorIdentity = {
    id: user.id,
    username: user.username ?? '',
    displayName: user.display_name || user.username || 'Nova user',
    avatarUrl: user.avatar_url ?? null,
  };
  cache.set(user.id, identity);
  return identity;
}

export function cachedIdentity(id: string): AuthorIdentity | null {
  return cache.get(id) ?? null;
}

export async function loadAuthorIdentity(id: string): Promise<AuthorIdentity> {
  const cached = cache.get(id);
  if (cached) {
    return cached;
  }
  const profile = await mobileSessionApi.api.profileByID(id);
  return primeIdentity(profile) as AuthorIdentity;
}

/** Resolves a server-owned display name; falls back to a neutral label. */
export function useAuthorIdentity(id: string | null | undefined): AuthorIdentity | null {
  const [identity, setIdentity] = useState<AuthorIdentity | null>(() =>
    id ? (cache.get(id) ?? null) : null,
  );

  useEffect(() => {
    if (!id) {
      setIdentity(null);
      return;
    }
    const cached = cache.get(id);
    if (cached) {
      setIdentity(cached);
      return;
    }
    let cancelled = false;
    setIdentity(null);
    void loadAuthorIdentity(id)
      .then((resolved) => {
        if (!cancelled) {
          setIdentity(resolved);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setIdentity({ id, displayName: 'Nova user', username: '', avatarUrl: null });
        }
      });
    return () => {
      cancelled = true;
    };
  }, [id]);

  return identity;
}
