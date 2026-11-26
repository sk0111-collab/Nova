import type { FullPublicProfile, Post, PublicProfile } from '@nova/api-client';
import { useLocalSearchParams } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { Alert, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { PostCard } from '@/components/social/PostCard';
import { errorMessage } from '@/social/normalize';
import { usePagedFeed } from '@/social/usePagedFeed';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

function isFull(profile: PublicProfile | FullPublicProfile): profile is FullPublicProfile {
  return 'counts' in profile;
}

export default function UserProfileScreen(): React.JSX.Element {
  const theme = useTheme();
  const params = useLocalSearchParams<{ id: string }>();
  const rawId = params.id;
  const id = Array.isArray(rawId) ? (rawId[0] ?? '') : (rawId ?? '');
  const currentUserId = useSession((state) => state.user?.id ?? null);
  const [profile, setProfile] = useState<PublicProfile | FullPublicProfile | null>(null);
  const [blocked, setBlocked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadProfile = useCallback(async (): Promise<void> => {
    if (!id) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const [result, blockList] = await Promise.all([
        mobileSessionApi.api.profileByID(id),
        mobileSessionApi.api.blocks(),
      ]);
      setProfile(result);
      setBlocked(blockList.items.some((entry) => entry.blocked_id === id));
    } catch (err) {
      setError(errorMessage(err, 'Unable to load this profile.'));
    } finally {
      setBusy(false);
    }
  }, [id]);

  useEffect(() => {
    void loadProfile();
  }, [loadProfile]);

  const loadPosts = useCallback(
    (cursor?: string) =>
      mobileSessionApi.api.listUserPosts(id, cursor === undefined ? undefined : { cursor }),
    [id],
  );
  const posts = usePagedFeed<Post>(loadPosts);
  const full = profile !== null && isFull(profile) ? profile : null;
  const status = profile?.follow_status ?? 'none';

  const follow = async (): Promise<void> => {
    setBusy(true);
    try {
      await mobileSessionApi.api.followUser(id);
      await loadProfile();
    } catch (err) {
      setError(errorMessage(err, 'Unable to follow this user.'));
    } finally {
      setBusy(false);
    }
  };

  const unfollow = async (): Promise<void> => {
    setBusy(true);
    try {
      await mobileSessionApi.api.unfollowUser(id);
      await loadProfile();
    } catch (err) {
      setError(errorMessage(err, 'Unable to unfollow this user.'));
    } finally {
      setBusy(false);
    }
  };

  const toggleBlock = (): void => {
    Alert.alert(blocked ? 'Unblock user' : 'Block user', 'Update your block list?', [
      { text: 'Cancel', style: 'cancel' },
      {
        text: blocked ? 'Unblock' : 'Block',
        style: 'destructive',
        onPress: () => {
          setBusy(true);
          void (blocked ? mobileSessionApi.api.unblockUser(id) : mobileSessionApi.api.blockUser(id))
            .then(async () => {
              setBlocked(!blocked);
              await loadProfile();
            })
            .catch((err: unknown) => setError(errorMessage(err, 'Unable to update block list.')))
            .finally(() => setBusy(false));
        },
      },
    ]);
  };

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <ScrollView contentContainerStyle={styles.content}>
        <Text style={[styles.name, { color: theme.ink }]}>
          {profile?.display_name ?? 'Profile'}
        </Text>
        <Text style={{ color: theme.muted }}>
          {profile?.username ? `@${profile.username}` : ''}
        </Text>
        {full?.bio ? <Text style={{ color: theme.ink, marginTop: 8 }}>{full.bio}</Text> : null}
        {full ? (
          <Text style={{ color: theme.muted, marginTop: 8 }}>
            {`${full.counts.followers} followers · ${full.counts.following} following · ${full.counts.posts} posts`}
          </Text>
        ) : (
          <Text style={{ color: theme.muted, marginTop: 8 }}>
            This profile is private or unavailable.
          </Text>
        )}
        {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}

        <View style={styles.actions}>
          {status === 'self' || id === currentUserId ? (
            <Text style={{ color: theme.muted }}>This is you</Text>
          ) : status === 'accepted' ? (
            <Pressable accessibilityRole="button" disabled={busy} onPress={() => void unfollow()}>
              <Text style={{ color: theme.accent }}>Following — unfollow</Text>
            </Pressable>
          ) : status === 'pending' ? (
            <Pressable accessibilityRole="button" disabled={busy} onPress={() => void unfollow()}>
              <Text style={{ color: theme.accent }}>Request pending — cancel</Text>
            </Pressable>
          ) : (
            <Pressable
              accessibilityRole="button"
              disabled={busy}
              onPress={() => void follow()}
              style={[styles.primary, { backgroundColor: theme.accent }]}
            >
              <Text style={styles.buttonLabel}>{busy ? 'Working…' : 'Follow'}</Text>
            </Pressable>
          )}
          {id !== currentUserId ? (
            <Pressable accessibilityRole="button" disabled={busy} onPress={toggleBlock}>
              <Text style={{ color: theme.danger }}>{blocked ? 'Unblock' : 'Block'}</Text>
            </Pressable>
          ) : null}
        </View>

        {full ? (
          <View style={styles.posts}>
            <Text style={[styles.sectionTitle, { color: theme.ink }]}>Posts</Text>
            {posts.error !== null ? (
              <Text style={{ color: theme.danger }}>{posts.error}</Text>
            ) : null}
            {posts.items.map((post) => (
              <PostCard
                key={post.id}
                post={post}
                currentUserId={currentUserId}
                onDeleted={() => void posts.reload()}
              />
            ))}
            {posts.hasMore ? (
              <Pressable accessibilityRole="button" onPress={() => void posts.loadMore()}>
                <Text style={{ color: theme.accent }}>Load more posts</Text>
              </Pressable>
            ) : null}
          </View>
        ) : null}
      </ScrollView>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  content: { padding: 16, paddingBottom: 32 },
  name: { fontSize: 24, fontWeight: '700', marginTop: 8 },
  actions: { flexDirection: 'row', alignItems: 'center', gap: 16, marginTop: 16 },
  primary: { borderRadius: 10, paddingVertical: 8, paddingHorizontal: 16 },
  buttonLabel: { color: '#FFFFFF', fontWeight: '700' },
  sectionTitle: { fontSize: 18, fontWeight: '700', marginTop: 20, marginBottom: 8 },
  posts: { marginTop: 8 },
});
