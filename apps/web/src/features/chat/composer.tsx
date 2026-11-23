'use client';

import {
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
  type KeyboardEvent,
} from 'react';

export function Composer({
  onSend,
  onSendFile,
  disabled,
}: {
  onSend: (text: string) => void | Promise<void>;
  onSendFile: (file: File) => void | Promise<void>;
  disabled?: boolean;
}) {
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [recording, setRecording] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const chunksRef = useRef<Blob[]>([]);

  useEffect(() => {
    return () => {
      if (recorderRef.current?.state === 'recording') {
        recorderRef.current.stop();
      }
    };
  }, []);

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

  async function sendFile(file: File) {
    if (busy || disabled) {
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await onSendFile(file);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Attachment could not be sent.');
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

  function onFileChange(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (file) {
      void sendFile(file);
    }
  }

  async function toggleRecording() {
    if (recording) {
      recorderRef.current?.stop();
      setRecording(false);
      return;
    }
    if (typeof MediaRecorder === 'undefined' || !navigator.mediaDevices?.getUserMedia) {
      setError('Voice recording is not supported in this browser.');
      return;
    }
    try {
      setError(null);
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      const recorder = new MediaRecorder(stream);
      chunksRef.current = [];
      recorder.ondataavailable = (event) => {
        if (event.data.size > 0) {
          chunksRef.current.push(event.data);
        }
      };
      recorder.onstop = () => {
        stream.getTracks().forEach((track) => track.stop());
        const blob = new Blob(chunksRef.current, {
          type: recorder.mimeType || 'audio/webm',
        });
        if (blob.size > 0) {
          const extension = blob.type.includes('ogg') ? 'ogg' : 'webm';
          void sendFile(
            new File([blob], `voice-note-${Date.now()}.${extension}`, { type: blob.type }),
          );
        }
      };
      recorderRef.current = recorder;
      recorder.start();
      setRecording(true);
    } catch {
      setError('Microphone access was denied.');
    }
  }

  return (
    <form className="composer" onSubmit={onSubmit}>
      <button
        className="attach-button"
        type="button"
        aria-label="Attach a file"
        title="Attach an image, file, or audio recording"
        disabled={disabled || busy}
        onClick={() => fileRef.current?.click()}
      >
        +
      </button>
      <input
        ref={fileRef}
        type="file"
        hidden
        tabIndex={-1}
        aria-hidden="true"
        accept="image/*,audio/*,application/pdf,text/*"
        onChange={onFileChange}
      />
      <button
        className="attach-button"
        type="button"
        aria-label={recording ? 'Stop recording' : 'Record voice note'}
        title={recording ? 'Stop recording' : 'Record a voice note'}
        disabled={disabled || busy}
        onClick={() => void toggleRecording()}
      >
        {recording ? '■' : '🎙'}
      </button>
      <textarea
        aria-label="Message"
        placeholder={error ?? 'Write a message…'}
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
