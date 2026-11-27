import type { Conversation } from '@nova/api-client';
import { randomUUID } from 'expo-crypto';
import { useLocalSearchParams, useRouter } from 'expo-router';
import { useCallback, useEffect, useRef, useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { mediaBody, parseBody, textBody } from '@/chat/message-body';
import { MediaPreview } from '@/chat/media-preview';
import { uploadEncryptedFile, type PickedFile } from '@/chat/media';
import { pickDocument, pickImage } from '@/chat/pickers';
import { sendEncryptedBody } from '@/chat/send';
import { useVoiceRecorder } from '@/chat/voice';
import { setActiveConversation, subscribeChatEvents } from '@/chat/events';
import { useDevice } from '@/devices/device-store';
import {
  applyMeta,
  listMessages,
  markMessageFailed,
  markMessageSent,
  storeOutgoingMessage,
  storeSystemMessage,
  type LocalMessage,
} from '@/db/messages';
import { groupEventText } from '@/groups/event-text';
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
  const [busy, setBusy] = useState(false);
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

  const syncGroupEvents = useCallback(
    async (conversation: Conversation) => {
      if (conversation.type !== 'group' || conversation.events === undefined) {
        return;
      }
      for (const event of conversation.events) {
        await storeSystemMessage({
          conversationId: conversation.id,
          senderUserId: event.actor_user_id,
          senderDeviceId: `group-event:${event.actor_user_id}`,
          text: groupEventText(event, user?.id),
          occurredAt: event.created_at,
          eventId: event.id,
        });
      }
    },
    [user?.id],
  );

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
        await syncGroupEvents(conv);
        await refresh();
      } catch (err) {
        if (!cancelled) {
          setNotice(err instanceof Error ? err.message : 'Unable to load this conversation.');
        }
      }
    })();
    const unsubscribe = subscribeChatEvents((event) => {
      if (event.kind === 'group-changed' && event.conversationId === conversationId) {
        void (async () => {
          try {
            const updated = await mobileSessionApi.api.conversation(conversationId);
            if (!cancelled) {
              setConversation(updated);
              await syncGroupEvents(updated);
              await refresh();
            }
          } catch {
            // The next full load or send will reconcile membership.
          }
        })();
        return;
      }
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
  }, [conversationId, refresh, syncGroupEvents]);

  const sendBody = useCallback(
    async (bodyJson: string): Promise<void> => {
      if (conversation === null || deviceId === null || user === null) {
        setNotice('This device is not ready yet. Please wait and try again.');
        return;
      }
      const clientMessageId = randomUUID();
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
        // Membership can change while the chat is open. Refetch groups before
        // deriving recipient devices so removed members are never targeted.
        let currentConversation = conversation;
        if (conversation.type === 'group') {
          currentConversation = await mobileSessionApi.api.conversation(conversationId);
          setConversation(currentConversation);
          await syncGroupEvents(currentConversation);
        }
        const result = await sendEncryptedBody({
          conversation: currentConversation,
          bodyJson,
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
    },
    [conversation, conversationId, deviceId, user, reconcileMeta, refresh, syncGroupEvents],
  );

  async function send(): Promise<void> {
    const text = draft.trim();
    if (text === '' || conversation === null || deviceId === null || user === null) {
      setNotice('This device is not ready yet. Please wait and try again.');
      return;
    }
    setDraft('');
    setBusy(true);
    try {
      await sendBody(textBody(text));
    } finally {
      setBusy(false);
    }
  }

  const sendMedia = useCallback(
    async (file: PickedFile): Promise<void> => {
      if (conversation === null) {
        setNotice('This device is not ready yet. Please wait and try again.');
        return;
      }
      setBusy(true);
      setNotice(null);
      try {
        const metadata = await uploadEncryptedFile(mobileSessionApi.api, conversation.id, file);
        await sendBody(mediaBody(metadata, file.type.startsWith('audio/') ? 'Voice note' : ''));
      } catch (err) {
        setNotice(err instanceof Error ? err.message : 'Attachment could not be sent.');
      } finally {
        setBusy(false);
      }
    },
    [conversation, sendBody],
  );

  const voice = useVoiceRecorder(sendMedia);

  async function pickAndSendImage(): Promise<void> {
    setBusy(true);
    try {
      const file = await pickImage();
      if (file !== null) {
        await sendMedia(file);
      }
    } catch (err) {
      setNotice(err instanceof Error ? err.message : 'Image could not be selected.');
    } finally {
      setBusy(false);
    }
  }

  async function pickAndSendDocument(): Promise<void> {
    setBusy(true);
    try {
      const file = await pickDocument();
      if (file !== null) {
        await sendMedia(file);
      }
    } catch (err) {
      setNotice(err instanceof Error ? err.message : 'File could not be selected.');
    } finally {
      setBusy(false);
    }
  }

  async function toggleVoice(): Promise<void> {
    try {
      if (voice.recording) {
        await voice.stop();
      } else {
        await voice.start();
      }
    } catch (err) {
      setNotice(err instanceof Error ? err.message : 'Voice note could not be recorded.');
    }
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
        {conversation?.type === 'group' ? (
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Group info"
            onPress={() =>
              router.push({ pathname: '/chat/[id]/info', params: { id: conversationId } })
            }
          >
            <Text style={{ color: theme.accent, fontSize: 20 }}>ⓘ</Text>
          </Pressable>
        ) : null}
      </View>
      {notice !== null ? <Text style={{ color: theme.danger }}>{notice}</Text> : null}
      <FlatList
        ref={listRef}
        data={messages}
        keyExtractor={(message) => message.id}
        onScrollToIndexFailed={() => undefined}
        renderItem={({ item }) => {
          const mine = item.senderUserId === user?.id;
          const parsed = parseBody(item.bodyJson);
          if (parsed?.type === 'system') {
            return (
              <View
                accessibilityRole="status"
                style={[styles.systemMessage, { backgroundColor: theme.surface }]}
              >
                <Text style={{ color: theme.muted, textAlign: 'center' }}>{parsed.body}</Text>
              </View>
            );
          }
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
              {parsed?.type === 'media' ? <MediaPreview metadata={parsed.media} /> : null}
              <Text style={{ color: mine ? '#FFFFFF' : theme.ink }}>{parsed?.body ?? ''}</Text>
              <Text style={{ fontSize: 10, opacity: 0.7, color: mine ? '#FFFFFF' : theme.muted }}>
                {item.state}
              </Text>
            </View>
          );
        }}
      />
      <View style={styles.composer}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Send image"
          disabled={busy}
          onPress={() => void pickAndSendImage()}
          style={[styles.iconButton, { borderColor: theme.line }]}
        >
          <Text style={{ color: theme.accent }}>🖼</Text>
        </Pressable>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Send file"
          disabled={busy}
          onPress={() => void pickAndSendDocument()}
          style={[styles.iconButton, { borderColor: theme.line }]}
        >
          <Text style={{ color: theme.accent }}>📎</Text>
        </Pressable>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={voice.recording ? 'Stop recording' : 'Record voice note'}
          disabled={busy && !voice.recording}
          onPress={() => void toggleVoice()}
          style={[styles.iconButton, { borderColor: theme.line }]}
        >
          <Text style={{ color: voice.recording ? theme.danger : theme.accent }}>
            {voice.recording ? '■' : '🎙'}
          </Text>
        </Pressable>
        <TextInput
          style={[styles.input, { borderColor: theme.line, color: theme.ink }]}
          value={draft}
          onChangeText={setDraft}
          placeholder="Message"
          placeholderTextColor={theme.muted}
          onSubmitEditing={() => void send()}
        />
        <Pressable
          disabled={busy || draft.trim() === ''}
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
  systemMessage: { alignSelf: 'center', borderRadius: 10, padding: 8, margin: 6, maxWidth: '90%' },
  composer: { flexDirection: 'row', gap: 6, padding: 12, alignItems: 'center' },
  iconButton: {
    width: 36,
    height: 36,
    borderWidth: 1,
    borderRadius: 10,
    alignItems: 'center',
    justifyContent: 'center',
  },
  input: {
    flex: 1,
    borderWidth: 1,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 8,
  },
  sendButton: { borderRadius: 10, paddingHorizontal: 16, paddingVertical: 10 },
});
