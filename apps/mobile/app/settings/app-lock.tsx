import { useCallback, useEffect, useState } from 'react';
import { ScrollView, StyleSheet, Switch, Text, View } from 'react-native';
import { emitChatEvent } from '@/chat/events';
import { FormError, FormNotice, PrimaryButton } from '@/components/AuthUI';
import { appLock } from '@/settings/appLock';
import { useTheme } from '@/theme';

export default function AppLockScreen(): React.JSX.Element {
  const theme = useTheme();
  const [available, setAvailable] = useState(false);
  const [enabled, setEnabled] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    const [isAvailable, isEnabled] = await Promise.all([
      appLock.isAvailable(),
      appLock.isEnabled(),
    ]);
    setAvailable(isAvailable);
    setEnabled(isEnabled);
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  async function toggle(value: boolean): Promise<void> {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      if (value) {
        await appLock.enable();
      } else {
        await appLock.disable();
      }
      setEnabled(value);
      setNotice(value ? 'App lock enabled.' : 'App lock disabled.');
      emitChatEvent({ kind: 'app-lock-changed' });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'The app lock setting could not be changed.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <ScrollView style={{ backgroundColor: theme.bg }} contentContainerStyle={styles.content}>
      <Text style={[styles.title, { color: theme.ink }]}>App lock</Text>
      <Text style={[styles.lede, { color: theme.muted }]}>
        Require biometric authentication or your device passcode to open Nova. The lock engages
        immediately and each time the app returns from the background.
      </Text>
      <FormError message={error} />
      <FormNotice message={notice} />

      <View style={[styles.row, { borderBottomColor: theme.line }]}>
        <View style={styles.rowText}>
          <Text style={{ color: theme.ink, fontWeight: '600' }}>Lock the app on open</Text>
          <Text style={{ color: theme.muted }}>
            {available
              ? 'This device has an enrolled biometric or passcode.'
              : 'No biometric or passcode is enrolled on this device.'}
          </Text>
        </View>
        <Switch
          value={enabled}
          disabled={!available || busy}
          onValueChange={(value) => void toggle(value)}
          accessibilityLabel="Lock the app on open"
        />
      </View>

      {available ? null : (
        <Text style={{ color: theme.muted, marginTop: 16 }}>
          Set up a screen lock in your device settings, then return here to enable app lock.
        </Text>
      )}

      {enabled ? (
        <View style={styles.check}>
          <PrimaryButton
            label="Test unlock prompt"
            onPress={() => {
              void appLock.unlock().then((ok) => {
                setNotice(ok ? 'Biometric prompt succeeded.' : 'Biometric prompt was cancelled.');
                setError(ok ? null : 'Authentication was not completed.');
              });
            }}
          />
        </View>
      ) : null}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  content: { padding: 24 },
  title: { fontSize: 26, fontWeight: '700' },
  lede: { fontSize: 14, lineHeight: 20, marginBottom: 16 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 12,
    paddingVertical: 16,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  rowText: { flexShrink: 1 },
  check: { marginTop: 24 },
});
