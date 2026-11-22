import { ApiError, type TotpSetup } from '@nova/api-client';
import { useState } from 'react';
import { ScrollView, StyleSheet, Text, View } from 'react-native';
import { mobileSessionApi } from '@/api/client';
import { FormError, FormNotice, LabeledInput, PrimaryButton } from '@/components/AuthUI';
import { useTheme } from '@/theme';

function messageOf(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

export default function SecuritySettingsScreen(): React.JSX.Element {
  const theme = useTheme();
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [totpSetup, setTotpSetup] = useState<TotpSetup | null>(null);
  const [totpCode, setTotpCode] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [disablePassword, setDisablePassword] = useState('');
  const [disableCode, setDisableCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  async function run(action: () => Promise<void>, success: string): Promise<void> {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await action();
      setNotice(success);
    } catch (err) {
      setError(messageOf(err, 'The request could not be completed.'));
    } finally {
      setBusy(false);
    }
  }

  async function changePassword(): Promise<void> {
    if (newPassword.length < 12) {
      setError('Use at least 12 characters for the new password.');
      return;
    }
    if (newPassword !== confirmPassword) {
      setError('The new passwords do not match.');
      return;
    }
    await run(async () => {
      await mobileSessionApi.api.passwordChange(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
    }, 'Password changed. Other sessions were signed out.');
  }

  async function confirmTotp(): Promise<void> {
    if (!/^[0-9]{6}$|^[A-Za-z0-9]{16}$/.test(totpCode.trim())) {
      setError('Enter a 6-digit code or a recovery code.');
      return;
    }
    await run(async () => {
      const result = await mobileSessionApi.api.mfaTotpConfirm(totpCode.trim());
      setRecoveryCodes(result.recovery_codes);
      setTotpSetup(null);
      setTotpCode('');
    }, 'TOTP enabled. Save your recovery codes now.');
  }

  async function disableTotp(): Promise<void> {
    if (disablePassword.length === 0 || disableCode.trim().length === 0) {
      setError('Enter your password and a current TOTP code.');
      return;
    }
    await run(async () => {
      await mobileSessionApi.api.mfaTotpDisable(disablePassword, disableCode.trim());
      setDisablePassword('');
      setDisableCode('');
      setRecoveryCodes(null);
    }, 'TOTP disabled.');
  }

  return (
    <ScrollView style={{ backgroundColor: theme.bg }} contentContainerStyle={styles.content}>
      <Text style={[styles.title, { color: theme.ink }]}>Security</Text>
      <Text style={[styles.lede, { color: theme.muted }]}>
        Manage the credentials and second factors used to sign in to Nova.
      </Text>
      <FormError message={error} />
      <FormNotice message={notice} />

      <View style={styles.section}>
        <Text style={[styles.sectionTitle, { color: theme.ink }]}>Change password</Text>
        <Text style={{ color: theme.muted }}>
          Changing your password signs out your other sessions.
        </Text>
        <LabeledInput
          label="Current password"
          value={currentPassword}
          onChangeText={setCurrentPassword}
          secureTextEntry
          autoComplete="current-password"
        />
        <LabeledInput
          label="New password"
          value={newPassword}
          onChangeText={setNewPassword}
          secureTextEntry
          autoComplete="new-password"
        />
        <LabeledInput
          label="Confirm new password"
          value={confirmPassword}
          onChangeText={setConfirmPassword}
          secureTextEntry
          autoComplete="new-password"
        />
        <PrimaryButton label="Change password" busy={busy} onPress={() => void changePassword()} />
      </View>

      <View style={styles.section}>
        <Text style={[styles.sectionTitle, { color: theme.ink }]}>Authenticator app (TOTP)</Text>
        <Text style={{ color: theme.muted }}>
          Enabling TOTP adds a code step to password sign-in. Recovery codes are shown once.
        </Text>
        {totpSetup === null ? (
          <PrimaryButton
            label="Start TOTP setup"
            busy={busy}
            onPress={() =>
              void run(
                async () => setTotpSetup(await mobileSessionApi.api.mfaTotpSetup()),
                'Enter the secret in your authenticator, then confirm a code.',
              )
            }
          />
        ) : (
          <>
            <Text selectable style={{ color: theme.ink }}>
              Secret: {totpSetup.secret}
            </Text>
            <LabeledInput
              label="6-digit code"
              value={totpCode}
              onChangeText={setTotpCode}
              keyboardType="default"
              autoComplete="one-time-code"
            />
            <PrimaryButton label="Confirm TOTP" busy={busy} onPress={() => void confirmTotp()} />
          </>
        )}
        {recoveryCodes !== null ? (
          <View style={styles.recovery}>
            <Text style={{ color: theme.ink, fontWeight: '700' }}>Recovery codes</Text>
            <Text style={{ color: theme.muted }}>
              Store these somewhere safe. Each code works once.
            </Text>
            {recoveryCodes.map((code) => (
              <Text key={code} selectable style={{ color: theme.ink }}>
                {code}
              </Text>
            ))}
          </View>
        ) : null}
        <LabeledInput
          label="Disable TOTP — password"
          value={disablePassword}
          onChangeText={setDisablePassword}
          secureTextEntry
          autoComplete="current-password"
        />
        <LabeledInput
          label="Disable TOTP — current code"
          value={disableCode}
          onChangeText={setDisableCode}
          autoComplete="one-time-code"
        />
        <PrimaryButton label="Disable TOTP" busy={busy} onPress={() => void disableTotp()} />
      </View>

      <View style={styles.section}>
        <Text style={[styles.sectionTitle, { color: theme.ink }]}>Passkeys</Text>
        <Text style={{ color: theme.muted }}>
          Passkeys can be added from the web app; mobile sign-in accepts passkeys started there.
        </Text>
      </View>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  content: { padding: 24 },
  title: { fontSize: 26, fontWeight: '700' },
  lede: { fontSize: 14, lineHeight: 20, marginBottom: 16 },
  section: { marginTop: 24 },
  sectionTitle: { fontSize: 18, fontWeight: '700', marginBottom: 8 },
  recovery: { marginVertical: 16 },
});
