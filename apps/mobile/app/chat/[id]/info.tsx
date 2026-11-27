import { useLocalSearchParams, useRouter } from 'expo-router';
import { useEffect, useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import type { Conversation } from '@nova/api-client';
import { mobileSessionApi } from '@/api/client';
import { GroupManagement } from '@/groups/group-management';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function ChatInfoScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const { id } = useLocalSearchParams<{ id: string }>();
  const conversationId = Array.isArray(id) ? (id[0] ?? '') : (id ?? '');
  const currentUserId = useSession((state) => state.user?.id ?? '');
  const [conversation, setConversation] = useState<Conversation | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (conversationId === '') {
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const loaded = await mobileSessionApi.api.conversation(conversationId);
        if (!cancelled) {
          setConversation(loaded);
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Unable to load group info.');
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [conversationId]);

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <View style={[styles.header, { borderBottomColor: theme.line }]}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Back"
          onPress={() => router.back()}
        >
          <Text style={{ color: theme.accent, fontSize: 18 }}>‹ Back</Text>
        </Pressable>
        <Text style={[styles.title, { color: theme.ink }]}>Group info</Text>
      </View>
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
      {conversation === null ? (
        <Text style={{ color: theme.muted }}>Loading group info…</Text>
      ) : conversation.type !== 'group' ? (
        <ScrollView style={styles.content}>
          <Text style={{ color: theme.ink }}>This conversation is not a group.</Text>
        </ScrollView>
      ) : (
        <GroupManagement
          initialConversation={conversation}
          currentUserId={currentUserId}
          onChanged={setConversation}
        />
      )}
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    padding: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  title: { fontSize: 17, fontWeight: '600' },
  content: { padding: 16 },
});
