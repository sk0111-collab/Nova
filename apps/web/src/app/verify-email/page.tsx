import { Suspense } from 'react';
import { AuthCard } from '@/features/auth/auth-ui';
import { VerifyEmailForm } from '@/features/auth/verify-email-form';

export default function VerifyEmailPage() {
  return (
    <Suspense fallback={<AuthCard title="Verify your email">Please wait…</AuthCard>}>
      <VerifyEmailForm />
    </Suspense>
  );
}
