import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import path from 'node:path';

function composeFilePath(): string {
  if (process.env.E2E_COMPOSE_FILE) {
    return process.env.E2E_COMPOSE_FILE;
  }
  let dir = process.cwd();
  for (let i = 0; i < 6; i += 1) {
    const candidate = path.join(dir, 'deploy', 'docker-compose.yml');
    if (existsSync(candidate)) {
      return candidate;
    }
    const parent = path.dirname(dir);
    if (parent === dir) {
      break;
    }
    dir = parent;
  }
  return path.join(process.cwd(), 'deploy', 'docker-compose.yml');
}

const composeFile = composeFilePath();

function redis(args: string[]): string {
  return execFileSync(
    'docker',
    ['compose', '-f', composeFile, 'exec', '-T', 'redis', 'redis-cli', ...args],
    {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    },
  );
}

/** Clears all API rate-limit buckets in Redis (test infrastructure only). */
export function clearRateLimits(): void {
  if (process.env.E2E_SKIP_RATE_LIMIT_RESET === '1') {
    return;
  }
  try {
    const keys = redis(['--scan', '--pattern', 'ratelimit:*'])
      .split('\n')
      .map((key) => key.trim())
      .filter(Boolean);
    for (const key of keys) {
      redis(['DEL', key]);
    }
  } catch (err) {
    console.warn(
      `[e2e] Could not reset rate limits: ${err instanceof Error ? err.message : String(err)}`,
    );
  }
}

const WEB_BASE_URL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';

/**
 * Force the dev server to compile every route the suite navigates to before the
 * first test. On slow Windows filesystems Turbopack can spend ~25s compiling
 * /app/chats on first navigation, which exceeds the 30s expect timeout on the
 * sign-in helper even though the login API itself already returned 200.
 */
async function warmAppRoutes(): Promise<void> {
  const paths = [
    '/login',
    '/register',
    '/privacy',
    '/terms',
    '/app/chats',
    '/app/chats/new',
    '/app/chats/00000000-0000-0000-0000-000000000000',
    '/app/chats/00000000-0000-0000-0000-000000000000/info',
    '/app/settings',
    '/app/settings/security',
    '/app/settings/devices',
    '/app/settings/account',
    '/app/feed',
    '/app/explore',
    '/app/create',
    '/app/notifications',
    '/app/profile/00000000-0000-0000-0000-000000000000',
  ];
  for (const route of paths) {
    try {
      const response = await fetch(`${WEB_BASE_URL}${route}`, {
        signal: AbortSignal.timeout(180_000),
      });
      console.log(`[e2e] warmed ${route} (${response.status})`);
    } catch (err) {
      console.warn(
        `[e2e] Could not warm ${route}: ${err instanceof Error ? err.message : String(err)}`,
      );
    }
  }
}

/**
 * Auth endpoints are rate-limited (Section 9.4: 3 registrations/hour/IP). The
 * E2E suite registers several throwaway accounts, so clear those buckets
 * before the run. Production limits are untouched.
 */
export default async function globalSetup(): Promise<void> {
  clearRateLimits();
  await warmAppRoutes();
}
