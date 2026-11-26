import { create } from 'zustand';

interface NotificationCountState {
  unreadCount: number;
  setUnreadCount(count: number): void;
  clearUnread(): void;
}

/** Navigation badge state; the authoritative count comes from /notifications. */
export const useNotificationCount = create<NotificationCountState>((set) => ({
  unreadCount: 0,
  setUnreadCount: (count) => set({ unreadCount: Math.max(0, count) }),
  clearUnread: () => set({ unreadCount: 0 }),
}));
