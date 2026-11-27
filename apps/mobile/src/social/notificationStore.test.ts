import { useNotificationCount } from './notificationStore';

describe('notification badge', () => {
  beforeEach(() => {
    useNotificationCount.setState({ unreadCount: 0, revision: 0 });
  });

  it('ticks on a live frame and yields to the authoritative count', () => {
    useNotificationCount.getState().received();
    expect(useNotificationCount.getState()).toMatchObject({ unreadCount: 1, revision: 1 });

    useNotificationCount.getState().setUnreadCount(3);
    expect(useNotificationCount.getState().unreadCount).toBe(3);
    expect(useNotificationCount.getState().revision).toBe(1);

    useNotificationCount.getState().clearUnread();
    expect(useNotificationCount.getState().unreadCount).toBe(0);
  });
});
