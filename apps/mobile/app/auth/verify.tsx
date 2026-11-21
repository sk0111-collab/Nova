import { Link, useLocalSearchParams } from 'expo-router';
import { useEffect, useRef, useState } from 'react';
import { View } from 'react-native';
import { AuthCard, FormError, FormNotice, LabeledInput, PrimaryButton } from '@/components/AuthUI';
import { mobileSessionApi } from '@/api/client';
import { useTheme } from '@/theme';

type VerifyState = 'idle' | 'verifying' | 'success' | 'error';

export default function VerifyScreen(): React.JSX.Element {
  const theme = useTheme();
  const params = useLocalSearchParams<{ token?: string }>();
  const [token, setToken] = useState(params.token ?? '');
  const [state, setState] = useState<VerifyState>(params.token ? 'verifying' : 'idle');
  const [error, setError] = useState<string | null>(null);
  // Deep links can trigger the effect twice (Fast Refresh / Strict Mode); the
  // single-use verification token must be consumed exactly once.
  const request = useRef<Promise<void> | null>(null);

  async function verify(value: string): Promise<void> {
    setError(null);
    setState('verifying');
    try {
      await mobileSessionApi.api.verifyEmail(value);
      setState('success');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'This link is invalid or has expired.');
      setState('error');
    }
  }

  useEffect(() => {
    const deepLinkToken = params.token;
    if (!deepLinkToken) {
      return;
    }
    if (!request.current) {
      request.current = verify(deepLinkToken);
    }
  }, [params.token]);

  async function onSubmit(): Promise<void> {
    if (!token.trim()) {
      setError('Paste the token from your verification email.');
      setState('error');
      return;
    }
    await verify(token.trim());
  }

  return (
    <AuthCard
      title="Verify your email"
      subtitle="Confirming your address unlocks sign-in."
      footer={
        <View>
          <Link href="/auth/login" style={{ color: theme.accent }}>
            Back to sign in
          </Link>
        </View>
      }
    >
      {state === 'success' ? (
        <FormNotice message="Your email is verified. You can now sign in." />
      ) : null}
      {state === 'error' ? <FormError message={error} /> : null}
      {state === 'verifying' ? <FormNotice message="Please wait…" /> : null}
      {state !== 'success' ? (
        <>
          <LabeledInput
            label="Verification token"
            value={token}
            onChangeText={setToken}
            autoCapitalize="none"
            editable={!params.token}
          />
          <PrimaryButton
            label="Verify email"
            onPress={() => void onSubmit()}
            busy={state === 'verifying'}
          />
        </>
      ) : null}
    </AuthCard>
  );
}
