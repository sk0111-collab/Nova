import { create } from 'zustand';

interface NotificationState {
  unreadCount: number;
  setUnreadCount(count: number): void;
  clearUnread(): void;
}

/** Tab badge state; the authoritative unread count always comes from /notifications. */
export const useNotificationCount = create<NotificationState>((set) => ({
  unreadCount: 0,
  setUnreadCount: (count) => set({ unreadCount: Math.max(0, count) }),
  clearUnread: () => set({ unreadCount: 0 }),
}));
