import { Redirect, Stack } from 'expo-router';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function AuthLayout(): React.JSX.Element {
  const theme = useTheme();
  const status = useSession((state) => state.status);

  if (status === 'authenticated') {
    return <Redirect href="/(tabs)" />;
  }

  return (
    <Stack screenOptions={{ headerShown: false, contentStyle: { backgroundColor: theme.bg } }}>
      <Stack.Screen name="login" />
      <Stack.Screen name="register" />
      <Stack.Screen name="verify" />
      <Stack.Screen name="forgot" />
      <Stack.Screen name="reset" />
    </Stack>
  );
}
