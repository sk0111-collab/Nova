import { Link } from 'expo-router';
import { useState } from 'react';
import { View } from 'react-native';
import { AuthCard, FormError, FormNotice, LabeledInput, PrimaryButton } from '@/components/AuthUI';
import { mobileSessionApi } from '@/api/client';
import { useTheme } from '@/theme';

export default function ForgotPasswordScreen(): React.JSX.Element {
  const theme = useTheme();
  const [email, setEmail] = useState('');
  const [localError, setLocalError] = useState<string | null>(null);
  const [sent, setSent] = useState(false);
  const [busy, setBusy] = useState(false);

  async function onSubmit(): Promise<void> {
    setLocalError(null);
    if (!email.trim()) {
      setLocalError('Enter your email address.');
      return;
    }
    setBusy(true);
    try {
      await mobileSessionApi.api.passwordForgot(email.trim());
    } finally {
      // The response is intentionally generic to avoid account enumeration.
      setBusy(false);
      setSent(true);
    }
  }

  return (
    <AuthCard
      title="Reset your password"
      subtitle="We will email you a reset link if the account exists."
      footer={
        <View>
          <Link href="/auth/login" style={{ color: theme.accent }}>
            Remembered it? Sign in
          </Link>
        </View>
      }
    >
      {sent ? (
        <FormNotice message="If that email belongs to an account, a reset link is on its way." />
      ) : (
        <>
          <LabeledInput
            label="Email"
            value={email}
            onChangeText={setEmail}
            keyboardType="email-address"
            autoCapitalize="none"
            autoComplete="email"
          />
          <FormError message={localError} />
          <PrimaryButton label="Send reset link" onPress={() => void onSubmit()} busy={busy} />
        </>
      )}
    </AuthCard>
  );
}
