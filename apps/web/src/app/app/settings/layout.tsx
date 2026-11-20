import { SettingsNav } from '@/features/settings/settings-nav';
import type { ReactNode } from 'react';

export default function SettingsLayout({ children }: { children: ReactNode }) {
  return (
    <div className="settings-shell">
      <SettingsNav />
      {children}
    </div>
  );
}
