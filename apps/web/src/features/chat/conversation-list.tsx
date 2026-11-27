'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useCallback, useEffect, useState } from 'react';
import type { Conversation } from '@nova/api-client';
import { useSession } from '@/features/auth/session';
import { api } from '@/lib/api/client';
import { latestMessage } from '@/lib/db/messages';
import { subscribeChatEvents } from './events';
import { previewText } from './message-body';

type LoadState = 'loading' | 'ready' | 'error';

export function ConversationList() {
  const router = useRouter();
  const user = useSession((state) => state.user);
  const logout = useSession((state) => state.logout);
  const [state, setState] = useState<LoadState>('loading');
  const [conversations, setConversations] = useState<Conversation[]>([]);
  const [previews, setPreviews] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const page = await api.conversations();
      const entries = await Promise.all(
        page.items.map(async (conversation) => {
          const message = await latestMessage(conversation.id);
          return [conversation.id, previewText(message?.bodyJson ?? null)] as const;
        }),
      );
      setConversations(page.items);
      setPreviews(Object.fromEntries(entries));
      setError(null);
      setState('ready');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to load conversations.');
      setState('error');
    }
  }, []);

  useEffect(() => {
    void load();
    return subscribeChatEvents(() => void load());
  }, [load]);

  async function onSignOut() {
    await logout();
    router.replace('/login');
  }

  return (
    <main className="app-shell">
      <header className="chat-topbar">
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
        <section className="chat-sidebar" aria-label="Conversations">
          <div className="chat-sidebar-header">
            <h1>Chats</h1>
            <Link href="/app/chats/new" className="btn btn-secondary" data-testid="new-group-link">
              New group
            </Link>
          </div>
          {state === 'loading' ? (
            <p role="status" style={{ padding: 'var(--space-4)' }}>
              Loading conversations…
            </p>
          ) : state === 'error' ? (
            <div role="alert" style={{ padding: 'var(--space-4)' }}>
              <p>{error}</p>
              <button className="btn btn-secondary" type="button" onClick={() => void load()}>
                Try again
              </button>
            </div>
          ) : conversations.length === 0 ? (
            <div style={{ padding: 'var(--space-4)', color: 'var(--muted)' }}>
              <h2>No conversations yet</h2>
              <p>Your encrypted chats will appear here.</p>
            </div>
          ) : (
            <ul className="conversation-list">
              {conversations.map((conversation) => {
                const title =
                  conversation.name ??
                  conversation.members
                    .filter((member) => member.user_id !== user?.id)
                    .map((member) => member.display_name || member.username)
                    .join(', ') ??
                  'Conversation';
                const groupLabel =
                  conversation.type === 'group' ? `${conversation.members.length} members` : null;
                return (
                  <li key={conversation.id}>
                    <Link className="conversation-item" href={`/app/chats/${conversation.id}`}>
                      <span className="conversation-title">
                        {title}
                        {groupLabel !== null ? (
                          <span className="group-badge">{groupLabel}</span>
                        ) : null}
                      </span>
                      <span className="conversation-preview">
                        {previews[conversation.id] || 'No messages yet'}
                      </span>
                    </Link>
                  </li>
                );
              })}
            </ul>
          )}
        </section>

        <section className="chat-placeholder">
          <div style={{ textAlign: 'center', color: 'var(--muted)' }}>
            <h2>Select a chat</h2>
            <p>Choose a conversation to start messaging.</p>
          </div>
        </section>
      </div>
    </main>
  );
}
