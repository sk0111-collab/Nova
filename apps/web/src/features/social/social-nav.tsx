'use client';

import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { useSession } from '@/features/auth/session';
import { useNotificationCount } from './notification-count';

/** Shared navigation for the authenticated social pages. */
export function SocialNav() {
  const pathname = usePathname();
  const username = useSession((state) => state.user?.username);
  const unreadCount = useNotificationCount((state) => state.unreadCount);
  const links = [
    { href: '/app/feed', label: 'Feed' },
    { href: '/app/chats', label: 'Chats' },
    { href: '/app/create', label: 'Create' },
    { href: '/app/explore', label: 'Explore' },
    { href: '/app/notifications', label: 'Notifications' },
    {
      href:
        username === undefined
          ? '/app/settings/security'
          : `/app/profile/${encodeURIComponent(username)}`,
      label: 'Profile',
    },
  ];

  return (
    <nav className="social-nav" aria-label="Nova sections">
      <span className="social-nav-brand">Nova</span>
      {links.map((link) => (
        <Link
          key={link.href}
          href={link.href}
          aria-current={pathname === link.href ? 'page' : undefined}
        >
          {link.label}
          {link.href === '/app/notifications' && unreadCount > 0 ? (
            <span className="social-badge" data-testid="nav-unread-badge">
              {unreadCount}
            </span>
          ) : null}
        </Link>
      ))}
      <Link className="social-nav-settings" href="/app/settings/security">
        Settings
      </Link>
    </nav>
  );
}
