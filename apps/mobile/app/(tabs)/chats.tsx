import type { Conversation } from '@nova/api-client';
import { useRouter } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { subscribeChatEvents } from '@/chat/events';
import { previewText } from '@/chat/message-body';
import { latestMessage } from '@/db/messages';
import { preferences } from '@/settings/preferences';
import { useTheme } from '@/theme';

interface ConversationRow {
  conversation: Conversation;
  preview: string;
}

export default function ChatsScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const [rows, setRows] = useState<ConversationRow[]>([]);
  const [hidePreviews, setHidePreviews] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setHidePreviews(await preferences.hidePreviews());
      const page = await mobileSessionApi.api.conversations();
      const entries = await Promise.all(
        page.items.map(async (conversation) => {
          const message = await latestMessage(conversation.id);
          return { conversation, preview: previewText(message?.bodyJson ?? null) };
        }),
      );
      setRows(entries);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to load conversations.');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
    return subscribeChatEvents(() => void load());
  }, [load]);

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <Text style={[styles.title, { color: theme.ink }]}>Chats</Text>
      {error !== null ? (
        <Pressable onPress={() => void load()} accessibilityRole="button">
          <Text style={{ color: theme.danger }}>{error} — tap to retry</Text>
        </Pressable>
      ) : null}
      {loading ? (
        <Text style={{ color: theme.muted }}>Loading conversations…</Text>
      ) : rows.length === 0 ? (
        <Text style={{ color: theme.muted }}>
          No conversations yet. Your encrypted chats will appear here.
        </Text>
      ) : (
        <FlatList
          data={rows}
          keyExtractor={(row) => row.conversation.id}
          renderItem={({ item }) => (
            <Pressable
              style={[styles.row, { borderBottomColor: theme.line }]}
              onPress={() =>
                router.push({ pathname: '/chat/[id]', params: { id: item.conversation.id } })
              }
              accessibilityRole="button"
            >
              <Text style={[styles.rowTitle, { color: theme.ink }]}>
                {item.conversation.name ?? 'Conversation'}
              </Text>
              <Text numberOfLines={1} style={{ color: theme.muted }}>
                {hidePreviews ? 'Message preview hidden' : item.preview || 'No messages yet'}
              </Text>
            </Pressable>
          )}
        />
      )}
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1, padding: 16 },
  title: { fontSize: 28, fontWeight: '700', marginBottom: 12 },
  row: { paddingVertical: 12, borderBottomWidth: StyleSheet.hairlineWidth },
  rowTitle: { fontSize: 16, fontWeight: '600', marginBottom: 4 },
});
