'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { Conversation } from '@nova/api-client';
import { useDevice } from '@/features/devices/device-store';
import {
  isDeviceVerified,
  listKnownDevices,
  markDeviceVerified,
} from '@/features/devices/identity';
import { safetyNumberForBase64 } from '@/features/devices/safety';
import { SafetyNumberCard } from '@/features/devices/safety-number-card';
import { useSession } from '@/features/auth/session';
import { api } from '@/lib/api/client';
import {
  applyMeta,
  listMessages,
  markMessageFailed,
  markMessageSending,
  markMessageSent,
  storeOutgoingMessage,
  storeSystemMessage,
  type LocalMessage,
} from '@/lib/db/messages';
import { Composer } from './composer';
import { emitChatEvent, setActiveConversation, subscribeChatEvents } from './events';
import { groupEventText } from './group-events';
import { uploadEncryptedFile } from './media';
import { MessageBubble } from './message-bubble';
import { mediaBody, textBody } from './message-body';
import { sendEncryptedBody } from './send';

type LoadState = 'loading' | 'ready' | 'error';

interface IdentityAlert {
  deviceId: string;
  deviceName: string;
  number: string | null;
  verified: boolean;
}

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
  const [identityAlert, setIdentityAlert] = useState<IdentityAlert | null>(null);
  const messagesEnd = useRef<HTMLDivElement>(null);
  const conversationRef = useRef<Conversation | null>(null);

  const refreshMessages = useCallback(async () => {
    const items = await listMessages(conversationId);
    setMessages(items);
    messagesEnd.current?.scrollIntoView({ block: 'end' });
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

  /** Uses only locally pinned identities, so this never burns a one-time prekey. */
  const refreshSafetyNumber = useCallback(
    async (conversation: Conversation) => {
      const others = conversation.members.filter((member) => member.user_id !== user?.id);
      for (const member of others) {
        const devices = await listKnownDevices(member.user_id);
        for (const record of devices) {
          const number = await safetyNumberForBase64(record.identityKey);
          if (number !== null) {
            setSafetyNumber(number);
            return;
          }
        }
      }
      setSafetyNumber(null);
    },
    [user?.id],
  );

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
        conversationRef.current = conv;
        setConversation(conv);
        await syncGroupEvents(conv);
        await refreshMessages();
        if (!cancelled) {
          setLoadState('ready');
        }
        void refreshSafetyNumber(conv);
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
      if (event.kind === 'devices-changed') {
        const loaded = conversationRef.current;
        if (loaded !== null) {
          void refreshSafetyNumber(loaded);
        }
        void refreshMessages();
        return;
      }
      if (event.conversationId !== conversationId) {
        return;
      }
      if (event.kind === 'group-changed') {
        void load();
        return;
      }
      if (event.kind === 'identity-change') {
        void (async () => {
          const number = await safetyNumberForBase64(event.identityKey);
          const verified = await isDeviceVerified(event.deviceId);
          if (!cancelled) {
            setSafetyNumber(number);
            setIdentityAlert({
              deviceId: event.deviceId,
              deviceName: event.deviceName,
              number,
              verified,
            });
          }
        })();
      }
      void refreshMessages();
    });
    return () => {
      cancelled = true;
      clearInterval(reconcileTimer);
      unsubscribe();
      setActiveConversation(null);
    };
  }, [
    conversationId,
    reconcileMeta,
    refreshMessages,
    refreshSafetyNumber,
    syncGroupEvents,
    user?.id,
  ]);

  async function sendBody(bodyJson: string, retryOf?: LocalMessage) {
    if (conversation === null || deviceId === null || user === null) {
      setNotice('This device is not ready yet. Please wait and try again.');
      return;
    }
    const clientMessageId = retryOf?.id ?? crypto.randomUUID();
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
      // Group membership can change while the room is open. Refetch before
      // deriving recipient devices so a stale member list cannot cause a
      // device_mismatch or target a removed member (Section 8.5).
      let currentConversation = conversation;
      if (conversation.type === 'group') {
        currentConversation = await api.conversation(conversationId);
        conversationRef.current = currentConversation;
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
    await refreshMessages();
  }

  async function send(text: string, retryOf?: LocalMessage) {
    await sendBody(retryOf?.bodyJson ?? textBody(text), retryOf);
  }

  async function sendFile(file: File) {
    if (conversation === null || user === null) {
      setNotice('This device is not ready yet. Please wait and try again.');
      return;
    }
    setNotice(null);
    try {
      const metadata = await uploadEncryptedFile(api, conversation.id, file);
      await sendBody(mediaBody(metadata));
    } catch (err) {
      setNotice(err instanceof Error ? err.message : 'Attachment could not be sent.');
    }
  }

  async function verifyIdentityAlert() {
    if (identityAlert === null) {
      return;
    }
    await markDeviceVerified(identityAlert.deviceId);
    setIdentityAlert({ ...identityAlert, verified: true });
    emitChatEvent({ kind: 'devices-changed' });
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
          <Link href="/app/settings/security" className="settings-link" aria-label="Settings">
            Settings
          </Link>
          <button className="btn btn-secondary" onClick={onSignOut}>
            Sign out
          </button>
        </div>
      </header>

      <div className="chat-shell">
        <section className="chat-main" aria-label={`Chat with ${title}`}>
          <header className="chat-header">
            <Link
              href={`/app/chats/${conversationId}/info`}
              className="safety-lock"
              data-testid="conversation-info-link"
              aria-label={conversation?.type === 'group' ? 'Group info' : 'View safety numbers'}
              title={
                safetyNumber === null ? 'View safety numbers' : `Safety number: ${safetyNumber}`
              }
            >
              {conversation?.type === 'group' ? 'ⓘ' : '🔒'}
            </Link>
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

          <Composer
            onSend={(text) => send(text)}
            onSendFile={(file) => sendFile(file)}
            disabled={loadState !== 'ready'}
          />
        </section>
      </div>

      {identityAlert !== null ? (
        <div className="modal-backdrop" role="presentation">
          <section
            className="modal"
            role="dialog"
            aria-modal="true"
            aria-labelledby="identity-alert-title"
          >
            <h2 id="identity-alert-title">Verify safety number</h2>
            <p>{identityAlert.deviceName} added a new device. Verify the safety number.</p>
            {identityAlert.number === null ? (
              <p role="status">Safety number unavailable on this device.</p>
            ) : (
              <SafetyNumberCard
                number={identityAlert.number}
                verified={identityAlert.verified}
                onVerify={identityAlert.verified ? undefined : () => void verifyIdentityAlert()}
              />
            )}
            <div className="modal-actions">
              <Link href={`/app/chats/${conversationId}/info`}>Open conversation info</Link>
              <button
                className="btn btn-secondary"
                type="button"
                onClick={() => setIdentityAlert(null)}
              >
                Dismiss
              </button>
            </div>
          </section>
        </div>
      ) : null}
    </main>
  );
}
