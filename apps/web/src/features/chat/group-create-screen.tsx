'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useState } from 'react';
import type { SearchUser } from '@nova/api-client';
import { useSession } from '@/features/auth/session';
import { api } from '@/lib/api/client';

/** Creates a group with 1–255 other members (Section 8.4). */
export function GroupCreateScreen() {
  const router = useRouter();
  const user = useSession((state) => state.user);
  const [name, setName] = useState('');
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<SearchUser[]>([]);
  const [selected, setSelected] = useState<SearchUser[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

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
      const chosen = new Set(selected.map((item) => item.id));
      setResults(response.items.filter((item) => item.id !== user?.id && !chosen.has(item.id)));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to search users.');
    } finally {
      setBusy(false);
    }
  }

  async function create(): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      const group = await api.createGroup({
        type: 'group',
        name: name.trim(),
        member_ids: selected.map((item) => item.id),
      });
      router.push(`/app/chats/${group.id}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to create the group.');
      setBusy(false);
    }
  }

  return (
    <main className="app-shell">
      <header className="chat-topbar">
        <Link href="/app/chats" className="back-link" aria-label="Back to chats">
          ‹
        </Link>
        <strong>New group</strong>
      </header>
      <section className="info-page" data-testid="group-create-page">
        <h1>Create a group</h1>
        {error !== null ? <p role="alert">{error}</p> : null}
        <div className="group-form">
          <label htmlFor="group-name">Group name</label>
          <input
            id="group-name"
            data-testid="group-name"
            value={name}
            maxLength={100}
            onChange={(event) => setName(event.target.value)}
          />
        </div>
        <div className="group-form">
          <label htmlFor="group-member-search">Add members</label>
          <div className="group-inline">
            <input
              id="group-member-search"
              data-testid="group-member-search"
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
              {results.map((item) => (
                <li key={item.id}>
                  <span>{item.display_name || item.username}</span>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    data-testid="member-search-result"
                    onClick={() => {
                      setSelected((current) => [...current, item]);
                      setResults((current) => current.filter((result) => result.id !== item.id));
                    }}
                  >
                    Add
                  </button>
                </li>
              ))}
            </ul>
          ) : null}
        </div>
        {selected.length > 0 ? (
          <ul className="group-selected" data-testid="group-selected">
            {selected.map((item) => (
              <li key={item.id}>
                <span>{item.display_name || item.username}</span>
                <button
                  className="btn btn-secondary"
                  type="button"
                  onClick={() =>
                    setSelected((current) => current.filter((member) => member.id !== item.id))
                  }
                >
                  Remove
                </button>
              </li>
            ))}
          </ul>
        ) : null}
        <button
          className="btn"
          type="button"
          data-testid="create-group"
          onClick={() => void create()}
          disabled={busy || name.trim() === '' || selected.length === 0}
        >
          Create group
        </button>
      </section>
    </main>
  );
}
