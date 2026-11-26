'use client';

import Link from 'next/link';
import { useEffect, useState } from 'react';
import type { Comment, Post } from '@nova/api-client';
import { useSession } from '@/features/auth/session';
import { ConfirmDialog } from '@/features/settings/confirm-dialog';
import { api } from '@/lib/api/client';
import type { AuthorInfo } from './authors';
import { PostBody } from './hashtags';
import { publicMediaUrl } from './media';
import { errorMessage } from './shape';

interface PostCardProps {
  post: Post;
  author: AuthorInfo | undefined;
  onDeleted?: (id: string) => void;
}

function likedKey(userId: string): string {
  return `nova-liked-posts:${userId}`;
}

function readLiked(userId: string): string[] {
  try {
    const raw = window.localStorage.getItem(likedKey(userId));
    const parsed: unknown = raw === null ? [] : JSON.parse(raw);
    return Array.isArray(parsed)
      ? parsed.filter((item): item is string => typeof item === 'string')
      : [];
  } catch {
    return [];
  }
}

export function PostCard({ post, author, onDeleted }: PostCardProps) {
  const userId = useSession((state) => state.user?.id);
  const [liked, setLiked] = useState(false);
  const [likeCount, setLikeCount] = useState(post.like_count);
  const [commentCount, setCommentCount] = useState(post.comment_count);
  const [commentsOpen, setCommentsOpen] = useState(false);
  const [comments, setComments] = useState<Comment[]>([]);
  const [commentCursor, setCommentCursor] = useState<string | null>(null);
  const [commentBody, setCommentBody] = useState('');
  const [busy, setBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (userId === undefined) {
      return;
    }
    setLiked(readLiked(userId).includes(post.id));
  }, [post.id, userId]);

  useEffect(() => {
    setLikeCount(post.like_count);
    setCommentCount(post.comment_count);
  }, [post.like_count, post.comment_count]);

  async function loadComments(cursor?: string): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      const page = await api.listComments(post.id, cursor === undefined ? undefined : { cursor });
      setComments((current) => {
        if (cursor === undefined) {
          return page.items;
        }
        const seen = new Set(current.map((comment) => comment.id));
        return [...current, ...page.items.filter((comment) => !seen.has(comment.id))];
      });
      setCommentCursor(page.next_cursor);
    } catch (err) {
      setError(errorMessage(err, 'Unable to load comments.'));
    } finally {
      setBusy(false);
    }
  }

  function toggleComments(): void {
    const next = !commentsOpen;
    setCommentsOpen(next);
    setError(null);
    if (next && comments.length === 0) {
      void loadComments();
    }
  }

  async function toggleLike(): Promise<void> {
    if (userId === undefined || busy) {
      return;
    }
    setBusy(true);
    setError(null);
    const wasLiked = liked;
    setLiked(!wasLiked);
    setLikeCount((count) => Math.max(0, count + (wasLiked ? -1 : 1)));
    try {
      if (wasLiked) {
        await api.unlikePost(post.id);
      } else {
        await api.likePost(post.id);
      }
      const stored = new Set(readLiked(userId));
      if (wasLiked) {
        stored.delete(post.id);
      } else {
        stored.add(post.id);
      }
      window.localStorage.setItem(likedKey(userId), JSON.stringify([...stored]));
    } catch (err) {
      setLiked(wasLiked);
      setLikeCount((count) => Math.max(0, count + (wasLiked ? 1 : -1)));
      setError(errorMessage(err, 'Unable to update the like.'));
    } finally {
      setBusy(false);
    }
  }

  async function submitComment(): Promise<void> {
    const body = commentBody.trim();
    if (body === '' || busy) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const created = await api.createComment(post.id, body);
      setComments((current) =>
        current.some((comment) => comment.id === created.id) ? current : [created, ...current],
      );
      setCommentCount((count) => count + 1);
      setCommentBody('');
    } catch (err) {
      setError(errorMessage(err, 'Unable to post the comment.'));
    } finally {
      setBusy(false);
    }
  }

  async function confirmDelete(): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      await api.deletePost(post.id);
      setDeleteOpen(false);
      onDeleted?.(post.id);
    } catch (err) {
      setError(errorMessage(err, 'Unable to delete the post.'));
    } finally {
      setBusy(false);
    }
  }

  const authorName = author?.displayName || author?.username || 'Nova user';
  const isOwn = userId !== undefined && post.author_id === userId;

  return (
    <article className="card post-card" data-testid="post-card" data-post-id={post.id}>
      <header className="post-head">
        {author?.avatarUrl !== null && author?.avatarUrl !== undefined ? (
          <img className="post-avatar" src={author.avatarUrl} alt="" />
        ) : null}
        <div>
          {author?.username ? (
            <Link
              className="post-author"
              href={`/app/profile/${encodeURIComponent(author.username)}`}
            >
              {authorName}
            </Link>
          ) : (
            <strong className="post-author">{authorName}</strong>
          )}
          <p className="post-meta">
            {new Date(post.created_at).toLocaleString()} ·{' '}
            {post.visibility === 'public' ? 'Public' : 'Followers'}
          </p>
        </div>
      </header>

      <PostBody body={post.body} />

      {(post.media ?? []).length > 0 ? (
        <div className="post-media-grid">
          {(post.media ?? []).map((item, index) => {
            const url = publicMediaUrl(item.storage_key);
            if (url === null) {
              return null;
            }
            return item.kind === 'video' ? (
              <video
                key={`${item.storage_key}-${index}`}
                className="post-media"
                src={url}
                controls
                preload="metadata"
              />
            ) : (
              <img
                key={`${item.storage_key}-${index}`}
                className="post-media"
                src={url}
                alt={`Post media ${index + 1}`}
              />
            );
          })}
        </div>
      ) : null}

      <footer className="post-actions">
        <button
          className="btn btn-secondary post-action"
          type="button"
          aria-label={liked ? 'Unlike' : 'Like'}
          aria-pressed={liked}
          disabled={busy || userId === undefined}
          onClick={() => void toggleLike()}
        >
          {liked ? '♥' : '♡'} Like <span data-testid="like-count">{likeCount}</span>
        </button>
        <button
          className="btn btn-secondary post-action"
          type="button"
          aria-label="Comments"
          aria-expanded={commentsOpen}
          onClick={toggleComments}
        >
          Comments <span data-testid="comment-count">{commentCount}</span>
        </button>
        {isOwn ? (
          <button
            className="btn btn-secondary post-action"
            type="button"
            aria-label="Delete post"
            disabled={busy}
            onClick={() => setDeleteOpen(true)}
          >
            Delete
          </button>
        ) : null}
      </footer>

      {error !== null ? (
        <p className="form-error" role="alert">
          {error}
        </p>
      ) : null}

      {commentsOpen ? (
        <section className="post-comments" aria-label="Comments">
          <ul className="comment-list">
            {comments.map((comment) => {
              const commentAuthor =
                userId !== undefined && comment.author_id === userId ? 'You' : 'Nova user';
              return (
                <li key={comment.id} className="comment-row" data-testid="comment-item">
                  <strong>{commentAuthor}</strong> {comment.body}
                </li>
              );
            })}
            {comments.length === 0 ? <li className="comment-row">No comments yet.</li> : null}
          </ul>
          {commentCursor !== null ? (
            <button
              className="btn btn-secondary"
              type="button"
              disabled={busy}
              onClick={() => void loadComments(commentCursor)}
            >
              Load more comments
            </button>
          ) : null}
          <form
            className="comment-form"
            onSubmit={(event) => {
              event.preventDefault();
              void submitComment();
            }}
          >
            <label htmlFor={`comment-${post.id}`}>Add a comment</label>
            <textarea
              id={`comment-${post.id}`}
              data-testid="comment-body"
              value={commentBody}
              maxLength={1000}
              onChange={(event) => setCommentBody(event.target.value)}
            />
            <button className="btn" type="submit" disabled={busy || commentBody.trim() === ''}>
              Comment
            </button>
          </form>
        </section>
      ) : null}

      {deleteOpen ? (
        <ConfirmDialog
          title="Delete this post?"
          description="The post will be removed from every feed. This cannot be undone."
          confirmLabel="Delete post"
          busy={busy}
          onConfirm={() => void confirmDelete()}
          onCancel={() => setDeleteOpen(false)}
        />
      ) : null}
    </article>
  );
}
