'use client';

import Link from 'next/link';
import { usePathname, useRouter } from 'next/navigation';
import type { ReactNode } from 'react';
import { useAdminSession } from '@/features/auth/admin-session';
import { canAccess, landingHref, ROUTE_LINKS, routesForRole, routeFromPath } from '@/lib/roles';

export function AuditBanner() {
  return (
    <p className="audit-banner" role="status">
      Admin actions are audited.
    </p>
  );
}

export function ConsoleShell({ children }: { children: ReactNode }) {
  const { session, signOut } = useAdminSession();
  const pathname = usePathname();
  const router = useRouter();

  if (session === null) {
    return (
      <main className="gate">
        <AuditBanner />
        <h1>Sign in required</h1>
        <p>Admin sessions are held in memory only and are not shared with Nova web.</p>
        <Link className="btn" href="/login">
          Go to admin sign in
        </Link>
      </main>
    );
  }

  const route = routeFromPath(pathname);
  if (route !== null && !canAccess(session.role, route)) {
    return (
      <main className="gate">
        <AuditBanner />
        <h1>Access denied</h1>
        <p>Your admin role cannot open this screen. The API will also reject the request.</p>
        <Link className="btn" href={landingHref(session.role)}>
          Return to console
        </Link>
      </main>
    );
  }

  return (
    <div className="console">
      <header className="topbar">
        <div>
          <strong>Nova Admin</strong>
          <span className="muted"> · {session.role.replace('_', ' ')}</span>
        </div>
        <button
          className="btn btn-secondary"
          type="button"
          onClick={() => {
            signOut();
            router.push('/login');
          }}
        >
          Sign out
        </button>
      </header>
      <AuditBanner />
      <div className="console-body">
        <nav aria-label="Admin sections">
          {routesForRole(session.role).map((item) => {
            const link = ROUTE_LINKS[item];
            const active = routeFromPath(pathname) === item;
            return (
              <Link
                key={item}
                href={link.href}
                className={active ? 'nav-link active' : 'nav-link'}
                data-testid={`nav-${item}`}
                aria-current={active ? 'page' : undefined}
              >
                {link.label}
              </Link>
            );
          })}
        </nav>
        <main className="content">{children}</main>
      </div>
    </div>
  );
}
