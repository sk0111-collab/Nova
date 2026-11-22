import { useEffect, useState, type ReactNode } from 'react';
import { AppState, StyleSheet, Text } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { subscribeChatEvents } from '@/chat/events';
import { AuthCard, FormError, PrimaryButton } from '@/components/AuthUI';
import { useTheme } from '@/theme';
import { appLock } from './appLock';

/**
 * Gates opening the app when the local app lock is enabled (Section 12.3).
 * The lock re-engages every time the app leaves the foreground, and the
 * settings screen can trigger a re-check through `app-lock-changed`.
 */
export function AppLockGate({ children }: { children: ReactNode }): React.JSX.Element {
  const theme = useTheme();
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [unlocked, setUnlocked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    const check = async () => {
      const isEnabled = await appLock.isEnabled();
      if (!active) {
        return;
      }
      setEnabled(isEnabled);
      setUnlocked(!isEnabled);
    };
    void check();

    const subscription = AppState.addEventListener('change', (state) => {
      if (state === 'active') {
        void check();
      } else if (state === 'background') {
        setUnlocked(false);
      }
    });
    const unsubscribe = subscribeChatEvents((event) => {
      if (event.kind === 'app-lock-changed') {
        void check();
      }
    });

    return () => {
      active = false;
      subscription.remove();
      unsubscribe();
    };
  }, []);

  async function unlock(): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      const ok = await appLock.unlock();
      if (ok) {
        setUnlocked(true);
      } else {
        setError('Authentication was not completed. Try again.');
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to authenticate on this device.');
    } finally {
      setBusy(false);
    }
  }

  if (enabled === null) {
    return (
      <SafeAreaView style={[styles.loading, { backgroundColor: theme.bg }]}>
        <Text style={{ color: theme.muted }}>Checking app lock…</Text>
      </SafeAreaView>
    );
  }

  if (enabled && !unlocked) {
    return (
      <AuthCard
        title="Nova is locked"
        subtitle="Authenticate to open your encrypted conversations."
        footer={<PrimaryButton label="Unlock" busy={busy} onPress={() => void unlock()} />}
      >
        <FormError message={error} />
      </AuthCard>
    );
  }

  return <>{children}</>;
}

const styles = StyleSheet.create({
  loading: { flex: 1, alignItems: 'center', justifyContent: 'center' },
});
