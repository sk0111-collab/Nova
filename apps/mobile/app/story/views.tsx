import { useLocalSearchParams } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { FlatList, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { useAuthorIdentity } from '@/social/identity';
import { errorMessage, normalizeStoryViews, type StoryViewerView } from '@/social/normalize';
import { useTheme } from '@/theme';

function ViewerRow({ viewer }: { viewer: StoryViewerView }): React.JSX.Element {
  const theme = useTheme();
  const identity = useAuthorIdentity(viewer.viewerId);
  return (
    <View style={[styles.row, { borderBottomColor: theme.line }]}>
      <View>
        <Text style={[styles.name, { color: theme.ink }]}>
          {identity?.displayName ?? 'Nova user'}
        </Text>
        <Text style={{ color: theme.muted }}>
          {identity?.username ? `@${identity.username} · ` : ''}
          {viewer.viewedAt}
        </Text>
      </View>
    </View>
  );
}

export default function StoryViewsScreen(): React.JSX.Element {
  const theme = useTheme();
  const params = useLocalSearchParams<{ id: string }>();
  const rawId = params.id;
  const id = Array.isArray(rawId) ? (rawId[0] ?? '') : (rawId ?? '');
  const [viewers, setViewers] = useState<StoryViewerView[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (!id) {
      return;
    }
    setLoading(true);
    try {
      setViewers(normalizeStoryViews(await mobileSessionApi.api.storyViews(id)));
      setError(null);
    } catch (err) {
      setError(errorMessage(err, 'Unable to load story views.'));
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <Text style={[styles.title, { color: theme.ink }]}>Story views</Text>
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
      <FlatList
        data={viewers}
        keyExtractor={(viewer) => viewer.id || viewer.viewerId}
        renderItem={({ item }) => <ViewerRow viewer={item} />}
        ListEmptyComponent={
          loading ? undefined : <Text style={{ color: theme.muted }}>No views yet.</Text>
        }
        contentContainerStyle={styles.content}
      />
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
  row: { paddingVertical: 12, borderBottomWidth: StyleSheet.hairlineWidth },
  name: { fontWeight: '700', marginBottom: 2 },
});
