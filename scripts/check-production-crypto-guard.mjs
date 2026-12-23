import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(process.argv[2] || process.cwd());

const SKIP_DIRS = new Set([
  '.git',
  'node_modules',
  'dist',
  '.next',
  'build',
  'coverage',
  'data',
  '.turbo',
]);
const TEXT_EXT = new Set([
  '.ts',
  '.tsx',
  '.js',
  '.mjs',
  '.cjs',
  '.go',
  '.yml',
  '.yaml',
  '.json',
  '.toml',
  '.md',
  '.txt',
  '.sh',
  '.ps1',
  '.env',
  '.dockerfile',
  '',
]);
const PROD_CONFIG_RE =
  /^(deploy\/k8s\/|deploy\/terraform\/|deploy\/docker-compose\.prod|apps\/[^/]+\/Dockerfile$|\.github\/workflows\/)/;
// Docs may mention the forbidden value when explaining the guard; do not scan them as prod config.
const PROD_CONFIG_DOC_RE = /\.(md|txt)$/i;
const ALLOWED_DEV_STATIC_REFS = [
  /^\.env\.example$/,
  /^README\.md$/,
  /^docs\//,
  /^deploy\/.*\.(md|txt)$/i,
  /^NOVA_BUILD_SPEC\.md$/,
  /^packages\/crypto\/src\/dev-static-ecdh\.ts$/,
  /^packages\/crypto\/src\/dev-static-ecdh\.test\.ts$/,
  /^packages\/crypto\/src\/engine\.ts$/,
  /^packages\/crypto\/src\/index\.ts$/,
  /^packages\/crypto\/README\.md$/,
  /^apps\/web\/src\/lib\/crypto\/engine\.ts$/,
  /^apps\/mobile\/src\/crypto\/engine\.ts$/,
  /^apps\/api\/internal\/config\/config\.go$/,
  /^apps\/api\/internal\/config\/config_test\.go$/,
  /^scripts\/check-production-crypto-guard\.mjs$/,
  /^scripts\/check-production-crypto-guard\.test\.mjs$/,
  /^tests\//,
];

function walk(dir) {
  const out = [];
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(ent.name)) continue;
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...walk(full));
    else out.push(full);
  }
  return out;
}

function relOf(full) {
  return path.relative(root, full).replace(/\\/g, '/');
}
function isAllowed(rel) {
  return ALLOWED_DEV_STATIC_REFS.some((re) => re.test(rel));
}
function isTextFile(full) {
  const base = path.basename(full);
  if (base === 'Dockerfile' || base === '.env.example' || base.startsWith('.env.')) return true;
  if (base === '.env') return false; // local secret file, never committed
  return TEXT_EXT.has(path.extname(full).toLowerCase());
}

function isProductionContext(text) {
  return (
    /(^|\n)\s*NOVA_ENV\s*[:=]\s*["']?production["']?/m.test(text) ||
    /app\.kubernetes\.io\/environment:\s*production/m.test(text) ||
    /name:\s*production/m.test(text)
  );
}

function lineIsComment(rel, line) {
  const t = line.trim();
  if (t.startsWith('#')) return true;
  if (
    (rel.endsWith('.go') ||
      rel.endsWith('.ts') ||
      rel.endsWith('.tsx') ||
      rel.endsWith('.js') ||
      rel.endsWith('.mjs')) &&
    (t.startsWith('//') || t.startsWith('*') || t.startsWith('/*'))
  )
    return true;
  return false;
}

function lineErrors(rel, lines, text) {
  const errors = [];
  const prodConfig = PROD_CONFIG_RE.test(rel) && !PROD_CONFIG_DOC_RE.test(rel);
  const productionContext = isProductionContext(text);

  lines.forEach((line, i) => {
    const n = i + 1;
    if (line.includes('allow-dev-static-ecdh')) return;
    const setsDevStatic = /NOVA_CRYPTO_ENGINE\s*[:=]\s*["']?dev-static-ecdh["']?/.test(line);
    const refsDevEngine = /DevStaticEcdhEngine/.test(line);
    const unsafeFalse = /\bisProductionSafe\s*[:=]\s*false\b/.test(line);

    if (setsDevStatic) {
      if (prodConfig) {
        const isWorkflow = rel.startsWith('.github/workflows/');
        const isProdManifest =
          rel.startsWith('deploy/k8s/') ||
          rel.startsWith('deploy/terraform/') ||
          /docker-compose\.prod/.test(rel) ||
          /Dockerfile$/.test(rel);
        if (isWorkflow && productionContext) {
          errors.push(`${rel}:${n}: production workflow sets NOVA_CRYPTO_ENGINE=dev-static-ecdh`);
        } else if (isProdManifest && !lineIsComment(rel, line)) {
          errors.push(
            `${rel}:${n}: production config/manifest sets NOVA_CRYPTO_ENGINE=dev-static-ecdh`,
          );
        }
        // Non-production workflows/configs are allowed (dev/test).
      } else if (!isAllowed(rel)) {
        errors.push(`${rel}:${n}: dev-static-ecdh selected outside allowed dev/test paths`);
      }
    }

    if (refsDevEngine && !isAllowed(rel)) {
      errors.push(`${rel}:${n}: DevStaticEcdhEngine referenced outside allowed dev/test paths`);
    }

    if (unsafeFalse && prodConfig && !isAllowed(rel)) {
      errors.push(`${rel}:${n}: production config sets isProductionSafe=false`);
    }
  });
  return errors;
}

const errors = [];
for (const full of walk(root)) {
  if (!isTextFile(full)) continue;
  const rel = relOf(full);
  let text;
  try {
    text = fs.readFileSync(full, 'utf8');
  } catch {
    continue;
  }
  errors.push(...lineErrors(rel, text.split(/\r?\n/), text));
}

// Required invariants (defense in depth).
function mustContain(rel, re, msg) {
  const full = path.join(root, rel);
  if (!fs.existsSync(full)) {
    errors.push(`${rel}: required file missing`);
    return;
  }
  const text = fs.readFileSync(full, 'utf8');
  if (!re.test(text)) errors.push(`${rel}: ${msg}`);
}
mustContain(
  'apps/api/internal/config/config.go',
  /CryptoEngineDevStaticECDH/,
  'missing dev-static-ecdh engine constant',
);
mustContain(
  'apps/api/internal/config/config.go',
  /NOVA_CRYPTO_ENGINE must not be .* in production/,
  'missing runtime production rejection',
);
mustContain(
  'packages/crypto/src/engine.ts',
  /isProductionSafe\s*:\s*boolean/,
  'missing E2EEEngine.isProductionSafe contract',
);
mustContain(
  'packages/crypto/src/dev-static-ecdh.ts',
  /readonly\s+isProductionSafe\s*=\s*false/,
  'DevStaticEcdhEngine must declare isProductionSafe=false',
);

if (errors.length > 0) {
  console.error('P12-T3 crypto guard FAILED:');
  for (const e of errors) console.error(`- ${e}`);
  process.exit(1);
}
console.log('P12-T3 crypto guard passed.');
