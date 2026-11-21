import { Link } from 'expo-router';
import { useState } from 'react';
import { View } from 'react-native';
import { AuthCard, FormError, FormNotice, LabeledInput, PrimaryButton } from '@/components/AuthUI';
import { mobileSessionApi } from '@/api/client';
import { useTheme } from '@/theme';

export default function RegisterScreen(): React.JSX.Element {
  const theme = useTheme();
  const [email, setEmail] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [localError, setLocalError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);

  async function onSubmit(): Promise<void> {
    setLocalError(null);
    if (!email.trim() || !username.trim() || !password) {
      setLocalError('Complete every field to create your account.');
      return;
    }
    if (password !== confirmPassword) {
      setLocalError('Passwords do not match.');
      return;
    }
    setBusy(true);
    try {
      await mobileSessionApi.api.register({
        email: email.trim(),
        username: username.trim(),
        password,
      });
      setDone(true);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : 'Unable to create your account.');
    } finally {
      setBusy(false);
    }
  }

  if (done) {
    return (
      <AuthCard
        title="Check your email"
        subtitle="We sent a verification link to your inbox."
        footer={
          <View>
            <Link href="/auth/login" style={{ color: theme.accent }}>
              Back to sign in
            </Link>
          </View>
        }
      >
        <FormNotice message="Open the link in the email, then paste its token on the Verify screen to confirm your address." />
        <Link href="/auth/verify" style={{ color: theme.accent }}>
          Verify email
        </Link>
      </AuthCard>
    );
  }

  return (
    <AuthCard
      title="Create your account"
      subtitle="End-to-end encrypted messaging starts here."
      footer={
        <View>
          <Link href="/auth/login" style={{ color: theme.accent }}>
            Already have an account? Sign in
          </Link>
        </View>
      }
    >
      <LabeledInput
        label="Email"
        value={email}
        onChangeText={setEmail}
        keyboardType="email-address"
        autoCapitalize="none"
        autoComplete="email"
      />
      <LabeledInput
        label="Username"
        value={username}
        onChangeText={setUsername}
        autoCapitalize="none"
        autoComplete="username"
      />
      <LabeledInput
        label="Password"
        value={password}
        onChangeText={setPassword}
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
      <PrimaryButton label="Create account" onPress={() => void onSubmit()} busy={busy} />
    </AuthCard>
  );
}
