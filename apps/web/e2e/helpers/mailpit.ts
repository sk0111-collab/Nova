import { request } from '@playwright/test';

const MAILPIT_URL = process.env.E2E_MAILPIT_URL ?? 'http://127.0.0.1:8025';
const API_TIMEOUT_MS = 300_000;

interface MailpitAddress {
  Address?: string;
}

interface MailpitSummary {
  ID?: string;
  To?: MailpitAddress[];
}

interface MailpitList {
  messages?: MailpitSummary[];
}

interface MailpitMessage {
  Text?: string;
  HTML?: string;
}

/** Polls Mailpit until an email to `to` contains a URL whose token matches `pattern`. */
export async function waitForEmailToken(
  to: string,
  pattern: RegExp,
  timeoutMs = 45_000,
): Promise<string> {
  const api = await request.newContext({ baseURL: MAILPIT_URL, timeout: API_TIMEOUT_MS });
  const deadline = Date.now() + timeoutMs;
  let lastError = 'no matching email found';

  while (Date.now() < deadline) {
    try {
      const listResponse = await api.get('/api/v1/messages');
      const list = (await listResponse.json()) as MailpitList;
      for (const summary of list.messages ?? []) {
        const recipients = (summary.To ?? []).map((entry) => entry.Address ?? '').join(',');
        if (!recipients.includes(to) || !summary.ID) {
          continue;
        }
        const messageResponse = await api.get(`/api/v1/message/${encodeURIComponent(summary.ID)}`);
        const message = (await messageResponse.json()) as MailpitMessage;
        const body = `${message.Text ?? ''}\n${message.HTML ?? ''}`;
        const match = body.match(pattern);
        if (match?.[1]) {
          await api.dispose();
          return match[1];
        }
      }
    } catch (err) {
      lastError = err instanceof Error ? err.message : String(err);
    }
    await new Promise((resolve) => setTimeout(resolve, 500));
  }

  await api.dispose();
  throw new Error(`Timed out waiting for email to ${to}: ${lastError}`);
}

export function verificationTokenPattern(): RegExp {
  return /verify-email\?token=([^\s<>"']+)/;
}

export function passwordResetTokenPattern(): RegExp {
  return /reset-password\?token=([^\s<>"']+)/;
}
