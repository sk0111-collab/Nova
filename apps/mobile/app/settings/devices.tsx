import { ApiError, type Device, type Session } from '@nova/api-client';
import { useCallback, useEffect, useState } from 'react';
import { Alert, ScrollView, StyleSheet, Text, View } from 'react-native';
import { mobileSessionApi } from '@/api/client';
import { FormNotice, PrimaryButton } from '@/components/AuthUI';
import { subscribeChatEvents } from '@/chat/events';
import { useTheme } from '@/theme';

function messageOf(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

function formatDate(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

export default function DeviceSettingsScreen(): React.JSX.Element {
  const theme = useTheme();
  const [devices, setDevices] = useState<Device[]>([]);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const [deviceList, sessionList] = await Promise.all([
        mobileSessionApi.api.devices(),
        mobileSessionApi.api.sessions(),
      ]);
      setDevices(deviceList.items.filter((device) => device.status === 'active'));
      setSessions(sessionList.items);
      setError(null);
    } catch (err) {
      setError(messageOf(err, 'Unable to load devices and sessions.'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
    return subscribeChatEvents((event) => {
      if (event.kind === 'devices-changed') {
        void load();
      }
    });
  }, [load]);

  function confirmRevoke(kind: 'device' | 'session', id: string, label: string): void {
    Alert.alert(
      kind === 'device' ? 'Revoke device?' : 'Revoke session?',
      kind === 'device'
        ? `${label} will be signed out immediately and its encrypted mailbox will be cleared.`
        : 'That session will be signed out immediately. This device stays signed in.',
      [
        { text: 'Cancel', style: 'cancel' },
        {
          text: 'Revoke',
          style: 'destructive',
          onPress: () => void revoke(kind, id),
        },
      ],
    );
  }

  async function revoke(kind: 'device' | 'session', id: string): Promise<void> {
    setBusy(true);
    setNotice(null);
    try {
      if (kind === 'device') {
        await mobileSessionApi.api.revokeDevice(id);
      } else {
        await mobileSessionApi.api.revokeSession(id);
      }
      setNotice(kind === 'device' ? 'Device revoked.' : 'Session revoked.');
      await load();
    } catch (err) {
      setNotice(messageOf(err, 'The revoke request failed.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <ScrollView style={{ backgroundColor: theme.bg }} contentContainerStyle={styles.content}>
      <Text style={[styles.title, { color: theme.ink }]}>Devices and sessions</Text>
      <Text style={[styles.lede, { color: theme.muted }]}>
        Review where you are signed in and remove access you no longer recognize.
      </Text>
      <FormNotice message={notice} />
      {error !== null ? (
        <View style={styles.errorRow}>
          <Text style={{ color: theme.danger }}>{error}</Text>
          <PrimaryButton label="Try again" onPress={() => void load()} />
        </View>
      ) : null}
      {loading ? <Text style={{ color: theme.muted }}>Loading…</Text> : null}

      <Text style={[styles.section, { color: theme.ink }]}>Devices</Text>
      {devices.map((device) => (
        <View key={device.id} style={[styles.row, { borderBottomColor: theme.line }]}>
          <Text style={{ color: theme.ink, fontWeight: '600' }}>{device.name}</Text>
          <Text style={{ color: theme.muted }}>
            {device.platform} · added {formatDate(device.created_at)}
            {device.current ? ' · this device' : ''}
          </Text>
          {device.current ? null : (
            <PrimaryButton
              label="Revoke device"
              busy={busy}
              onPress={() => confirmRevoke('device', device.id, device.name)}
            />
          )}
        </View>
      ))}

      <Text style={[styles.section, { color: theme.ink }]}>Sessions</Text>
      {sessions.map((session) => (
        <View key={session.id} style={[styles.row, { borderBottomColor: theme.line }]}>
          <Text style={{ color: theme.ink, fontWeight: '600' }}>
            {session.client || 'Unknown client'}
            {session.current ? ' · current session' : ''}
          </Text>
          <Text style={{ color: theme.muted }}>
            {session.user_agent || 'Unknown browser'} · last used {formatDate(session.last_used_at)}
          </Text>
          {session.current ? null : (
            <PrimaryButton
              label="Revoke session"
              busy={busy}
              onPress={() =>
                confirmRevoke('session', session.id, session.client || 'Unknown client')
              }
            />
          )}
        </View>
      ))}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  content: { padding: 24 },
  title: { fontSize: 26, fontWeight: '700' },
  lede: { fontSize: 14, lineHeight: 20, marginBottom: 16 },
  section: { fontSize: 18, fontWeight: '700', marginTop: 24, marginBottom: 8 },
  row: { paddingVertical: 12, borderBottomWidth: StyleSheet.hairlineWidth },
  errorRow: { marginBottom: 12 },
});
