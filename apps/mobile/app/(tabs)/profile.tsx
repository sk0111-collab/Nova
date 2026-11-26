import type { BlockEntry, FollowRequest, Post, User } from '@nova/api-client';
import { useRouter } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { FlatList, Pressable, RefreshControl, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { PostCard } from '@/components/social/PostCard';
import { useAuthorIdentity } from '@/social/identity';
import { errorMessage } from '@/social/normalize';
import { usePagedFeed } from '@/social/usePagedFeed';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

function BlockedRow({
  entry,
  onUnblock,
}: {
  entry: BlockEntry;
  onUnblock(id: string): void;
}): React.JSX.Element {
  const theme = useTheme();
  const identity = useAuthorIdentity(entry.blocked_id);
  return (
    <View style={[styles.row, { borderBottomColor: theme.line }]}>
      <Text style={{ color: theme.ink, flex: 1 }}>{identity?.displayName ?? 'Nova user'}</Text>
      <Pressable accessibilityRole="button" onPress={() => onUnblock(entry.blocked_id)}>
        <Text style={{ color: theme.accent }}>Unblock</Text>
      </Pressable>
    </View>
  );
}

export default function ProfileScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const sessionUser = useSession((state) => state.user);
  const [profile, setProfile] = useState<User | null>(null);
  const [requests, setRequests] = useState<FollowRequest[]>([]);
  const [blocks, setBlocks] = useState<BlockEntry[]>([]);
  const [error, setError] = useState<string | null>(null);
  const currentUserId = sessionUser?.id ?? null;

  const loadPosts = useCallback(
    (cursor?: string) =>
      mobileSessionApi.api.listUserPosts(
        currentUserId ?? '',
        cursor === undefined ? undefined : { cursor },
      ),
    [currentUserId],
  );
  const posts = usePagedFeed<Post>(loadPosts);

  const loadSideData = useCallback(async () => {
    if (!currentUserId) {
      return;
    }
    try {
      const [me, followRequests, blockList] = await Promise.all([
        mobileSessionApi.api.me(),
        mobileSessionApi.api.followRequests(),
        mobileSessionApi.api.blocks(),
      ]);
      setProfile(me);
      setRequests(followRequests.items);
      setBlocks(blockList.items);
      setError(null);
    } catch (err) {
      setError(errorMessage(err, 'Unable to load your profile details.'));
    }
  }, [currentUserId]);

  useEffect(() => {
    void loadSideData();
  }, [loadSideData]);

  const respond = async (id: string, accept: boolean): Promise<void> => {
    try {
      if (accept) {
        await mobileSessionApi.api.acceptFollowRequest(id);
      } else {
        await mobileSessionApi.api.rejectFollowRequest(id);
      }
      setRequests((current) => current.filter((entry) => entry.follower_id !== id));
    } catch (err) {
      setError(errorMessage(err, 'Unable to update this follow request.'));
    }
  };

  const unblock = async (id: string): Promise<void> => {
    try {
      await mobileSessionApi.api.unblockUser(id);
      setBlocks((current) => current.filter((entry) => entry.blocked_id !== id));
    } catch (err) {
      setError(errorMessage(err, 'Unable to unblock this user.'));
    }
  };

  const displayName = profile?.display_name || sessionUser?.display_name || 'Nova user';
  const username = profile?.username || sessionUser?.username || '';
  const counts = profile?.counts;

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <FlatList
        ListHeaderComponent={
          <View>
            <Text style={[styles.title, { color: theme.ink }]}>Profile</Text>
            <Text style={[styles.name, { color: theme.ink }]}>{displayName}</Text>
            <Text style={{ color: theme.muted }}>{username ? `@${username}` : ''}</Text>
            {profile?.bio ? (
              <Text style={{ color: theme.ink, marginTop: 8 }}>{profile.bio}</Text>
            ) : null}
            <Text style={{ color: theme.muted, marginTop: 8 }}>
              {`${counts?.followers ?? 0} followers · ${counts?.following ?? 0} following · ${counts?.posts ?? 0} posts · ${profile?.visibility ?? 'public'}`}
            </Text>
            <Pressable
              accessibilityRole="button"
              onPress={() => router.push('/settings')}
              style={[styles.row, { borderBottomColor: theme.line, marginTop: 12 }]}
            >
              <Text style={[styles.rowLabel, { color: theme.ink }]}>Settings</Text>
              <Text style={{ color: theme.muted }}>›</Text>
            </Pressable>

            {requests.length > 0 ? (
              <View style={styles.section}>
                <Text style={[styles.sectionTitle, { color: theme.ink }]}>Follow requests</Text>
                {requests.map((request) => (
                  <View
                    key={request.follower_id}
                    style={[styles.row, { borderBottomColor: theme.line }]}
                  >
                    <View style={{ flex: 1 }}>
                      <Text style={{ color: theme.ink }}>{request.display_name}</Text>
                      <Text style={{ color: theme.muted }}>@{request.username}</Text>
                    </View>
                    <Pressable
                      accessibilityRole="button"
                      onPress={() => void respond(request.follower_id, true)}
                    >
                      <Text style={{ color: theme.success }}>Accept</Text>
                    </Pressable>
                    <Pressable
                      accessibilityRole="button"
                      onPress={() => void respond(request.follower_id, false)}
                    >
                      <Text style={{ color: theme.danger, marginLeft: 12 }}>Reject</Text>
                    </Pressable>
                  </View>
                ))}
              </View>
            ) : null}

            {blocks.length > 0 ? (
              <View style={styles.section}>
                <Text style={[styles.sectionTitle, { color: theme.ink }]}>Blocked users</Text>
                {blocks.map((entry) => (
                  <BlockedRow
                    key={entry.blocked_id}
                    entry={entry}
                    onUnblock={(id) => void unblock(id)}
                  />
                ))}
              </View>
            ) : null}

            <Text style={[styles.sectionTitle, { color: theme.ink, marginTop: 20 }]}>
              Your posts
            </Text>
            {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
          </View>
        }
        data={posts.items}
        keyExtractor={(post) => post.id}
        renderItem={({ item }) => (
          <PostCard
            post={item}
            currentUserId={currentUserId}
            onDeleted={() => void posts.reload()}
          />
        )}
        onEndReached={() => void posts.loadMore()}
        onEndReachedThreshold={0.5}
        ListFooterComponent={
          posts.loadingMore ? <Text style={{ color: theme.muted }}>Loading more…</Text> : undefined
        }
        ListEmptyComponent={
          posts.loading ? undefined : (
            <Text style={{ color: theme.muted }}>{posts.error ?? 'No posts yet.'}</Text>
          )
        }
        refreshControl={
          <RefreshControl
            refreshing={posts.loading}
            onRefresh={() => void Promise.all([posts.reload(), loadSideData()])}
          />
        }
        contentContainerStyle={styles.content}
      />
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  content: { paddingHorizontal: 16, paddingBottom: 24 },
  title: { fontSize: 28, fontWeight: '700', paddingTop: 8 },
  name: { fontSize: 20, fontWeight: '700', marginTop: 12 },
  section: { marginTop: 20 },
  sectionTitle: { fontSize: 18, fontWeight: '700', marginBottom: 8 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingVertical: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  rowLabel: { fontSize: 16, fontWeight: '600' },
});
