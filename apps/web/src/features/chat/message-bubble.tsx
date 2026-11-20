'use client';

import type { LocalMessage, MessageState } from '@/lib/db/messages';
import { parseBody } from './message-body';

const TICK_LABELS: Record<MessageState, string> = {
  pending: 'Sending',
  sending: 'Sending',
  sent: 'Sent',
  delivered: 'Delivered',
  read: 'Read',
  failed: 'Failed',
};

function Ticks({ state }: { state: MessageState }) {
  if (state === 'failed') {
    return (
      <span className="ticks" aria-label="Failed" title="Failed to send">
        !
      </span>
    );
  }
  const glyph =
    state === 'sending' || state === 'pending'
      ? '\u25f4'
      : state === 'sent'
        ? '\u2713'
        : '\u2713\u2713';
  return (
    <span
      className={`ticks${state === 'read' ? ' tick-read' : ''}`}
      aria-label={TICK_LABELS[state]}
      title={TICK_LABELS[state]}
    >
      {glyph}
    </span>
  );
}

export function MessageBubble({
  message,
  isMine,
  onRetry,
}: {
  message: LocalMessage;
  isMine: boolean;
  onRetry?: (message: LocalMessage) => void;
}) {
  const body = parseBody(message.bodyJson);
  const text = body?.text ?? '';

  if (body?.type === 'system') {
    return (
      <article className="system-message" role="status">
        {text}
      </article>
    );
  }

  return (
    <article
      className={`bubble ${isMine ? 'bubble-mine' : 'bubble-theirs'}`}
      aria-label={`${isMine ? 'You' : 'Contact'} said: ${text}`}
    >
      <div className="bubble-text">{text}</div>
      <div className="bubble-meta">
        {isMine ? <Ticks state={message.state} /> : null}
        <time dateTime={message.sentAt}>{formatTime(message.sentAt)}</time>
      </div>
      {isMine && message.state === 'failed' && onRetry ? (
        <button
          className="retry-link"
          type="button"
          onClick={() => onRetry(message)}
          aria-label="Retry sending"
        >
          Retry
        </button>
      ) : null}
    </article>
  );
}

function formatTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return '';
  }
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}
