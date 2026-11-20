'use client';

import { useRef, useState, type FormEvent, type KeyboardEvent } from 'react';

export function Composer({
  onSend,
  disabled,
}: {
  onSend: (text: string) => void | Promise<void>;
  disabled?: boolean;
}) {
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);

  async function submit() {
    const value = text.trim();
    if (value === '' || busy || disabled) {
      return;
    }
    setBusy(true);
    setText('');
    try {
      await onSend(value);
    } finally {
      setBusy(false);
    }
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void submit();
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      void submit();
    }
  }

  return (
    <form className="composer" onSubmit={onSubmit}>
      <button
        className="attach-button"
        type="button"
        aria-label="Attach a file"
        title="Attachments are added in a later phase"
        onClick={() => fileRef.current?.click()}
      >
        +
      </button>
      <input ref={fileRef} type="file" hidden tabIndex={-1} aria-hidden="true" />
      <textarea
        aria-label="Message"
        placeholder="Write a message…"
        rows={1}
        value={text}
        disabled={disabled || busy}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={onKeyDown}
      />
      <button className="btn" type="submit" disabled={disabled || busy || text.trim() === ''}>
        Send
      </button>
    </form>
  );
}
