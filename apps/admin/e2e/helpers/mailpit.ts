import { request } from '@playwright/test';

const MAILPIT_URL = process.env.E2E_MAILPIT_URL ?? 'http://127.0.0.1:8025';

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

export async function waitForVerificationToken(to: string, timeoutMs = 45_000): Promise<string> {
  const api = await request.newContext({ baseURL: MAILPIT_URL, timeout: 300_000 });
  const deadline = Date.now() + timeoutMs;
  try {
    while (Date.now() < deadline) {
      try {
        const listResponse = await api.get('/api/v1/messages');
        const list = (await listResponse.json()) as MailpitList;
        for (const summary of list.messages ?? []) {
          const recipients = (summary.To ?? []).map((entry) => entry.Address ?? '').join(',');
          if (!recipients.includes(to) || summary.ID === undefined) {
            continue;
          }
          const messageResponse = await api.get(
            `/api/v1/message/${encodeURIComponent(summary.ID)}`,
          );
          const message = (await messageResponse.json()) as MailpitMessage;
          const body = `${message.Text ?? ''}\n${message.HTML ?? ''}`;
          const match = body.match(/verify-email\?token=([^\s<>"']+)/);
          if (match?.[1] !== undefined) {
            return match[1];
          }
        }
      } catch {
        // Mailpit may still be starting; retry until the deadline.
      }
      await new Promise((resolve) => setTimeout(resolve, 500));
    }
  } finally {
    await api.dispose();
  }
  throw new Error(`Timed out waiting for verification email to ${to}`);
}
