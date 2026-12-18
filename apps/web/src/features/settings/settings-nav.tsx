'use client';

import Link from 'next/link';
import { useRouter } from 'next/navigation';
import { useSession } from '@/features/auth/session';

/** Shared settings navigation and sign-out control (Section 12.1). */
export function SettingsNav() {
  const router = useRouter();
  const logout = useSession((state) => state.logout);

  async function onSignOut(): Promise<void> {
    await logout();
    router.replace('/login');
  }

  return (
    <nav className="settings-nav" aria-label="Settings sections">
      <Link href="/app/settings/security">Security</Link>
      <Link href="/app/settings/devices">Devices &amp; sessions</Link>
      <Link href="/app/settings/account">Account &amp; data</Link>
      <Link href="/app/chats">Back to chats</Link>
      <button className="btn btn-secondary" type="button" onClick={() => void onSignOut()}>
        Sign out
      </button>
    </nav>
  );
}
