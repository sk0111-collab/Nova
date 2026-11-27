'use client';

import { useRouter } from 'next/navigation';
import { useState } from 'react';
import type { Conversation, GroupRole, SearchUser } from '@nova/api-client';
import { api } from '@/lib/api/client';
import { ConfirmDialog } from '@/features/settings/confirm-dialog';
import { emitChatEvent } from './events';
import { groupEventText } from './group-events';

interface GroupManagementProps {
  conversation: Conversation;
  currentUserId: string;
  onChanged(conversation: Conversation): void;
}

type PendingAction = { kind: 'leave' } | { kind: 'remove'; userId: string; label: string };

/** Owner/admin controls and the group's content-free system-event history. */
export function GroupManagement({ conversation, currentUserId, onChanged }: GroupManagementProps) {
  const router = useRouter();
  const [name, setName] = useState(conversation.name ?? '');
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<SearchUser[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<PendingAction | null>(null);

  const canManage = conversation.role === 'owner' || conversation.role === 'admin';
  const canSetRole = conversation.role === 'owner';
  const existing = new Set(conversation.members.map((member) => member.user_id));
  existing.add(currentUserId);

  function changed(next: Conversation): void {
    onChanged(next);
    emitChatEvent({ kind: 'group-changed', conversationId: next.id });
  }

  async function rename(): Promise<void> {
    if (!canManage || name.trim() === '' || name === conversation.name) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      changed(await api.renameGroup(conversation.id, { name: name.trim() }));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to rename the group.');
    } finally {
      setBusy(false);
    }
  }

  async function search(): Promise<void> {
    const term = query.trim();
    if (term === '') {
      setResults([]);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const response = await api.searchUsers(term);
      setResults(response.items.filter((user) => !existing.has(user.id)));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to search users.');
    } finally {
      setBusy(false);
    }
  }

  async function add(userId: string): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      changed(await api.addGroupMembers(conversation.id, { user_ids: [userId] }));
      setResults((current) => current.filter((user) => user.id !== userId));
      setQuery('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to add the member.');
    } finally {
      setBusy(false);
    }
  }

  async function changeRole(userId: string, role: GroupRole): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      changed(await api.setGroupRole(conversation.id, userId, { role }));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to change the role.');
    } finally {
      setBusy(false);
    }
  }

  async function confirmPending(): Promise<void> {
    if (pending === null) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api.removeGroupMember(
        conversation.id,
        pending.kind === 'leave' ? currentUserId : pending.userId,
      );
      setPending(null);
      if (pending.kind === 'leave') {
        emitChatEvent({ kind: 'group-changed', conversationId: conversation.id });
        router.push('/app/chats');
      } else {
        const refreshed = await api.conversation(conversation.id);
        changed(refreshed);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to update membership.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="group-panel" data-testid="group-info-page" aria-label="Group management">
      <h2>Group settings</h2>
      {error !== null ? <p role="alert">{error}</p> : null}

      {canManage ? (
        <div className="group-form">
          <label htmlFor="group-rename">Group name</label>
          <div className="group-inline">
            <input
              id="group-rename"
              data-testid="rename-group-input"
              value={name}
              maxLength={100}
              onChange={(event) => setName(event.target.value)}
            />
            <button
              className="btn btn-secondary"
              type="button"
              data-testid="rename-group-button"
              onClick={() => void rename()}
              disabled={busy || name.trim() === '' || name === conversation.name}
            >
              Rename
            </button>
          </div>
        </div>
      ) : null}

      <h3>Members ({conversation.members.length})</h3>
      <ul className="group-members">
        {conversation.members.map((member) => {
          const removable =
            canManage &&
            member.user_id !== currentUserId &&
            (conversation.role === 'owner' || (member.role !== 'owner' && member.role !== 'admin'));
          return (
            <li className="group-member" data-testid="group-member-row" key={member.user_id}>
              <span>{member.display_name || member.username}</span>
              <span className="group-role">{member.role ?? 'member'}</span>
              {canSetRole ? (
                <select
                  aria-label={`Role for ${member.display_name || member.username}`}
                  data-testid="role-select"
                  value={member.role ?? 'member'}
                  onChange={(event) =>
                    void changeRole(member.user_id, event.target.value as GroupRole)
                  }
                  disabled={busy}
                >
                  <option value="owner">owner</option>
                  <option value="admin">admin</option>
                  <option value="member">member</option>
                </select>
              ) : null}
              {removable ? (
                <button
                  className="btn btn-secondary"
                  type="button"
                  data-testid="remove-member"
                  onClick={() =>
                    setPending({
                      kind: 'remove',
                      userId: member.user_id,
                      label: member.display_name || member.username,
                    })
                  }
                >
                  Remove
                </button>
              ) : null}
            </li>
          );
        })}
      </ul>

      {canManage ? (
        <div className="group-form">
          <label htmlFor="group-member-search">Add a member</label>
          <div className="group-inline">
            <input
              id="group-member-search"
              data-testid="add-member-search"
              value={query}
              placeholder="Search by username"
              onChange={(event) => setQuery(event.target.value)}
            />
            <button
              className="btn btn-secondary"
              type="button"
              data-testid="member-search-button"
              onClick={() => void search()}
              disabled={busy}
            >
              Search
            </button>
          </div>
          {results.length > 0 ? (
            <ul className="group-search-results">
              {results.map((user) => (
                <li key={user.id}>
                  <span>{user.display_name || user.username}</span>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    data-testid="member-search-result"
                    onClick={() => void add(user.id)}
                    disabled={busy}
                  >
                    Add
                  </button>
                </li>
              ))}
            </ul>
          ) : null}
        </div>
      ) : null}

      <button
        className="btn btn-secondary"
        type="button"
        data-testid="leave-group"
        onClick={() => setPending({ kind: 'leave' })}
        disabled={busy}
      >
        Leave group
      </button>

      <h3>System messages</h3>
      <ul className="group-events">
        {(conversation.events ?? []).map((event) => (
          <li data-testid="group-event" key={event.id}>
            {groupEventText(event, currentUserId)}
          </li>
        ))}
      </ul>

      {pending !== null ? (
        <ConfirmDialog
          title={pending.kind === 'leave' ? 'Leave this group?' : `Remove ${pending.label}?`}
          description="They will stop receiving new encrypted messages in this group."
          confirmLabel={pending.kind === 'leave' ? 'Leave group' : 'Remove member'}
          busy={busy}
          onConfirm={() => void confirmPending()}
          onCancel={() => setPending(null)}
        />
      ) : null}
    </section>
  );
}
