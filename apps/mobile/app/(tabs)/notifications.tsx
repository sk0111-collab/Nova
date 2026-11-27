import { useCallback, useEffect, useState } from 'react';
import { FlatList, Pressable, RefreshControl, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { useAuthorIdentity } from '@/social/identity';
import { useNotificationCount } from '@/social/notificationStore';
import {
  errorMessage,
  normalizeNotifications,
  normalizePage,
  type NotificationView,
} from '@/social/normalize';
import { useTheme } from '@/theme';

function NotificationRow({
  item,
  onMarkRead,
}: {
  item: NotificationView;
  onMarkRead(id: string): void;
}): React.JSX.Element {
  const theme = useTheme();
  const identity = useAuthorIdentity(item.actorId || null);

  return (
    <View style={[styles.row, { borderBottomColor: theme.line }]}>
      <View style={{ flex: 1 }}>
        <Text style={[styles.rowTitle, { color: theme.ink }]}>
          {identity?.displayName ?? (item.actorId ? 'Nova user' : 'Nova')}
        </Text>
        <Text style={{ color: theme.ink }}>{item.label}</Text>
        <Text style={{ color: theme.muted }}>{item.createdAt}</Text>
      </View>
      {item.unread ? (
        <View style={styles.unreadColumn}>
          <View style={[styles.dot, { backgroundColor: theme.accent }]} />
          <Pressable accessibilityRole="button" onPress={() => onMarkRead(item.id)}>
            <Text style={{ color: theme.accent }}>Mark read</Text>
          </Pressable>
        </View>
      ) : null}
    </View>
  );
}

export default function NotificationsScreen(): React.JSX.Element {
  const theme = useTheme();
  const [items, setItems] = useState<NotificationView[]>([]);
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const setUnreadCount = useNotificationCount((state) => state.setUnreadCount);
  const revision = useNotificationCount((state) => state.revision);

  const load = useCallback(
    async (nextCursor?: string): Promise<void> => {
      setBusy(true);
      setError(null);
      try {
        const result = await mobileSessionApi.api.notifications(
          nextCursor === undefined ? undefined : { cursor: nextCursor },
        );
        const normalized = normalizeNotifications(result);
        setItems((current) => (nextCursor ? [...current, ...normalized.items] : normalized.items));
        setCursor(normalizePage<NotificationView>(result).next_cursor ?? undefined);
        setUnreadCount(normalized.unreadCount);
      } catch (err) {
        setError(errorMessage(err, 'Unable to load notifications.'));
      } finally {
        setBusy(false);
        setLoading(false);
      }
    },
    [setUnreadCount],
  );

  useEffect(() => {
    void load();
  }, [load]);

  // A live notification frame only carries an id; refetch for the real row.
  useEffect(() => {
    if (revision > 0) {
      void load();
    }
  }, [load, revision]);

  const markRead = async (upToId?: string): Promise<void> => {
    setBusy(true);
    try {
      await mobileSessionApi.api.markNotificationsRead(upToId);
      // `up_to_id` marks every earlier row read; reload for the authoritative state.
      await load();
    } catch (err) {
      setError(errorMessage(err, 'Unable to mark notifications read.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <View style={styles.header}>
        <Text style={[styles.title, { color: theme.ink }]}>Notifications</Text>
        <Pressable accessibilityRole="button" disabled={busy} onPress={() => void markRead()}>
          <Text style={{ color: theme.accent, fontWeight: '600' }}>Mark all read</Text>
        </Pressable>
      </View>
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
      <FlatList
        data={items}
        keyExtractor={(item) => item.id}
        renderItem={({ item }) => (
          <NotificationRow item={item} onMarkRead={(id) => void markRead(id)} />
        )}
        onEndReached={() => {
          if (cursor) {
            void load(cursor);
          }
        }}
        onEndReachedThreshold={0.5}
        ListFooterComponent={
          busy && !loading ? <Text style={{ color: theme.muted }}>Loading…</Text> : undefined
        }
        ListEmptyComponent={
          loading ? undefined : (
            <Text style={{ color: theme.muted }}>{error ?? 'No notifications yet.'}</Text>
          )
        }
        refreshControl={<RefreshControl refreshing={loading} onRefresh={() => void load()} />}
        contentContainerStyle={styles.list}
      />
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 16,
    paddingTop: 8,
    paddingBottom: 12,
  },
  title: { fontSize: 28, fontWeight: '700' },
  list: { paddingHorizontal: 16, paddingBottom: 24 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingVertical: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  rowTitle: { fontWeight: '700', marginBottom: 2 },
  unreadColumn: { alignItems: 'flex-end', gap: 8, paddingLeft: 8 },
  dot: { width: 10, height: 10, borderRadius: 5 },
});
