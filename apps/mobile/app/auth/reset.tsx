import { Link, useLocalSearchParams } from 'expo-router';
import { useState } from 'react';
import { View } from 'react-native';
import { AuthCard, FormError, FormNotice, LabeledInput, PrimaryButton } from '@/components/AuthUI';
import { mobileSessionApi } from '@/api/client';
import { useTheme } from '@/theme';

export default function ResetPasswordScreen(): React.JSX.Element {
  const theme = useTheme();
  const params = useLocalSearchParams<{ token?: string }>();
  const [token, setToken] = useState(params.token ?? '');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [localError, setLocalError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);

  async function onSubmit(): Promise<void> {
    setLocalError(null);
    if (!token.trim() || !newPassword) {
      setLocalError('Paste the reset token and choose a new password.');
      return;
    }
    if (newPassword !== confirmPassword) {
      setLocalError('Passwords do not match.');
      return;
    }
    setBusy(true);
    try {
      await mobileSessionApi.api.passwordReset(token.trim(), newPassword);
      setDone(true);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : 'Unable to reset your password.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <AuthCard
      title="Choose a new password"
      subtitle="All of your existing sessions will be signed out."
      footer={
        <View>
          <Link href="/auth/login" style={{ color: theme.accent }}>
            Back to sign in
          </Link>
        </View>
      }
    >
      <LabeledInput
        label="Reset token"
        value={token}
        onChangeText={setToken}
        autoCapitalize="none"
      />
      <LabeledInput
        label="New password"
        value={newPassword}
        onChangeText={setNewPassword}
        secureTextEntry
        autoComplete="new-password"
      />
      <LabeledInput
        label="Confirm password"
        value={confirmPassword}
        onChangeText={setConfirmPassword}
        secureTextEntry
        autoComplete="new-password"
      />
      <FormError message={localError} />
      {done ? (
        <FormNotice message="Password updated. Sign in with your new password." />
      ) : (
        <PrimaryButton label="Set new password" onPress={() => void onSubmit()} busy={busy} />
      )}
    </AuthCard>
  );
}
