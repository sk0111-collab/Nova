import { execFileSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import path from 'node:path';
import { repoRoot } from './env';

/** Clears rate-limit buckets between E2E runs (test infrastructure only). */
export function clearRateLimits(): void {
  if (process.env.E2E_SKIP_RATE_LIMIT_RESET === '1') {
    return;
  }
  const composeFile =
    process.env.E2E_COMPOSE_FILE ?? path.join(repoRoot(), 'deploy', 'docker-compose.yml');
  if (!existsSync(composeFile)) {
    return;
  }
  try {
    const redis = (args: string[]): string =>
      execFileSync(
        'docker',
        ['compose', '-f', composeFile, 'exec', '-T', 'redis', 'redis-cli', ...args],
        {
          encoding: 'utf8',
          stdio: ['ignore', 'pipe', 'pipe'],
        },
      );
    const keys = redis(['--scan', '--pattern', 'ratelimit:*'])
      .split('\n')
      .map((key) => key.trim())
      .filter(Boolean);
    for (const key of keys) {
      redis(['DEL', key]);
    }
  } catch (err) {
    console.warn(
      `[admin e2e] Could not reset rate limits: ${err instanceof Error ? err.message : String(err)}`,
    );
  }
}
