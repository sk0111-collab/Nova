import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';

/** Finds the repository root by walking up from the current workspace. */
export function repoRoot(): string {
  let dir = process.cwd();
  for (let index = 0; index < 8; index += 1) {
    if (existsSync(path.join(dir, 'NOVA_BUILD_SPEC.md'))) {
      return dir;
    }
    const parent = path.dirname(dir);
    if (parent === dir) {
      break;
    }
    dir = parent;
  }
  throw new Error('Could not locate the repository root');
}

/** Loads the local .env without overwriting values supplied by the harness. */
export function loadRepoEnv(): void {
  const file = path.join(repoRoot(), '.env');
  if (!existsSync(file)) {
    return;
  }
  for (const line of readFileSync(file, 'utf8').split(/\r?\n/)) {
    const match = line.match(/^\s*([A-Za-z0-9_]+)=(.*)$/);
    if (match === null || process.env[match[1] as string] !== undefined) {
      continue;
    }
    const value = (match[2] ?? '').trim().replace(/^['"]|['"]$/g, '');
    process.env[match[1] as string] = value;
  }
}
