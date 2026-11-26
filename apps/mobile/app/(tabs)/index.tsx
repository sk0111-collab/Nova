import type { Post } from '@nova/api-client';
import { useCallback, useEffect, useState } from 'react';
import { FlatList, RefreshControl, StyleSheet, Text } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { PostCard } from '@/components/social/PostCard';
import { StoryRing } from '@/components/social/StoryRing';
import { normalizeStoryFeed, type StoryGroup } from '@/social/normalize';
import { usePagedFeed } from '@/social/usePagedFeed';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function HomeScreen(): React.JSX.Element {
  const theme = useTheme();
  const currentUserId = useSession((state) => state.user?.id ?? null);
  const [stories, setStories] = useState<StoryGroup[]>([]);

  const loadFeed = useCallback(
    (cursor?: string) =>
      mobileSessionApi.api.homeFeed(cursor === undefined ? undefined : { cursor }),
    [],
  );
  const feed = usePagedFeed<Post>(loadFeed);

  const loadStories = useCallback(async () => {
    try {
      setStories(normalizeStoryFeed(await mobileSessionApi.api.storiesFeed()));
    } catch {
      setStories([]);
    }
  }, []);

  useEffect(() => {
    void loadStories();
  }, [loadStories]);

  const refresh = useCallback(async () => {
    await Promise.all([feed.reload(), loadStories()]);
  }, [feed.reload, loadStories]);

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <Text style={[styles.title, { color: theme.ink }]}>Home</Text>
      <FlatList
        data={feed.items}
        keyExtractor={(post) => post.id}
        ListHeaderComponent={<StoryRing groups={stories} />}
        renderItem={({ item }) => (
          <PostCard
            post={item}
            currentUserId={currentUserId}
            onDeleted={() => void feed.reload()}
          />
        )}
        onEndReached={() => void feed.loadMore()}
        onEndReachedThreshold={0.5}
        ListFooterComponent={
          feed.loadingMore ? <Text style={{ color: theme.muted }}>Loading more…</Text> : undefined
        }
        ListEmptyComponent={
          feed.loading ? undefined : (
            <Text style={{ color: theme.muted }}>
              {feed.error ?? 'Follow someone or create a post to start your feed.'}
            </Text>
          )
        }
        refreshControl={
          <RefreshControl refreshing={feed.loading} onRefresh={() => void refresh()} />
        }
        contentContainerStyle={styles.content}
      />
      {feed.error !== null && feed.items.length > 0 ? (
        <Text style={[styles.error, { color: theme.danger }]}>{feed.error}</Text>
      ) : null}
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  title: {
    fontSize: 28,
    fontWeight: '700',
    paddingHorizontal: 16,
    paddingTop: 8,
    paddingBottom: 12,
  },
  content: { paddingHorizontal: 16, paddingBottom: 24 },
  error: { paddingHorizontal: 16, paddingBottom: 8 },
});
