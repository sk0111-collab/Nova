import { Stack } from 'expo-router';
import { StatusBar } from 'expo-status-bar';
import { useEffect } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import { SafeAreaProvider } from 'react-native-safe-area-context';
import { startRealtime, stopRealtime } from '@/chat/realtime';
import { useDevice } from '@/devices/device-store';
import { registerPushToken } from '@/push/register';
import { AppLockGate } from '@/settings/AppLockGate';
import { useSession } from '@/session/session';
import { ThemeProvider, useTheme } from '@/theme';

function CenteredMessage({
  label,
  error,
  onRetry,
}: {
  label: string;
  error?: string;
  onRetry?: () => void;
}): React.JSX.Element {
  const theme = useTheme();
  return (
    <View style={[styles.loading, { backgroundColor: theme.bg }]}>
      {error === undefined ? <ActivityIndicator color={theme.accent} /> : null}
      <Text style={{ color: theme.ink, textAlign: 'center', marginTop: 12 }}>{label}</Text>
      {error !== undefined && onRetry !== undefined ? (
        <Text style={{ color: theme.muted, textAlign: 'center', marginTop: 8 }}>{error}</Text>
      ) : null}
      {onRetry !== undefined ? (
        <Text
          onPress={onRetry}
          style={{ color: theme.accent, marginTop: 20, fontWeight: '600' }}
          accessibilityRole="button"
        >
          Try again
        </Text>
      ) : null}
    </View>
  );
}

function AppNavigation(): React.JSX.Element {
  const theme = useTheme();
  const status = useSession((state) => state.status);
  const bootstrap = useSession((state) => state.bootstrap);
  const deviceStatus = useDevice((state) => state.status);
  const deviceId = useDevice((state) => state.deviceId);
  const deviceError = useDevice((state) => state.error);
  const ensureDevice = useDevice((state) => state.ensure);
  const retryDevice = useDevice((state) => state.retry);

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

  useEffect(() => {
    if (status === 'authenticated') {
      void ensureDevice();
    }
  }, [status, ensureDevice]);

  useEffect(() => {
    if (status === 'authenticated' && deviceStatus === 'ready' && deviceId !== null) {
      startRealtime(deviceId);
      void registerPushToken(deviceId);
    } else {
      stopRealtime();
    }
  }, [status, deviceStatus, deviceId]);

  useEffect(() => () => stopRealtime(), []);

  if (status === 'loading') {
    return <CenteredMessage label="Loading…" />;
  }

  if (status === 'authenticated') {
    if (deviceStatus === 'idle' || deviceStatus === 'registering') {
      return <CenteredMessage label="Preparing this device…" />;
    }
    if (deviceStatus === 'error') {
      return (
        <CenteredMessage
          label="Could not prepare this device."
          error={deviceError ?? 'Unable to prepare this device.'}
          onRetry={() => void retryDevice()}
        />
      );
    }
  }

  return (
    <AppLockGate>
      <Stack
        screenOptions={{
          headerShown: false,
          contentStyle: { backgroundColor: theme.bg },
        }}
      >
        <Stack.Screen name="(tabs)" />
        <Stack.Screen name="chat/[id]" />
        <Stack.Screen name="chat/[id]/info" />
        <Stack.Screen name="chat/new-group" />
        <Stack.Screen name="story/[id]" />
        <Stack.Screen name="story/views" />
        <Stack.Screen name="user/[id]" />
        <Stack.Screen name="settings" />
        <Stack.Screen name="auth" />
      </Stack>
      <StatusBar style="auto" />
    </AppLockGate>
  );
}

export default function RootLayout(): React.JSX.Element {
  return (
    <SafeAreaProvider>
      <ThemeProvider>
        <AppNavigation />
      </ThemeProvider>
    </SafeAreaProvider>
  );
}

const styles = StyleSheet.create({
  loading: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    padding: 24,
  },
});
