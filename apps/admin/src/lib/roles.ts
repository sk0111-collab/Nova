export const ADMIN_ROLES = [
  'support',
  'moderator',
  'trust_safety',
  'security',
  'operations',
  'admin',
  'super_admin',
] as const;

export type AdminRole = (typeof ADMIN_ROLES)[number];

export const CONSOLE_ROUTES = [
  'dashboard',
  'users',
  'reports',
  'security',
  'audit',
  'admins',
] as const;

export type ConsoleRoute = (typeof CONSOLE_ROUTES)[number];

/**
 * These sets mirror the backend's explicit role sets exactly. There is no
 * implicit ladder: `security` cannot read reports and `moderator` cannot read
 * the dashboard. UI hiding is convenience; the API remains the authority.
 */
export const ROUTE_ROLES: Record<ConsoleRoute, readonly AdminRole[]> = {
  dashboard: ['support', 'operations', 'admin', 'super_admin'],
  users: ['support', 'operations', 'admin', 'super_admin'],
  reports: ['moderator', 'trust_safety', 'admin', 'super_admin'],
  security: ['security', 'admin', 'super_admin'],
  audit: ['admin', 'super_admin'],
  admins: ['super_admin'],
};

export const ROUTE_LINKS: Record<ConsoleRoute, { href: string; label: string }> = {
  dashboard: { href: '/dashboard', label: 'Dashboard' },
  users: { href: '/users', label: 'Users' },
  reports: { href: '/reports', label: 'Reports' },
  security: { href: '/security', label: 'Security events' },
  audit: { href: '/audit-logs', label: 'Audit logs' },
  admins: { href: '/admins', label: 'Admin management' },
};

export function canAccess(role: AdminRole | null, route: ConsoleRoute): boolean {
  return role !== null && ROUTE_ROLES[route].includes(role);
}

export function routesForRole(role: AdminRole | null): ConsoleRoute[] {
  if (role === null) {
    return [];
  }
  return CONSOLE_ROUTES.filter((route) => canAccess(role, route));
}

/** Sends each role to its first authorized screen instead of a denied landing page. */
export function landingHref(role: AdminRole | null): string {
  const [first] = routesForRole(role);
  return first === undefined ? '/login' : ROUTE_LINKS[first].href;
}

export function routeFromPath(pathname: string): ConsoleRoute | null {
  if (pathname.startsWith('/users')) {
    return 'users';
  }
  if (pathname.startsWith('/reports')) {
    return 'reports';
  }
  if (pathname.startsWith('/security')) {
    return 'security';
  }
  if (pathname.startsWith('/audit-logs')) {
    return 'audit';
  }
  if (pathname.startsWith('/admins')) {
    return 'admins';
  }
  if (pathname.startsWith('/dashboard') || pathname === '/') {
    return 'dashboard';
  }
  return null;
}
