import { create } from 'zustand';

interface NotificationState {
  unreadCount: number;
  /** Increments on a live frame so an open inbox can refetch. */
  revision: number;
  setUnreadCount(count: number): void;
  clearUnread(): void;
  received(): void;
}

/** Tab badge state; the authoritative unread count always comes from /notifications. */
export const useNotificationCount = create<NotificationState>((set) => ({
  unreadCount: 0,
  revision: 0,
  setUnreadCount: (count) => set({ unreadCount: Math.max(0, count) }),
  clearUnread: () => set({ unreadCount: 0 }),
  received: () =>
    set((state) => ({ unreadCount: state.unreadCount + 1, revision: state.revision + 1 })),
}));
