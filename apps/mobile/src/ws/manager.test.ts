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

function setup(
  onEnvelope: (frame: EnvelopeFrame) => Promise<void> | void = async () => undefined,
  onNotification: (frame: NotificationFrame) => void = () => undefined,
) {
  const sockets: MockWebSocket[] = [];
  let ticketIndex = 0;
  const ticketProvider = jest.fn(async () => {
    ticketIndex += 1;
    return { ticket: `ticket-${ticketIndex}`, expires_in: 30 };
  });
  const persist = jest.fn(onEnvelope);
  const notification = jest.fn(onNotification);
  const onStateChange = jest.fn();
  const onError = jest.fn();
  const onSessionRevoked = jest.fn();
  const handlers: RealtimeHandlers = {
    onEnvelope: persist,
    onNotification: notification,
    onStateChange,
    onError,
    onSessionRevoked,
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
    random: () => 0.5,
  });
  return {
    manager,
    sockets,
    ticketProvider,
    persist,
    notification,
    onStateChange,
    onError,
    onSessionRevoked,
  };
}

async function tick(ms = 0): Promise<void> {
  await jest.advanceTimersByTimeAsync(ms);
}

describe('RealtimeManager', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('routes a notification frame with its id only', async () => {
    const { manager, sockets, notification } = setup();
    manager.start();
    await tick();
    sockets[0]?.open();
    sockets[0]?.receive({ type: 'notification', notification_id: 'nt-1' });

    await tick();
    expect(notification).toHaveBeenCalledTimes(1);
    expect(notification).toHaveBeenCalledWith({ type: 'notification', notification_id: 'nt-1' });
  });

  it('fetches a fresh ticket and opens the realtime URL', async () => {
    const { manager, sockets, ticketProvider, onStateChange } = setup();
    manager.start();
    await tick();

    expect(ticketProvider).toHaveBeenCalledWith('device-1');
    expect(sockets).toHaveLength(1);
    expect(sockets[0]?.url).toBe('ws://localhost:8080/v1/realtime?ticket=ticket-1');
    expect(manager.getState()).toBe('connecting');

    sockets[0]?.open();
    expect(manager.getState()).toBe('connected');
    expect(onStateChange).toHaveBeenCalledWith('connected');
  });

  it('acks only after the envelope has been persisted locally', async () => {
    let release = (): void => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { manager, sockets, persist } = setup(() => gate);
    manager.start();
    await tick();
    sockets[0]?.open();
    sockets[0]?.receive(envelopeFrame());

    await tick();
    expect(persist).toHaveBeenCalledTimes(1);
    expect(sockets[0]?.sent).toEqual([]);

    release();
    await tick();
    expect(sockets[0]?.sent).toEqual([JSON.stringify({ type: 'ack', envelope_ids: ['env-1'] })]);
  });

  it('dispatches duplicates once but acks every delivery', async () => {
    const { manager, sockets, persist } = setup();
    manager.start();
    await tick();
    sockets[0]?.open();

    sockets[0]?.receive(envelopeFrame());
    await tick();
    sockets[0]?.receive(envelopeFrame());
    await tick();
    sockets[0]?.receive(envelopeFrame({ envelope_id: 'env-2' }));
    await tick();

    expect(persist).toHaveBeenCalledTimes(1);
    expect(sockets[0]?.sent).toHaveLength(3);
  });

  it('reconnects with backoff and always requests a fresh ticket', async () => {
    const { manager, sockets } = setup();
    manager.start();
    await tick();
    sockets[0]?.open();
    sockets[0]?.receive({ type: 'hello', device_id: 'device-1', server_time: 'now' });

    sockets[0]?.close(4408);
    await tick(999);
    expect(sockets).toHaveLength(1);
    await tick(1);
    expect(sockets).toHaveLength(2);
    expect(sockets[1]?.url).toContain('ticket=ticket-2');

    sockets[1]?.close(4408);
    await tick(1_999);
    expect(sockets).toHaveLength(2);
    await tick(1);
    expect(sockets).toHaveLength(3);
    expect(sockets[2]?.url).toContain('ticket=ticket-3');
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
    sockets[0]?.open();
    sockets[0]?.close(code);
    await tick(1_000);

    if (shouldReconnect) {
      expect(sockets).toHaveLength(2);
      expect(sockets[1]?.url).not.toBe(sockets[0]?.url);
    } else {
      expect(sockets).toHaveLength(1);
      expect(manager.getState()).toBe('closed');
    }
    manager.stop();
  });

  it('closes permanently when the session is revoked', async () => {
    const { manager, sockets, onSessionRevoked } = setup();
    manager.start();
    await tick();
    sockets[0]?.open();
    sockets[0]?.receive({ type: 'session_revoked' });
    await tick();

    expect(onSessionRevoked).toHaveBeenCalledTimes(1);
    expect(manager.getState()).toBe('closed');
    expect(sockets[0]?.closedWith).toBe(1000);
  });

  it('pauses on background and reconnects with a fresh ticket on resume', async () => {
    const { manager, sockets } = setup();
    manager.start();
    await tick();
    sockets[0]?.open();

    manager.pause();
    expect(sockets[0]?.closedWith).toBe(1000);
    expect(manager.getState()).toBe('closed');

    manager.resume();
    await tick();
    expect(sockets).toHaveLength(2);
    expect(sockets[1]?.url).toContain('ticket=ticket-2');
    manager.stop();
  });

  it('ignores malformed and unknown frames', async () => {
    const { manager, sockets, persist } = setup();
    manager.start();
    await tick();
    sockets[0]?.open();

    sockets[0]?.receive('not json');
    sockets[0]?.receive({ type: 'unknown' });
    await tick();

    expect(persist).not.toHaveBeenCalled();
    expect(sockets[0]?.sent).toEqual([]);
  });
});
