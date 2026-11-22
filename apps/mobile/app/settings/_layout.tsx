import { Redirect, Stack } from 'expo-router';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function SettingsLayout(): React.JSX.Element {
  const theme = useTheme();
  const status = useSession((state) => state.status);

  if (status === 'anonymous') {
    return <Redirect href="/auth/login" />;
  }

  return (
    <Stack screenOptions={{ headerShown: false, contentStyle: { backgroundColor: theme.bg } }}>
      <Stack.Screen name="index" />
      <Stack.Screen name="devices" />
      <Stack.Screen name="security" />
      <Stack.Screen name="privacy" />
      <Stack.Screen name="app-lock" />
    </Stack>
  );
}
