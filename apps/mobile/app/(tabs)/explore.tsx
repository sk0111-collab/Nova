import type { Page, Post } from '@nova/api-client';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { PostCard } from '@/components/social/PostCard';
import { primeIdentity } from '@/social/identity';
import {
  errorMessage,
  normalizePostPage,
  normalizeSearchUsers,
  type SearchUserView,
} from '@/social/normalize';
import { usePagedFeed } from '@/social/usePagedFeed';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

type SearchMode = 'users' | 'posts' | 'hashtags';
const MODES: SearchMode[] = ['users', 'posts', 'hashtags'];

export default function ExploreScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const params = useLocalSearchParams<{ q?: string; tag?: string }>();
  const incomingTagParam = params.q ?? params.tag;
  const incomingTag = Array.isArray(incomingTagParam) ? incomingTagParam[0] : incomingTagParam;
  const currentUserId = useSession((state) => state.user?.id ?? null);
  const [draft, setDraft] = useState('');
  const [query, setQuery] = useState('');
  const [mode, setMode] = useState<SearchMode>('posts');
  const [users, setUsers] = useState<SearchUserView[]>([]);
  const [userError, setUserError] = useState<string | null>(null);
  const [searchingUsers, setSearchingUsers] = useState(false);

  const loadFeed = useCallback(
    (cursor?: string): Promise<Page<Post>> => {
      const term = query.trim();
      const page = cursor === undefined ? undefined : { cursor };
      if (!term) {
        return mobileSessionApi.api.exploreFeed(page);
      }
      if (mode === 'users') {
        return Promise.resolve({ items: [], next_cursor: null });
      }
      const tag = term.replace(/^#/, '');
      if (mode === 'hashtags') {
        return mobileSessionApi.api
          .searchHashtags(tag, page)
          .then((result) => normalizePostPage(result));
      }
      return mobileSessionApi.api.searchPosts(tag, page);
    },
    [query, mode],
  );
  const feed = usePagedFeed<Post>(loadFeed);

  useEffect(() => {
    if (mode !== 'users' || query.trim().length === 0) {
      setUsers([]);
      setUserError(null);
      return;
    }
    let cancelled = false;
    setSearchingUsers(true);
    setUserError(null);
    void mobileSessionApi.api
      .searchUsers(query.trim())
      .then((result) => {
        if (cancelled) {
          return;
        }
        const found = normalizeSearchUsers(result);
        found.forEach((user) =>
          primeIdentity({
            id: user.id,
            username: user.username,
            display_name: user.displayName,
            avatar_url: user.avatarUrl,
          }),
        );
        setUsers(found);
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setUserError(errorMessage(err, 'Unable to search users.'));
        }
      })
      .finally(() => {
        if (!cancelled) {
          setSearchingUsers(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [mode, query]);

  useEffect(() => {
    if (!incomingTag) {
      return;
    }
    const tag = incomingTag.replace(/^#/, '');
    setMode('posts');
    setDraft(`#${tag}`);
    setQuery(`#${tag}`);
  }, [incomingTag]);

  const submit = (): void => {
    setQuery(draft.trim());
  };

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <Text style={[styles.title, { color: theme.ink }]}>Explore</Text>
      <View style={styles.searchRow}>
        <TextInput
          value={draft}
          onChangeText={setDraft}
          onSubmitEditing={submit}
          placeholder="Search people, posts, or #tags"
          placeholderTextColor={theme.muted}
          accessibilityLabel="Search query"
          style={[
            styles.input,
            { color: theme.ink, borderColor: theme.line, backgroundColor: theme.surface },
          ]}
        />
        <Pressable
          accessibilityRole="button"
          onPress={submit}
          style={[styles.searchButton, { backgroundColor: theme.accent }]}
        >
          <Text style={styles.buttonLabel}>Search</Text>
        </Pressable>
      </View>

      <View style={styles.modes}>
        {MODES.map((item) => (
          <Pressable
            key={item}
            accessibilityRole="button"
            onPress={() => setMode(item)}
            style={[
              styles.mode,
              {
                backgroundColor: mode === item ? theme.accent : theme.surface,
                borderColor: theme.line,
              },
            ]}
          >
            <Text style={{ color: mode === item ? '#FFFFFF' : theme.ink, fontWeight: '600' }}>
              {item === 'hashtags' ? 'Tags' : item.charAt(0).toUpperCase() + item.slice(1)}
            </Text>
          </Pressable>
        ))}
      </View>

      {mode === 'users' && query.length > 0 ? (
        <FlatList
          data={users}
          keyExtractor={(user) => user.id}
          renderItem={({ item }) => (
            <Pressable
              accessibilityRole="button"
              onPress={() => router.push({ pathname: '/user/[id]', params: { id: item.id } })}
              style={[styles.userRow, { borderBottomColor: theme.line }]}
            >
              <Text style={[styles.userName, { color: theme.ink }]}>{item.displayName}</Text>
              <Text style={{ color: theme.muted }}>
                {item.username ? `@${item.username}` : 'Nova user'}
              </Text>
            </Pressable>
          )}
          ListEmptyComponent={
            searchingUsers ? undefined : (
              <Text style={{ color: theme.muted }}>
                {userError ?? 'No users matched that search.'}
              </Text>
            )
          }
          contentContainerStyle={styles.list}
        />
      ) : (
        <FlatList
          data={feed.items}
          keyExtractor={(post) => post.id}
          renderItem={({ item }) => (
            <PostCard
              post={item}
              currentUserId={currentUserId}
              onHashtagPress={(tag) => {
                setMode('posts');
                setDraft(`#${tag}`);
                setQuery(`#${tag}`);
              }}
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
                {feed.error ??
                  (mode === 'hashtags'
                    ? `No posts found for #${query.trim().replace(/^#/, '')}.`
                    : query
                      ? 'No posts matched that search.'
                      : 'No public posts yet.')}
              </Text>
            )
          }
          contentContainerStyle={styles.list}
        />
      )}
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
  searchRow: { flexDirection: 'row', gap: 8, paddingHorizontal: 16 },
  input: {
    flex: 1,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    padding: 10,
  },
  searchButton: { borderRadius: 10, paddingHorizontal: 16, justifyContent: 'center' },
  buttonLabel: { color: '#FFFFFF', fontWeight: '700' },
  modes: { flexDirection: 'row', gap: 8, paddingHorizontal: 16, paddingVertical: 12 },
  mode: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 99,
    paddingVertical: 6,
    paddingHorizontal: 14,
  },
  list: { paddingHorizontal: 16, paddingBottom: 24 },
  userRow: { paddingVertical: 12, borderBottomWidth: StyleSheet.hairlineWidth },
  userName: { fontSize: 16, fontWeight: '700' },
});
