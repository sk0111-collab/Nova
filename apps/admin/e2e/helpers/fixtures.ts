import { readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

export interface AdminCredential {
  email: string;
  password: string;
}

export interface AdminFixture {
  superAdmin: AdminCredential;
  secondSuperAdmin: AdminCredential;
  moderator: AdminCredential;
  reportId: string;
  messageReportId: string;
  targetUsername: string;
  secrets: Record<string, string>;
}

const fixturePath = path.join(tmpdir(), 'nova-admin-e2e-fixture.json');

export function writeFixture(fixture: AdminFixture): void {
  writeFileSync(fixturePath, JSON.stringify(fixture), 'utf8');
}

export function readFixture(): AdminFixture {
  return JSON.parse(readFileSync(fixturePath, 'utf8')) as AdminFixture;
}

export function rememberTotpSecret(email: string, secret: string): void {
  const fixture = readFixture();
  fixture.secrets[email] = secret;
  writeFixture(fixture);
}
