import type { Conversation } from '@nova/api-client';
import { randomUUID } from 'expo-crypto';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { useCallback, useEffect, useRef, useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { parseBody, textBody } from '@/chat/message-body';
import { sendTextMessage } from '@/chat/send';
import { setActiveConversation, subscribeChatEvents } from '@/chat/events';
import { useDevice } from '@/devices/device-store';
import {
  applyMeta,
  listMessages,
  markMessageFailed,
  markMessageSent,
  storeOutgoingMessage,
  type LocalMessage,
} from '@/db/messages';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function ChatScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const { id } = useLocalSearchParams<{ id: string }>();
  const conversationId = Array.isArray(id) ? (id[0] ?? '') : (id ?? '');
  const user = useSession((state) => state.user);
  const deviceId = useDevice((state) => state.deviceId);
  const [conversation, setConversation] = useState<Conversation | null>(null);
  const [messages, setMessages] = useState<LocalMessage[]>([]);
  const [draft, setDraft] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const listRef = useRef<FlatList<LocalMessage>>(null);

  const refresh = useCallback(async () => {
    if (conversationId === '') {
      return;
    }
    const items = await listMessages(conversationId);
    setMessages(items);
    if (items.length > 0) {
      listRef.current?.scrollToIndex({ index: items.length - 1, animated: false });
    }
  }, [conversationId]);

  const reconcileMeta = useCallback(async () => {
    if (conversationId === '') {
      return;
    }
    try {
      const meta = await mobileSessionApi.api.meta(conversationId);
      await applyMeta(conversationId, meta.items);
      await refresh();
    } catch {
      // Best-effort: live receipt frames still advance ticks.
    }
  }, [conversationId, refresh]);

  useEffect(() => {
    if (conversationId === '') {
      return;
    }
    setActiveConversation(conversationId);
    let cancelled = false;
    void (async () => {
      try {
        const [conv, meta] = await Promise.all([
          mobileSessionApi.api.conversation(conversationId),
          mobileSessionApi.api.meta(conversationId),
        ]);
        await applyMeta(conversationId, meta.items);
        if (cancelled) {
          return;
        }
        setConversation(conv);
        await refresh();
      } catch (err) {
        if (!cancelled) {
          setNotice(err instanceof Error ? err.message : 'Unable to load this conversation.');
        }
      }
    })();
    const unsubscribe = subscribeChatEvents((event) => {
      if (
        event.kind === 'devices-changed' ||
        ('conversationId' in event && event.conversationId === conversationId)
      ) {
        void refresh();
      }
    });
    return () => {
      cancelled = true;
      unsubscribe();
      setActiveConversation(null);
    };
  }, [conversationId, refresh]);

  async function send(): Promise<void> {
    const text = draft.trim();
    if (text === '' || conversation === null || deviceId === null || user === null) {
      setNotice('This device is not ready yet. Please wait and try again.');
      return;
    }
    const clientMessageId = randomUUID();
    const bodyJson = textBody(text);
    setDraft('');
    setNotice(null);
    await storeOutgoingMessage({
      clientMessageId,
      conversationId,
      senderUserId: user.id,
      senderDeviceId: deviceId,
      bodyJson,
      sentAt: new Date().toISOString(),
    });
    await refresh();
    try {
      const result = await sendTextMessage({
        conversation,
        text,
        localDeviceId: deviceId,
        currentUserId: user.id,
        clientMessageId,
      });
      await markMessageSent(clientMessageId, result.messageId);
      await reconcileMeta();
    } catch (err) {
      await markMessageFailed(clientMessageId);
      setNotice(err instanceof Error ? err.message : 'Message could not be sent.');
    }
    await refresh();
  }

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <View style={[styles.header, { borderBottomColor: theme.line }]}>
        <Pressable onPress={() => router.back()} accessibilityRole="button">
          <Text style={{ color: theme.accent, fontSize: 18 }}>‹ Back</Text>
        </Pressable>
        <Text style={[styles.headerTitle, { color: theme.ink }]} numberOfLines={1}>
          {conversation?.name ?? 'Conversation'}
        </Text>
      </View>
      {notice !== null ? <Text style={{ color: theme.danger }}>{notice}</Text> : null}
      <FlatList
        ref={listRef}
        data={messages}
        keyExtractor={(message) => message.id}
        onScrollToIndexFailed={() => undefined}
        renderItem={({ item }) => {
          const mine = item.senderUserId === user?.id;
          const body = parseBody(item.bodyJson);
          return (
            <View
              style={[
                styles.bubble,
                {
                  backgroundColor: mine ? theme.bubbleMine : theme.bubbleTheirs,
                  alignSelf: mine ? 'flex-end' : 'flex-start',
                },
              ]}
            >
              <Text style={{ color: mine ? '#FFFFFF' : theme.ink }}>{body?.text ?? ''}</Text>
              <Text style={{ fontSize: 10, opacity: 0.7, color: mine ? '#FFFFFF' : theme.muted }}>
                {item.state}
              </Text>
            </View>
          );
        }}
      />
      <View style={styles.composer}>
        <TextInput
          style={[styles.input, { borderColor: theme.line, color: theme.ink }]}
          value={draft}
          onChangeText={setDraft}
          placeholder="Message"
          placeholderTextColor={theme.muted}
          onSubmitEditing={() => void send()}
        />
        <Pressable
          onPress={() => void send()}
          accessibilityRole="button"
          style={[styles.sendButton, { backgroundColor: theme.accent }]}
        >
          <Text style={{ color: '#FFFFFF', fontWeight: '600' }}>Send</Text>
        </Pressable>
      </View>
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
  headerTitle: { fontSize: 17, fontWeight: '600', flexShrink: 1 },
  bubble: { maxWidth: '80%', borderRadius: 12, padding: 10, margin: 6 },
  composer: { flexDirection: 'row', gap: 8, padding: 12, alignItems: 'center' },
  input: {
    flex: 1,
    borderWidth: 1,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 8,
  },
  sendButton: { borderRadius: 10, paddingHorizontal: 16, paddingVertical: 10 },
});
