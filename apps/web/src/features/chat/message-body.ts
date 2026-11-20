/** Decrypted message bodies. Only text is supported in P5; media arrives in P7. */

export type MessageBody = { type: 'text'; text: string } | { type: 'system'; text: string };

export const DECRYPT_FAILURE_TEXT = "Couldn't decrypt this message";

export function textBody(text: string): string {
  return JSON.stringify({ type: 'text', text } satisfies MessageBody);
}

export function decryptFailureBody(): string {
  return JSON.stringify({ type: 'system', text: DECRYPT_FAILURE_TEXT } satisfies MessageBody);
}

export function systemBody(text: string): string {
  return JSON.stringify({ type: 'system', text } satisfies MessageBody);
}

export function parseBody(raw: string | null): MessageBody | null {
  if (raw === null) {
    return null;
  }
  try {
    const value = JSON.parse(raw) as { type?: unknown; text?: unknown };
    if ((value.type === 'text' || value.type === 'system') && typeof value.text === 'string') {
      return value as MessageBody;
    }
  } catch {
    // Fall through to a safe empty body; user content is never rendered as HTML.
  }
  return null;
}

export function previewText(raw: string | null): string {
  return parseBody(raw)?.text ?? '';
}
