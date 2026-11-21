import { Link } from 'expo-router';
import { useState } from 'react';
import { View } from 'react-native';
import { FormError, AuthCard, LabeledInput, PrimaryButton } from '@/components/AuthUI';
import { useTheme } from '@/theme';
import { useSession } from '@/session/session';

export default function LoginScreen(): React.JSX.Element {
  const theme = useTheme();
  const { login, mfaVerify, error, mfaTicket, clearError } = useSession();
  const [identifier, setIdentifier] = useState('');
  const [password, setPassword] = useState('');
  const [code, setCode] = useState('');
  const [localError, setLocalError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function onSubmit(): Promise<void> {
    clearError();
    if (!identifier.trim() || !password) {
      setLocalError('Enter your email or username and password.');
      return;
    }
    setLocalError(null);
    setBusy(true);
    try {
      await login(identifier.trim(), password);
    } catch {
      // The session store surfaces the API error message.
    } finally {
      setBusy(false);
    }
  }

  async function onMfaSubmit(): Promise<void> {
    clearError();
    if (!code.trim()) {
      setLocalError('Enter the code from your authenticator app.');
      return;
    }
    setLocalError(null);
    setBusy(true);
    await mfaVerify(code.trim());
    setBusy(false);
  }

  if (mfaTicket) {
    return (
      <AuthCard
        title="Two-factor authentication"
        subtitle="Enter a code from your authenticator app."
      >
        <LabeledInput
          label="Verification code"
          value={code}
          onChangeText={setCode}
          autoComplete="one-time-code"
          autoCapitalize="none"
        />
        <FormError message={error ?? localError} />
        <PrimaryButton label="Verify" onPress={() => void onMfaSubmit()} busy={busy} />
      </AuthCard>
    );
  }

  return (
    <AuthCard
      title="Welcome back"
      subtitle="Sign in to your encrypted conversations."
      footer={
        <View>
          <Link href="/auth/register" style={{ color: theme.accent }}>
            Create an account
          </Link>
        </View>
      }
    >
      <LabeledInput
        label="Email or username"
        value={identifier}
        onChangeText={setIdentifier}
        autoCapitalize="none"
        autoComplete="username"
      />
      <LabeledInput
        label="Password"
        value={password}
        onChangeText={setPassword}
        secureTextEntry
        autoComplete="current-password"
      />
      <FormError message={error ?? localError} />
      <PrimaryButton label="Sign in" onPress={() => void onSubmit()} busy={busy} />
      <View style={{ marginTop: 16 }}>
        <Link href="/auth/forgot" style={{ color: theme.accent }}>
          Forgot your password?
        </Link>
      </View>
    </AuthCard>
  );
}
