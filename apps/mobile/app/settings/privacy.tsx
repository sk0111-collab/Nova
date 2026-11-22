import { useRouter } from 'expo-router';
import { useEffect, useState } from 'react';
import { Alert, ScrollView, StyleSheet, Switch, Text, View } from 'react-native';
import { emitChatEvent } from '@/chat/events';
import { FormNotice, PrimaryButton } from '@/components/AuthUI';
import { clearAllMessages } from '@/db/messages';
import { preferences } from '@/settings/preferences';
import { useTheme } from '@/theme';

export default function PrivacySettingsScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const [hidePreviews, setHidePreviews] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    void preferences.hidePreviews().then(setHidePreviews);
  }, []);

  async function togglePreviews(value: boolean): Promise<void> {
    setHidePreviews(value);
    await preferences.setHidePreviews(value);
    emitChatEvent({ kind: 'message', conversationId: '' });
  }

  function confirmClear(): void {
    Alert.alert(
      'Clear local messages?',
      'Plaintext is removed from this device only. Messages remain encrypted on the server and will reappear in the chat history.',
      [
        { text: 'Cancel', style: 'cancel' },
        {
          text: 'Clear',
          style: 'destructive',
          onPress: () =>
            void clearAllMessages()
              .then(() => {
                emitChatEvent({ kind: 'message', conversationId: '' });
                setNotice('Local message plaintext cleared from this device.');
              })
              .catch(() => setNotice('Could not clear the local message store.')),
        },
      ],
    );
  }

  return (
    <ScrollView style={{ backgroundColor: theme.bg }} contentContainerStyle={styles.content}>
      <Text style={[styles.title, { color: theme.ink }]}>Privacy</Text>
      <Text style={[styles.lede, { color: theme.muted }]}>
        Nova stores only ciphertext on the server; decrypted message text lives in this device's
        encrypted local database.
      </Text>
      <FormNotice message={notice} />

      <View style={[styles.row, { borderBottomColor: theme.line }]}>
        <View style={styles.rowText}>
          <Text style={{ color: theme.ink, fontWeight: '600' }}>Hide message previews</Text>
          <Text style={{ color: theme.muted }}>Blank chat-list previews when the app is open.</Text>
        </View>
        <Switch
          value={hidePreviews}
          onValueChange={(value) => void togglePreviews(value)}
          accessibilityLabel="Hide message previews"
        />
      </View>

      <View style={[styles.row, { borderBottomColor: theme.line }]}>
        <View style={styles.rowText}>
          <Text style={{ color: theme.ink, fontWeight: '600' }}>App lock</Text>
          <Text style={{ color: theme.muted }}>
            Require biometric or device passcode to open Nova.
          </Text>
        </View>
        <PrimaryButton label="Configure" onPress={() => router.push('/settings/app-lock')} />
      </View>

      <View style={styles.section}>
        <Text style={[styles.sectionTitle, { color: theme.ink }]}>Local data</Text>
        <Text style={{ color: theme.muted }}>
          Clearing the local cache removes decrypted text from this device. It does not delete
          messages for anyone else.
        </Text>
        <PrimaryButton label="Clear local messages" onPress={confirmClear} />
      </View>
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
  section: { marginTop: 24 },
  sectionTitle: { fontSize: 18, fontWeight: '700', marginBottom: 8 },
});
