import type { Comment, Post } from '@nova/api-client';
import { useRouter } from 'expo-router';
import { useEffect, useState } from 'react';
import { Alert, Image, Linking, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { mobileSessionApi } from '@/api/client';
import { useAuthorIdentity } from '@/social/identity';
import { useLikes } from '@/social/likes';
import { publicMediaUrl } from '@/social/media';
import { errorMessage } from '@/social/normalize';
import { useTheme } from '@/theme';

interface PostCardProps {
  post: Post;
  currentUserId: string | null;
  onHashtagPress?(tag: string): void;
  onDeleted?(id: string): void;
}

function CommentRow({
  comment,
  currentUserId,
  onDeleted,
}: {
  comment: Comment;
  currentUserId: string | null;
  onDeleted(id: string): void;
}): React.JSX.Element {
  const theme = useTheme();
  const identity = useAuthorIdentity(comment.author_id);
  const [busy, setBusy] = useState(false);

  return (
    <View style={[styles.comment, { borderTopColor: theme.line }]}>
      <Text style={[styles.commentAuthor, { color: theme.ink }]}>
        {identity?.displayName ?? 'Nova user'}
      </Text>
      <Text style={{ color: theme.ink }}>{comment.body}</Text>
      <View style={styles.commentMeta}>
        <Text style={{ color: theme.muted }}>
          {identity?.username ? `@${identity.username} · ` : ''}
          {comment.created_at}
        </Text>
        {currentUserId === comment.author_id ? (
          <Pressable
            accessibilityRole="button"
            disabled={busy}
            onPress={() => {
              setBusy(true);
              void mobileSessionApi.api
                .deleteComment(comment.id)
                .then(() => onDeleted(comment.id))
                .catch(() => undefined)
                .finally(() => setBusy(false));
            }}
          >
            <Text style={{ color: theme.danger }}>{busy ? 'Deleting…' : 'Delete'}</Text>
          </Pressable>
        ) : null}
      </View>
    </View>
  );
}

function CommentsSection({
  postId,
  currentUserId,
  onCountChange,
}: {
  postId: string;
  currentUserId: string | null;
  onCountChange(delta: number): void;
}): React.JSX.Element {
  const theme = useTheme();
  const [comments, setComments] = useState<Comment[]>([]);
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = async (nextCursor?: string): Promise<void> => {
    setBusy(true);
    setError(null);
    try {
      const page = await mobileSessionApi.api.listComments(
        postId,
        nextCursor === undefined ? undefined : { cursor: nextCursor },
      );
      setComments((current) => (nextCursor ? [...current, ...page.items] : page.items));
      setCursor(page.next_cursor ?? undefined);
    } catch (err) {
      setError(errorMessage(err, 'Unable to load comments.'));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    void load();
    // Reload only when the post changes; `load` is intentionally recreated per render.
  }, [postId]);

  const submit = async (): Promise<void> => {
    const body = draft.trim();
    if (!body || body.length > 1000) {
      setError('Comments must be 1–1000 characters.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const created = await mobileSessionApi.api.createComment(postId, body);
      setComments((current) => [...current, created]);
      setDraft('');
      onCountChange(1);
    } catch (err) {
      setError(errorMessage(err, 'Unable to post this comment.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <View style={styles.comments}>
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
      {comments.map((comment) => (
        <CommentRow
          key={comment.id}
          comment={comment}
          currentUserId={currentUserId}
          onDeleted={(id) => {
            setComments((current) => current.filter((entry) => entry.id !== id));
            onCountChange(-1);
          }}
        />
      ))}
      {cursor !== undefined ? (
        <Pressable accessibilityRole="button" onPress={() => void load(cursor)}>
          <Text style={[styles.link, { color: theme.accent }]}>Load more comments</Text>
        </Pressable>
      ) : null}
      <View style={styles.commentComposer}>
        <TextInput
          value={draft}
          onChangeText={setDraft}
          placeholder="Write a comment"
          placeholderTextColor={theme.muted}
          multiline
          maxLength={1000}
          style={[
            styles.commentInput,
            { color: theme.ink, borderColor: theme.line, backgroundColor: theme.bg },
          ]}
          accessibilityLabel="Comment body"
        />
        <Pressable
          accessibilityRole="button"
          disabled={busy}
          onPress={() => void submit()}
          style={[styles.smallButton, { backgroundColor: theme.accent }]}
        >
          <Text style={styles.buttonLabel}>{busy ? '…' : 'Post'}</Text>
        </Pressable>
      </View>
    </View>
  );
}

export function PostCard({
  post,
  currentUserId,
  onHashtagPress,
  onDeleted,
}: PostCardProps): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const identity = useAuthorIdentity(post.author_id);
  const liked = useLikes((state) => state.likedIds.includes(post.id));
  const markLiked = useLikes((state) => state.markLiked);
  const [showComments, setShowComments] = useState(false);
  const [commentCount, setCommentCount] = useState(post.comment_count);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const media = post.media ?? [];
  const hashtags = post.hashtags ?? [];

  const toggleLike = async (): Promise<void> => {
    setBusy(true);
    setError(null);
    try {
      if (liked) {
        await mobileSessionApi.api.unlikePost(post.id);
        markLiked(post.id, false);
      } else {
        await mobileSessionApi.api.likePost(post.id);
        markLiked(post.id, true);
      }
    } catch (err) {
      setError(errorMessage(err, 'Unable to update this like.'));
    } finally {
      setBusy(false);
    }
  };

  const removePost = (): void => {
    Alert.alert('Delete post', 'Remove this post from Nova?', [
      { text: 'Cancel', style: 'cancel' },
      {
        text: 'Delete',
        style: 'destructive',
        onPress: () => {
          setBusy(true);
          void mobileSessionApi.api
            .deletePost(post.id)
            .then(() => onDeleted?.(post.id))
            .catch((err: unknown) => setError(errorMessage(err, 'Unable to delete this post.')))
            .finally(() => setBusy(false));
        },
      },
    ]);
  };

  const openHashtag = (tag: string): void => {
    if (onHashtagPress) {
      onHashtagPress(tag);
      return;
    }
    router.push({ pathname: '/explore', params: { q: tag } });
  };

  return (
    <View style={[styles.card, { backgroundColor: theme.surface, borderColor: theme.line }]}>
      <Pressable
        accessibilityRole="button"
        onPress={() => router.push({ pathname: '/user/[id]', params: { id: post.author_id } })}
        style={styles.authorRow}
      >
        <Text style={[styles.author, { color: theme.ink }]}>
          {identity?.displayName ?? 'Nova user'}
        </Text>
        <Text style={{ color: theme.muted }}>
          {identity?.username ? `@${identity.username} · ` : ''}
          {post.created_at}
        </Text>
      </Pressable>

      {post.body ? <Text style={[styles.body, { color: theme.ink }]}>{post.body}</Text> : null}

      {hashtags.length > 0 ? (
        <View style={styles.rowWrap}>
          {hashtags.map((tag) => (
            <Pressable
              key={tag}
              accessibilityRole="button"
              accessibilityLabel={`Search posts tagged ${tag}`}
              hitSlop={4}
              onPress={() => openHashtag(tag)}
            >
              <Text style={[styles.hashtag, { color: theme.accent }]}>{`#${tag}`}</Text>
            </Pressable>
          ))}
        </View>
      ) : null}

      {media.map((item, index) => {
        const url = publicMediaUrl(item.storage_key);
        if (item.kind === 'video') {
          return (
            <Pressable
              key={`${item.storage_key}-${index}`}
              accessibilityRole="button"
              onPress={() => {
                if (url) {
                  void Linking.openURL(url).catch(() => setError('Unable to open this video.'));
                }
              }}
              style={[styles.mediaPlaceholder, { backgroundColor: theme.bg }]}
            >
              <Text style={{ color: theme.ink }}>Video attached — tap to open</Text>
            </Pressable>
          );
        }
        return url ? (
          <Image
            key={`${item.storage_key}-${index}`}
            source={{ uri: url }}
            style={styles.media}
            accessibilityLabel="Post image"
          />
        ) : null;
      })}

      <Text style={[styles.counts, { color: theme.muted }]}>
        {`${post.like_count} likes · ${commentCount} comments`}
      </Text>
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}

      <View style={styles.actions}>
        <Pressable
          accessibilityRole="button"
          disabled={busy}
          onPress={() => void toggleLike()}
          style={[styles.action, { borderColor: theme.line }]}
        >
          <Text style={{ color: liked ? theme.accent : theme.ink }}>
            {liked ? 'Unlike' : 'Like'}
          </Text>
        </Pressable>
        <Pressable
          accessibilityRole="button"
          onPress={() => setShowComments((value) => !value)}
          style={[styles.action, { borderColor: theme.line }]}
        >
          <Text style={{ color: theme.ink }}>{showComments ? 'Hide comments' : 'Comments'}</Text>
        </Pressable>
        {currentUserId === post.author_id ? (
          <Pressable accessibilityRole="button" disabled={busy} onPress={removePost}>
            <Text style={{ color: theme.danger }}>{busy ? 'Working…' : 'Delete'}</Text>
          </Pressable>
        ) : null}
      </View>

      {showComments ? (
        <CommentsSection
          postId={post.id}
          currentUserId={currentUserId}
          onCountChange={(delta) => setCommentCount((value) => Math.max(0, value + delta))}
        />
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  card: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 14,
    padding: 16,
    marginBottom: 12,
  },
  authorRow: { marginBottom: 8 },
  author: { fontSize: 16, fontWeight: '700' },
  body: { fontSize: 15, lineHeight: 21, marginBottom: 8 },
  rowWrap: { flexDirection: 'row', flexWrap: 'wrap', marginBottom: 8 },
  hashtag: { fontSize: 14, marginRight: 8 },
  media: { width: '100%', height: 260, borderRadius: 12, marginBottom: 8 },
  mediaPlaceholder: {
    width: '100%',
    height: 100,
    borderRadius: 12,
    alignItems: 'center',
    justifyContent: 'center',
    marginBottom: 8,
  },
  counts: { fontSize: 13, marginTop: 4, marginBottom: 8 },
  actions: { flexDirection: 'row', alignItems: 'center', gap: 12 },
  action: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingVertical: 6,
    paddingHorizontal: 12,
  },
  link: { fontSize: 14, fontWeight: '600', paddingVertical: 8 },
  comments: { marginTop: 12 },
  comment: { borderTopWidth: StyleSheet.hairlineWidth, paddingTop: 8, paddingBottom: 8 },
  commentAuthor: { fontWeight: '700', marginBottom: 2 },
  commentMeta: { flexDirection: 'row', justifyContent: 'space-between', marginTop: 4 },
  commentComposer: { flexDirection: 'row', alignItems: 'flex-end', gap: 8, marginTop: 8 },
  commentInput: {
    flex: 1,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    padding: 10,
    maxHeight: 120,
  },
  smallButton: { borderRadius: 10, paddingVertical: 10, paddingHorizontal: 16 },
  buttonLabel: { color: '#FFFFFF', fontWeight: '700' },
});
