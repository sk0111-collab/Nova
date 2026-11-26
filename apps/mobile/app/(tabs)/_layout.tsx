import { Redirect, Tabs } from 'expo-router';
import { useEffect } from 'react';
import { StyleSheet } from 'react-native';
import { mobileSessionApi } from '@/api/client';
import { useNotificationCount } from '@/social/notificationStore';
import { normalizeNotifications } from '@/social/normalize';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function TabLayout(): React.JSX.Element {
  const theme = useTheme();
  const status = useSession((state) => state.status);
  const unreadCount = useNotificationCount((state) => state.unreadCount);
  const setUnreadCount = useNotificationCount((state) => state.setUnreadCount);

  useEffect(() => {
    if (status !== 'authenticated') {
      return;
    }
    void mobileSessionApi.api
      .notifications()
      .then((result) => setUnreadCount(normalizeNotifications(result).unreadCount))
      .catch(() => undefined);
  }, [status, setUnreadCount]);

  if (status === 'anonymous') {
    return <Redirect href="/auth/login" />;
  }

  return (
    <Tabs
      screenOptions={{
        headerShown: false,
        tabBarActiveTintColor: theme.accent,
        tabBarInactiveTintColor: theme.muted,
        tabBarStyle: {
          backgroundColor: theme.surface,
          borderTopColor: theme.line,
        },
        tabBarLabelStyle: styles.tabBarLabel,
      }}
    >
      <Tabs.Screen name="index" options={{ title: 'Home' }} />
      <Tabs.Screen name="chats" options={{ title: 'Chats' }} />
      <Tabs.Screen name="create" options={{ title: 'Create' }} />
      <Tabs.Screen name="explore" options={{ title: 'Explore' }} />
      <Tabs.Screen
        name="notifications"
        options={{
          title: 'Alerts',
          ...(unreadCount > 0 ? { tabBarBadge: String(unreadCount) } : {}),
        }}
      />
      <Tabs.Screen name="profile" options={{ title: 'Profile' }} />
    </Tabs>
  );
}

const styles = StyleSheet.create({
  tabBarLabel: {
    fontSize: 11,
  },
});
