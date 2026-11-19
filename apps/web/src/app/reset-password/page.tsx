import { Suspense } from 'react';
import { AuthCard } from '@/features/auth/auth-ui';
import { ResetPasswordForm } from '@/features/auth/reset-password-form';

export default function ResetPasswordPage() {
  return (
    <Suspense fallback={<AuthCard title="Choose a new password">Please wait…</AuthCard>}>
      <ResetPasswordForm />
    </Suspense>
  );
}
