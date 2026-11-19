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

/** Clears per-IP/identity auth rate-limit buckets in Redis (test infrastructure only). */
export function clearAuthRateLimits(): void {
  if (process.env.E2E_SKIP_RATE_LIMIT_RESET === '1') {
    return;
  }
  try {
    const keys = redis(['--scan', '--pattern', 'ratelimit:auth:*'])
      .split('\n')
      .map((key) => key.trim())
      .filter(Boolean);
    for (const key of keys) {
      redis(['DEL', key]);
    }
  } catch (err) {
    console.warn(
      `[e2e] Could not reset auth rate limits: ${err instanceof Error ? err.message : String(err)}`,
    );
  }
}

/**
 * Auth endpoints are rate-limited (Section 9.4: 3 registrations/hour/IP). The
 * E2E suite registers several throwaway accounts, so clear those buckets
 * before the run. Production limits are untouched.
 */
export default async function globalSetup(): Promise<void> {
  clearAuthRateLimits();
}
