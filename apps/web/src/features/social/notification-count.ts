import { create } from 'zustand';

interface NotificationCountState {
  unreadCount: number;
  /** Increments on every live notification so open screens can refetch. */
  revision: number;
  setUnreadCount(count: number): void;
  clearUnread(): void;
  received(): void;
}

/** Navigation badge state; the authoritative count comes from /notifications. */
export const useNotificationCount = create<NotificationCountState>((set) => ({
  unreadCount: 0,
  revision: 0,
  setUnreadCount: (count) => set({ unreadCount: Math.max(0, count) }),
  clearUnread: () => set({ unreadCount: 0 }),
  received: () =>
    set((state) => ({ unreadCount: state.unreadCount + 1, revision: state.revision + 1 })),
}));
