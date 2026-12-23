import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';

const script = path.resolve('scripts/check-production-crypto-guard.mjs');

function run(target) {
  return spawnSync(process.execPath, [script, target], { encoding: 'utf8' });
}

function write(file, content) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, content);
}

function mkTmp() {
  return fs.mkdtempSync(path.join(os.tmpdir(), 'nova-p12-guard-'));
}

function baseRepo(dir) {
  write(
    path.join(dir, 'apps/api/internal/config/config.go'),
    `package config
const CryptoEngineDevStaticECDH = "dev-static-ecdh"
func x(){ _ = "NOVA_CRYPTO_ENGINE must not be %q in production" }
`,
  );
  write(
    path.join(dir, 'packages/crypto/src/engine.ts'),
    `export interface E2EEEngine { readonly isProductionSafe: boolean; name: string; }
`,
  );
  write(
    path.join(dir, 'packages/crypto/src/dev-static-ecdh.ts'),
    `export class DevStaticEcdhEngine { readonly isProductionSafe = false as const; readonly name = 'dev-static-ecdh'; }
`,
  );
  write(
    path.join(dir, 'deploy/k8s/base/configmap.yaml'),
    `NOVA_ENV: production
NOVA_CRYPTO_ENGINE: signal
`,
  );
  write(
    path.join(dir, '.github/workflows/ci.yml'),
    `name: CI
jobs:
  test:
    env:
      NOVA_ENV: development
      NOVA_CRYPTO_ENGINE: dev-static-ecdh
`,
  );
}

let failed = 0;
function test(name, fn) {
  try {
    fn();
    console.log(`ok - ${name}`);
  } catch (err) {
    failed++;
    console.error(`not ok - ${name}`);
    console.error(err && err.stack ? err.stack : String(err));
  }
}
function assert(cond, msg) {
  if (!cond) throw new Error(msg);
}

test('passes on clean repo-shaped fixture', () => {
  const dir = mkTmp();
  baseRepo(dir);
  const r = run(dir);
  assert(r.status === 0, `expected pass, got ${r.status}\n${r.stdout}\n${r.stderr}`);
  assert((r.stdout + r.stderr).includes('P12-T3 crypto guard passed'), 'missing pass message');
});

test('fails when production config selects dev-static-ecdh', () => {
  const dir = mkTmp();
  baseRepo(dir);
  write(
    path.join(dir, 'deploy/k8s/base/configmap.yaml'),
    `NOVA_ENV: production
NOVA_CRYPTO_ENGINE: dev-static-ecdh
`,
  );
  const r = run(dir);
  assert(r.status !== 0, 'expected failure');
  assert(
    (r.stdout + r.stderr).includes('dev-static-ecdh'),
    `missing reason\n${r.stdout}\n${r.stderr}`,
  );
});

test('fails when production manifest sets isProductionSafe=false', () => {
  const dir = mkTmp();
  baseRepo(dir);
  write(
    path.join(dir, 'deploy/k8s/base/bad.yaml'),
    `apiVersion: v1
kind: ConfigMap
data:
  isProductionSafe: false
`,
  );
  const r = run(dir);
  assert(r.status !== 0, 'expected failure');
  assert(
    (r.stdout + r.stderr).includes('isProductionSafe=false'),
    `missing reason\n${r.stdout}\n${r.stderr}`,
  );
});

test('fails when DevStaticEcdhEngine referenced outside allowed paths', () => {
  const dir = mkTmp();
  baseRepo(dir);
  write(
    path.join(dir, 'apps/api/internal/somewhere/prod.go'),
    `package somewhere
func New() any { return DevStaticEcdhEngine{} }
`,
  );
  const r = run(dir);
  assert(r.status !== 0, 'expected failure');
  assert(
    (r.stdout + r.stderr).includes('DevStaticEcdhEngine'),
    `missing reason\n${r.stdout}\n${r.stderr}`,
  );
});

if (failed > 0) {
  console.error(`${failed} test(s) failed`);
  process.exit(1);
}
console.log('all P12-T3 guard tests passed');
