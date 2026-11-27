'use client';

import { useCallback, useEffect, useState } from 'react';
import { loadNotifications, markNotificationsRead, type NotificationWire } from './api';
import { useNotificationCount } from './notification-count';
import { errorMessage } from './shape';
import { SocialShell } from './social-shell';

/** Generic notification copy only: actor IDs and entity IDs are never rendered. */
export function notificationLabel(type: string): string {
  switch (type) {
    case 'follow':
      return 'Started following you';
    case 'follow_request':
      return 'Asked to follow you';
    case 'like':
      return 'Liked your post';
    case 'comment':
      return 'Commented on your post';
    case 'new_device':
      return 'A new device signed in';
    case 'group_added':
      return 'Added you to a group';
    default:
      return 'New notification';
  }
}

function timeLabel(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleString();
}

/** Notification inbox with a total unread count and a mark-all-read action. */
export function NotificationsScreen() {
  const setNavUnread = useNotificationCount((state) => state.setUnreadCount);
  const clearNavUnread = useNotificationCount((state) => state.clearUnread);
  const revision = useNotificationCount((state) => state.revision);
  const [items, setItems] = useState<NotificationWire[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [unreadCount, setUnreadCount] = useState(0);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(
    async (nextCursor?: string) => {
      const more = nextCursor !== undefined;
      if (more) {
        setLoadingMore(true);
      } else {
        setLoading(true);
      }
      setError(null);
      try {
        const result = await loadNotifications(more ? { cursor: nextCursor } : undefined);
        setItems((current) => (more ? [...current, ...result.items] : result.items));
        setCursor(result.next_cursor);
        setUnreadCount(result.unread_count);
        setNavUnread(result.unread_count);
      } catch (err) {
        setError(errorMessage(err, 'Unable to load notifications.'));
      } finally {
        setLoading(false);
        setLoadingMore(false);
      }
    },
    [setNavUnread],
  );

  useEffect(() => {
    void load();
  }, [load]);

  // A live notification frame only carries an id, so refetch the inbox rather
  // than guessing the new row's type or contents.
  useEffect(() => {
    if (revision > 0) {
      void load();
    }
  }, [load, revision]);

  async function markAllRead(): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      await markNotificationsRead();
      setUnreadCount(0);
      clearNavUnread();
      setItems((current) =>
        current.map((item) => ({
          ...item,
          read_at: item.read_at ?? new Date().toISOString(),
          unread: false,
        })),
      );
    } catch (err) {
      setError(errorMessage(err, 'Unable to mark notifications as read.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <SocialShell
      title="Notifications"
      lede="Generic activity alerts only — no private message contents are shown."
      aside={
        <span className="social-badge" data-testid="notification-unread-count">
          {unreadCount} unread
        </span>
      }
    >
      <div data-testid="notifications-page">
        <div className="notification-toolbar">
          <button
            className="btn btn-secondary"
            type="button"
            data-testid="mark-read"
            disabled={busy || unreadCount === 0}
            onClick={() => void markAllRead()}
          >
            Mark all as read
          </button>
        </div>

        {error !== null ? (
          <p className="form-error" role="alert">
            {error}
          </p>
        ) : null}
        {loading ? <p className="social-empty">Loading notifications…</p> : null}
        {!loading && items.length === 0 ? (
          <p className="social-empty">No notifications yet.</p>
        ) : null}

        <ul className="notification-list">
          {items.map((item) => (
            <li
              key={item.id}
              className={`card notification-item${item.unread ? ' notification-unread' : ''}`}
              data-testid="notification-item"
            >
              <strong data-testid="notification-label">{notificationLabel(item.type)}</strong>
              <span className="notification-meta" data-testid="notification-time">
                {timeLabel(item.created_at)}
              </span>
              {item.unread ? (
                <span className="social-badge" data-testid="notification-unread-dot">
                  New
                </span>
              ) : null}
            </li>
          ))}
        </ul>

        {cursor !== null ? (
          <button
            className="btn btn-secondary social-load-more"
            type="button"
            data-testid="notification-load-more"
            disabled={loadingMore}
            onClick={() => void load(cursor)}
          >
            {loadingMore ? 'Loading…' : 'Load more'}
          </button>
        ) : null}
      </div>
    </SocialShell>
  );
}
