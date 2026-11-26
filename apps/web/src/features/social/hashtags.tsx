import Link from 'next/link';
import type { ReactNode } from 'react';

const HASHTAG_PATTERN = /#([A-Za-z0-9_]{1,50})/g;

/** Mirrors the server's post_hashtags extraction rule. */
export function extractHashtags(body: string): string[] {
  const tags = new Set<string>();
  for (const match of body.matchAll(HASHTAG_PATTERN)) {
    tags.add(match[1] ?? '');
  }
  return [...tags];
}

export function hashtagHref(tag: string): string {
  return `/app/explore?tab=posts&q=${encodeURIComponent(tag)}`;
}

/** Plain React text nodes only: post bodies are never treated as HTML. */
export function PostBody({ body }: { body: string }) {
  const parts: ReactNode[] = [];
  let cursor = 0;
  for (const match of body.matchAll(HASHTAG_PATTERN)) {
    const index = match.index ?? 0;
    if (index > cursor) {
      parts.push(body.slice(cursor, index));
    }
    const tag = match[1] ?? '';
    parts.push(
      <Link key={`${tag}-${index}`} data-testid="hashtag-link" href={hashtagHref(tag)}>
        #{tag}
      </Link>,
    );
    cursor = index + match[0].length;
  }
  if (cursor < body.length) {
    parts.push(body.slice(cursor));
  }
  return <p className="post-body">{parts}</p>;
}
