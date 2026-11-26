import type { ReactNode } from 'react';
import { SocialNav } from './social-nav';

interface SocialShellProps {
  title: string;
  lede?: string;
  children: ReactNode;
  aside?: ReactNode;
}

/** Shared authenticated shell for the social pages (P8-T8). */
export function SocialShell({ title, lede, children, aside }: SocialShellProps) {
  return (
    <div className="social-page" data-testid="social-page">
      <SocialNav />
      <main className="social-main">
        <header className="social-header">
          <div>
            <h1 className="social-title">{title}</h1>
            {lede === undefined ? null : <p className="social-lede">{lede}</p>}
          </div>
          {aside}
        </header>
        {children}
      </main>
    </div>
  );
}
