import { describe, expect, it } from 'vitest';
import { canAccess, landingHref, routesForRole, routeFromPath, type ConsoleRoute } from './roles';

describe('admin console role mapping', () => {
  it('matches the backend explicit role sets without a global ladder', () => {
    const expected: Record<string, ConsoleRoute[]> = {
      support: ['dashboard', 'users'],
      operations: ['dashboard', 'users'],
      moderator: ['reports'],
      trust_safety: ['reports'],
      security: ['security'],
      admin: ['dashboard', 'users', 'reports', 'security', 'audit'],
      super_admin: ['dashboard', 'users', 'reports', 'security', 'audit', 'admins'],
    };
    for (const [role, routes] of Object.entries(expected)) {
      expect(routesForRole(role as never)).toEqual(routes);
    }
    expect(canAccess('security', 'reports')).toBe(false);
    expect(canAccess('moderator', 'dashboard')).toBe(false);
    expect(canAccess('admin', 'admins')).toBe(false);
    expect(landingHref('super_admin')).toBe('/dashboard');
    expect(landingHref('moderator')).toBe('/reports');
    expect(landingHref('security')).toBe('/security');
    expect(landingHref(null)).toBe('/login');
  });

  it('maps console paths to permission checks', () => {
    expect(routeFromPath('/users/123')).toBe('users');
    expect(routeFromPath('/reports/123')).toBe('reports');
    expect(routeFromPath('/security')).toBe('security');
    expect(routeFromPath('/audit-logs')).toBe('audit');
    expect(routeFromPath('/admins')).toBe('admins');
    expect(routeFromPath('/dashboard')).toBe('dashboard');
  });
});
