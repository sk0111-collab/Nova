import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MemoryDedupeStore } from './dedupe';
import type { EnvelopeFrame, NotificationFrame } from './frames';
import { RealtimeManager, type RealtimeHandlers, type WebSocketLike } from './manager';

class MockWebSocket implements WebSocketLike {
  readyState = 0;
  onopen: ((event?: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number; reason?: string; wasClean?: boolean }) => void) | null = null;
  onerror: ((event?: unknown) => void) | null = null;
  readonly sent: string[] = [];
  closedWith: number | null = null;

  constructor(readonly url: string) {}

  open(): void {
    this.readyState = 1;
    this.onopen?.();
  }

  receive(frame: unknown): void {
    const data = typeof frame === 'string' ? frame : JSON.stringify(frame);
    this.onmessage?.({ data });
  }

  close(code = 1000, reason = ''): void {
    this.readyState = 3;
    this.closedWith = code;
    this.onclose?.({ code, reason });
  }

  send(data: string): void {
    if (this.readyState !== 1) {
      throw new Error('socket is not open');
    }
    this.sent.push(data);
  }
}

function envelopeFrame(overrides: Partial<EnvelopeFrame> = {}): EnvelopeFrame {
  return {
    type: 'envelope',
    envelope_id: 'env-1',
    message_id: 'msg-1',
    conversation_id: 'conv-1',
    sender_user_id: 'user-1',
    sender_device_id: 'dev-1',
    envelope_type: 3,
    ciphertext: 'YmFzZTY0',
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

interface SetupOptions {
  random?: () => number;
  ticketProvider?: (deviceId: string) => Promise<{ ticket: string; expires_in: number }>;
  onEnvelope?: (frame: EnvelopeFrame) => Promise<void> | void;
  onNotification?: (frame: NotificationFrame) => void;
  onSessionRevoked?: () => void;
}

function setup(options: SetupOptions = {}) {
  const sockets: MockWebSocket[] = [];
  let ticketIndex = 0;
  const ticketProvider =
    options.ticketProvider ??
    vi.fn(async () => {
      ticketIndex += 1;
      return { ticket: `ticket-${ticketIndex}`, expires_in: 30 };
    });
  const onEnvelope = vi.fn(options.onEnvelope ?? (async () => undefined));
  const onStateChange = vi.fn(() => undefined);
  const onError = vi.fn(() => undefined);
  const onSessionRevoked = vi.fn();
  const onNotification = vi.fn(options.onNotification ?? (() => undefined));
  const handlers: RealtimeHandlers = {
    onEnvelope,
    onNotification,
    onStateChange,
    onError,
    onSessionRevoked: () => {
      onSessionRevoked();
      options.onSessionRevoked?.();
    },
  };
  const manager = new RealtimeManager({
    deviceId: 'device-1',
    dedupe: new MemoryDedupeStore(),
    handlers,
    ticketProvider,
    socketFactory: (url) => {
      const socket = new MockWebSocket(url);
      sockets.push(socket);
      return socket;
    },
    apiBaseUrl: 'http://localhost:8080',
    random: options.random ?? (() => 0.5),
  });
  return {
    manager,
    sockets,
    ticketProvider,
    onEnvelope,
    onNotification,
    onStateChange,
    onError,
    onSessionRevoked,
  };
}

/** Flushes the ticket promise and any timers scheduled up to `ms`. */
async function tick(ms = 0): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms);
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('RealtimeManager', () => {
  it('fetches a fresh ticket and opens the realtime URL', async () => {
    const { manager, sockets, ticketProvider, onStateChange } = setup();
    manager.start();
    await tick();

    expect(ticketProvider).toHaveBeenCalledWith('device-1');
    expect(sockets).toHaveLength(1);
    expect(sockets[0]!.url).toBe('ws://localhost:8080/v1/realtime?ticket=ticket-1');
    expect(manager.getState()).toBe('connecting');

    sockets[0]!.open();
    expect(manager.getState()).toBe('connected');
    expect(onStateChange).toHaveBeenCalledWith('connected');
  });

  it('routes a notification frame with its id only', async () => {
    const { manager, sockets, onNotification } = setup();
    manager.start();
    await tick();
    sockets[0]!.open();
    sockets[0]!.receive({ type: 'notification', notification_id: 'nt-1' });

    await tick();
    expect(onNotification).toHaveBeenCalledTimes(1);
    expect(onNotification).toHaveBeenCalledWith({
      type: 'notification',
      notification_id: 'nt-1',
    });
  });

  it('acks only after the envelope has been persisted locally', async () => {
    const gate = deferred();
    const { manager, sockets, onEnvelope } = setup({ onEnvelope: () => gate.promise });
    manager.start();
    await tick();
    sockets[0]!.open();
    sockets[0]!.receive(envelopeFrame());

    await tick();
    expect(onEnvelope).toHaveBeenCalledTimes(1);
    expect(sockets[0]!.sent).toEqual([]);

    gate.resolve();
    await tick();
    expect(sockets[0]!.sent).toEqual([JSON.stringify({ type: 'ack', envelope_ids: ['env-1'] })]);
  });

  it('dispatches a duplicate envelope only once but acks each delivery', async () => {
    const { manager, sockets, onEnvelope } = setup();
    manager.start();
    await tick();
    sockets[0]!.open();

    sockets[0]!.receive(envelopeFrame());
    await tick();
    sockets[0]!.receive(envelopeFrame());
    await tick();
    // Same message id under a different envelope id is also a duplicate.
    sockets[0]!.receive(envelopeFrame({ envelope_id: 'env-2' }));
    await tick();

    expect(onEnvelope).toHaveBeenCalledTimes(1);
    expect(sockets[0]!.sent).toEqual([
      JSON.stringify({ type: 'ack', envelope_ids: ['env-1'] }),
      JSON.stringify({ type: 'ack', envelope_ids: ['env-1'] }),
      JSON.stringify({ type: 'ack', envelope_ids: ['env-2'] }),
    ]);
  });

  it('still acks an envelope whose persistence handler failed', async () => {
    const { manager, sockets, onError } = setup({
      onEnvelope: () => {
        throw new Error('decrypt failed');
      },
    });
    manager.start();
    await tick();
    sockets[0]!.open();

    sockets[0]!.receive(envelopeFrame());
    await tick();

    expect(sockets[0]!.sent).toEqual([JSON.stringify({ type: 'ack', envelope_ids: ['env-1'] })]);
    expect(onError).toHaveBeenCalledWith(
      expect.objectContaining({ type: 'error', code: 'envelope_failed' }),
    );
  });

  it('reconnects with exponential backoff and always requests a fresh ticket', async () => {
    const { manager, sockets } = setup({ random: () => 0.5 });
    manager.start();
    await tick();
    sockets[0]!.open();
    sockets[0]!.receive({ type: 'hello', device_id: 'device-1', server_time: 'now' });

    sockets[0]!.close(4408, 'heartbeat timeout');
    await tick(999);
    expect(sockets).toHaveLength(1);
    await tick(1);
    expect(sockets).toHaveLength(2);
    expect(sockets[1]!.url).toContain('ticket=ticket-2');

    // No hello on the second socket, so the next delay doubles to 2 s.
    sockets[1]!.close(4408);
    await tick(1_999);
    expect(sockets).toHaveLength(2);
    await tick(1);
    expect(sockets).toHaveLength(3);
    expect(sockets[2]!.url).toContain('ticket=ticket-3');
    manager.stop();
  });

  it('caps backoff at 30 seconds and applies +/-25% jitter', async () => {
    const { manager, sockets } = setup({ random: () => 0 });
    manager.start();
    await tick();
    sockets[0]!.close(4408);

    // 1 s base with -25% jitter = 750 ms.
    await tick(749);
    expect(sockets).toHaveLength(1);
    await tick(1);
    expect(sockets).toHaveLength(2);

    // Push the attempt counter past the cap without ever receiving a hello.
    for (let i = 1; i < 6; i += 1) {
      sockets[i]!.close(4408);
      await tick(31_000);
    }
    expect(sockets.length).toBe(7);
    manager.stop();
  });

  it.each([
    [4401, true],
    [4408, true],
    [4429, true],
    [4001, false],
    [1000, false],
  ])('handles close code %i (reconnect=%s)', async (code, shouldReconnect) => {
    const { manager, sockets } = setup();
    manager.start();
    await tick();
    sockets[0]!.open();
    sockets[0]!.close(code);

    await tick(1_000);
    if (shouldReconnect) {
      expect(sockets).toHaveLength(2);
      expect(sockets[1]!.url).not.toBe(sockets[0]!.url);
    } else {
      expect(sockets).toHaveLength(1);
      expect(manager.getState()).toBe('closed');
    }
    manager.stop();
  });

  it('sends a ping every 25 seconds and stops after disconnect', async () => {
    const { manager, sockets } = setup();
    manager.start();
    await tick();
    sockets[0]!.open();

    await tick(25_000);
    expect(sockets[0]!.sent).toEqual([JSON.stringify({ type: 'ping' })]);
    await tick(25_000);
    expect(sockets[0]!.sent).toHaveLength(2);

    sockets[0]!.close(4408);
    await tick(50_000);
    expect(sockets[0]!.sent).toHaveLength(2);
    manager.stop();
  });

  it('retries ticket failures with backoff', async () => {
    const ticketProvider = vi
      .fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ ticket: 'ticket-1', expires_in: 30 });
    const { manager, sockets, onError } = setup({ ticketProvider });
    manager.start();
    await tick();

    expect(sockets).toHaveLength(0);
    expect(onError).toHaveBeenCalledWith(
      expect.objectContaining({ type: 'error', code: 'ticket_failed' }),
    );
    await tick(1_000);
    expect(sockets).toHaveLength(1);
    manager.stop();
  });

  it('ignores malformed and unknown frames', async () => {
    const { manager, sockets, onEnvelope } = setup();
    manager.start();
    await tick();
    sockets[0]!.open();

    sockets[0]!.receive('not json');
    sockets[0]!.receive({ type: 'unknown' });
    await tick();

    expect(onEnvelope).not.toHaveBeenCalled();
    expect(sockets[0]!.sent).toEqual([]);
  });

  it('closes permanently when the session is revoked', async () => {
    const { manager, sockets, onSessionRevoked } = setup();
    manager.start();
    await tick();
    sockets[0]!.open();

    sockets[0]!.receive({ type: 'session_revoked' });
    await tick();

    expect(onSessionRevoked).toHaveBeenCalledTimes(1);
    expect(manager.getState()).toBe('closed');
    expect(sockets[0]!.closedWith).toBe(1000);
    await tick(60_000);
    expect(sockets).toHaveLength(1);
  });

  it('bounds queued client frames at 256 and flushes them in order on open', async () => {
    const { manager, sockets, onError } = setup();
    manager.start();
    await tick();

    for (let i = 0; i < 256; i += 1) {
      expect(manager.send({ type: 'typing', conversation_id: 'conv-1', state: 'start' })).toBe(
        true,
      );
    }
    expect(manager.send({ type: 'ping' })).toBe(false);
    expect(onError).toHaveBeenCalledWith(
      expect.objectContaining({ type: 'error', code: 'backpressure' }),
    );

    sockets[0]!.open();
    expect(sockets[0]!.sent).toHaveLength(256);
    expect(JSON.parse(sockets[0]!.sent[0]!)).toEqual({
      type: 'typing',
      conversation_id: 'conv-1',
      state: 'start',
    });
    manager.stop();
  });
});
