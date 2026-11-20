'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Conversation } from '@nova/api-client';
import { useDevice } from '@/features/devices/device-store';
import { useSession } from '@/features/auth/session';
import { api } from '@/lib/api/client';
import { base64ToBytes } from '@/lib/crypto/encoding';
import {
  applyMeta,
  listMessages,
  markMessageFailed,
  markMessageSending,
  markMessageSent,
  storeOutgoingMessage,
  type LocalMessage,
} from '@/lib/db/messages';
import { Composer } from './composer';
import { getCrypto } from './crypto';
import { setActiveConversation, subscribeChatEvents } from './events';
import { MessageBubble } from './message-bubble';
import { parseBody, textBody } from './message-body';
import { sendTextMessage } from './send';

type LoadState = 'loading' | 'ready' | 'error';

export function ChatRoom({ conversationId }: { conversationId: string }) {
  const router = useRouter();
  const user = useSession((state) => state.user);
  const logout = useSession((state) => state.logout);
  const deviceId = useDevice((state) => state.deviceId);
  const [conversation, setConversation] = useState<Conversation | null>(null);
  const [messages, setMessages] = useState<LocalMessage[]>([]);
  const [loadState, setLoadState] = useState<LoadState>('loading');
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [safetyNumber, setSafetyNumber] = useState<string | null>(null);
  const messagesEnd = useRef<HTMLDivElement>(null);

  const refreshMessages = useCallback(async () => {
    const items = await listMessages(conversationId);
    setMessages(items);
    messagesEnd.current?.scrollIntoView({ block: 'end' });
  }, [conversationId]);

  /**
   * Receipt frames are the primary tick signal, but they can race the local
   * send confirmation. The content-free meta endpoint is the authoritative
   * fallback, so reconcile periodically while the conversation is open.
   */
  const reconcileMeta = useCallback(async () => {
    try {
      const meta = await api.meta(conversationId);
      await applyMeta(conversationId, meta.items);
      await refreshMessages();
    } catch {
      // Best-effort: live receipt frames still advance ticks.
    }
  }, [conversationId, refreshMessages]);

  useEffect(() => {
    setActiveConversation(conversationId);
    let cancelled = false;

    async function load() {
      setLoadState('loading');
      setError(null);
      try {
        const [conv, meta] = await Promise.all([
          api.conversation(conversationId),
          api.meta(conversationId),
        ]);
        await applyMeta(conversationId, meta.items);
        if (cancelled) {
          return;
        }
        setConversation(conv);
        await refreshMessages();
        if (!cancelled) {
          setLoadState('ready');
        }
        void loadSafetyNumber(conv, user?.id).then((value) => {
          if (!cancelled) {
            setSafetyNumber(value);
          }
        });
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Unable to load this conversation.');
          setLoadState('error');
        }
      }
    }

    void load();
    const reconcileTimer = setInterval(() => {
      if (!cancelled) {
        void reconcileMeta();
      }
    }, 3_000);
    const unsubscribe = subscribeChatEvents((event) => {
      if (event.conversationId === conversationId) {
        void refreshMessages();
      }
    });
    return () => {
      cancelled = true;
      clearInterval(reconcileTimer);
      unsubscribe();
      setActiveConversation(null);
    };
  }, [conversationId, reconcileMeta, refreshMessages, user?.id]);

  async function send(text: string, retryOf?: LocalMessage) {
    if (conversation === null || deviceId === null || user === null) {
      setNotice('This device is not ready yet. Please wait and try again.');
      return;
    }
    const clientMessageId = retryOf?.id ?? crypto.randomUUID();
    const bodyJson = retryOf?.bodyJson ?? textBody(text);
    const sentAt = retryOf?.sentAt ?? new Date().toISOString();
    setNotice(null);

    if (retryOf === undefined) {
      await storeOutgoingMessage({
        clientMessageId,
        conversationId,
        senderUserId: user.id,
        senderDeviceId: deviceId,
        bodyJson,
        sentAt,
      });
    } else {
      await markMessageSending(clientMessageId);
    }
    await refreshMessages();

    try {
      const result = await sendTextMessage({
        conversation,
        text: parseBody(bodyJson)?.text ?? '',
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
    await refreshMessages();
  }

  async function onSignOut() {
    await logout();
    router.replace('/login');
  }

  const title =
    conversation?.name ??
    conversation?.members
      .filter((member) => member.user_id !== user?.id)
      .map((member) => member.display_name || member.username)
      .join(', ') ??
    'Conversation';

  return (
    <main className="app-shell">
      <header className="chat-topbar">
        <Link href="/app/chats" className="back-link" aria-label="Back to conversations">
          ‹
        </Link>
        <strong>Nova</strong>
        <div className="chat-topbar-right">
          <span style={{ color: 'var(--muted)' }}>{user?.display_name ?? user?.username}</span>
          <button className="btn btn-secondary" onClick={onSignOut}>
            Sign out
          </button>
        </div>
      </header>

      <div className="chat-shell">
        <section className="chat-main" aria-label={`Chat with ${title}`}>
          <header className="chat-header">
            {safetyNumber !== null ? (
              <span
                className="safety-lock"
                role="img"
                aria-label={`Verified safety number ${safetyNumber}`}
                title={`Safety number: ${safetyNumber}`}
              >
                🔒
              </span>
            ) : (
              <span
                className="safety-lock"
                role="img"
                aria-label="Encrypted chat"
                title="Encrypted"
              >
                🔒
              </span>
            )}
            <h1 style={{ fontSize: 18, margin: 0 }}>{title}</h1>
          </header>

          {notice !== null ? (
            <div className="chat-notice" role="alert">
              {notice}
            </div>
          ) : null}

          {loadState === 'loading' ? (
            <div className="chat-messages" role="status">
              <p>Loading messages…</p>
            </div>
          ) : loadState === 'error' ? (
            <div className="chat-messages" role="alert">
              <p>{error}</p>
            </div>
          ) : (
            <div className="chat-messages" aria-live="polite">
              {messages.length === 0 ? (
                <p className="chat-empty">No messages yet. Say hello!</p>
              ) : (
                messages.map((message) => (
                  <MessageBubble
                    key={message.id}
                    message={message}
                    isMine={message.senderUserId === user?.id}
                    onRetry={(failed) => void send('', failed)}
                  />
                ))
              )}
              <div ref={messagesEnd} />
            </div>
          )}

          <Composer onSend={(text) => send(text)} disabled={loadState !== 'ready'} />
        </section>
      </div>
    </main>
  );
}

async function loadSafetyNumber(
  conversation: Conversation,
  currentUserId: string | undefined,
): Promise<string | null> {
  const other = conversation.members.find((member) => member.user_id !== currentUserId);
  if (other === undefined || currentUserId === undefined) {
    return null;
  }
  try {
    const { engine, store } = await getCrypto();
    const localIdentity = await store.get('nova:identity_public');
    const bundles = await api.bundles(other.user_id);
    const remote = bundles.devices[0];
    if (localIdentity === null || remote === undefined) {
      return null;
    }
    return engine.safetyNumber(localIdentity, base64ToBytes(remote.identity_key));
  } catch {
    return null;
  }
}
