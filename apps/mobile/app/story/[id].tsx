import { useLocalSearchParams, useRouter } from 'expo-router';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Image, Linking, Pressable, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { useAuthorIdentity } from '@/social/identity';
import { publicMediaUrl } from '@/social/media';
import {
  errorMessage,
  normalizeStoryFeed,
  type StoryGroup,
  type StoryItem,
} from '@/social/normalize';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function StoryViewerScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const params = useLocalSearchParams<{ id: string }>();
  const rawId = params.id;
  const initialId = Array.isArray(rawId) ? (rawId[0] ?? '') : (rawId ?? '');
  const currentUserId = useSession((state) => state.user?.id ?? null);
  const [groups, setGroups] = useState<StoryGroup[]>([]);
  const [activeId, setActiveId] = useState(initialId);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const viewed = useRef(new Set<string>());

  const load = useCallback(async (): Promise<void> => {
    setLoading(true);
    try {
      const feed = normalizeStoryFeed(await mobileSessionApi.api.storiesFeed());
      setGroups(feed);
      const stillPresent = feed.some((group) =>
        group.stories.some((story) => story.id === activeId),
      );
      if (!stillPresent) {
        const first = feed[0]?.stories[0];
        if (first) {
          setActiveId(first.id);
        }
      }
      setError(null);
    } catch (err) {
      setError(errorMessage(err, 'Unable to load stories.'));
    } finally {
      setLoading(false);
    }
  }, [activeId]);

  useEffect(() => {
    void load();
    // Only reload when the route changes; `load` captures the active story id.
  }, [initialId]);

  const group = groups.find((entry) => entry.stories.some((story) => story.id === activeId));
  const index = group?.stories.findIndex((story) => story.id === activeId) ?? -1;
  const story: StoryItem | undefined = index >= 0 ? group?.stories[index] : undefined;
  const identity = useAuthorIdentity(story?.authorId ?? null);

  useEffect(() => {
    if (!story || viewed.current.has(story.id)) {
      return;
    }
    viewed.current.add(story.id);
    void mobileSessionApi.api.viewStory(story.id).catch(() => undefined);
    setGroups((current) =>
      current.map((entry) => ({
        ...entry,
        stories: entry.stories.map((item) =>
          item.id === story.id ? { ...item, viewed: true } : item,
        ),
        viewed: entry.stories.every((item) => item.id === story.id || item.viewed),
      })),
    );
  }, [story]);

  const move = (delta: number): void => {
    if (!group || !story) {
      return;
    }
    const next = group.stories[index + delta];
    if (next) {
      setActiveId(next.id);
    } else {
      router.back();
    }
  };

  const removeStory = (): void => {
    if (!story) {
      return;
    }
    Alert.alert('Delete story', 'Remove this story for everyone?', [
      { text: 'Cancel', style: 'cancel' },
      {
        text: 'Delete',
        style: 'destructive',
        onPress: () => {
          void mobileSessionApi.api
            .deleteStory(story.id)
            .then(() => router.back())
            .catch((err: unknown) => setError(errorMessage(err, 'Unable to delete this story.')));
        },
      },
    ]);
  };

  const uri = story?.url ?? publicMediaUrl(story?.storageKey);
  const own = story !== undefined && story.authorId === currentUserId;

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <View style={styles.header}>
        <Pressable accessibilityRole="button" onPress={() => router.back()}>
          <Text style={{ color: theme.accent }}>Close</Text>
        </Pressable>
        <Text style={{ color: theme.ink, fontWeight: '700' }}>
          {identity?.displayName ?? 'Nova user'}{' '}
          {story ? `· ${index + 1}/${group?.stories.length ?? 1}` : ''}
        </Text>
        <Text style={{ color: theme.muted }}>
          {story?.audience === 'public' ? 'Public' : 'Followers'}
        </Text>
      </View>

      {loading ? <Text style={{ color: theme.muted }}>Loading story…</Text> : null}
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
      {!loading && !story ? (
        <Text style={{ color: theme.muted }}>This story is no longer available.</Text>
      ) : null}

      {story && uri ? (
        story.kind === 'image' ? (
          <Image source={{ uri }} style={styles.media} accessibilityLabel="Story image" />
        ) : (
          <Pressable
            accessibilityRole="button"
            onPress={() =>
              void Linking.openURL(uri).catch(() => setError('Unable to open this video.'))
            }
            style={[styles.video, { backgroundColor: theme.surface }]}
          >
            <Text style={{ color: theme.ink }}>Story video — tap to open</Text>
          </Pressable>
        )
      ) : null}

      {story ? (
        <View style={styles.controls}>
          <Pressable accessibilityRole="button" onPress={() => move(-1)}>
            <Text style={{ color: theme.accent }}>Previous</Text>
          </Pressable>
          <Pressable accessibilityRole="button" onPress={() => move(1)}>
            <Text style={{ color: theme.accent }}>Next</Text>
          </Pressable>
          {own ? (
            <>
              <Pressable
                accessibilityRole="button"
                onPress={() => router.push({ pathname: '/story/views', params: { id: story.id } })}
              >
                <Text style={{ color: theme.accent }}>Views</Text>
              </Pressable>
              <Pressable accessibilityRole="button" onPress={removeStory}>
                <Text style={{ color: theme.danger }}>Delete</Text>
              </Pressable>
            </>
          ) : null}
        </View>
      ) : null}
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1, paddingHorizontal: 16 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingVertical: 12,
  },
  media: { width: '100%', height: 460, borderRadius: 14 },
  video: {
    width: '100%',
    height: 200,
    borderRadius: 14,
    alignItems: 'center',
    justifyContent: 'center',
  },
  controls: { flexDirection: 'row', flexWrap: 'wrap', gap: 16, paddingVertical: 20 },
});
