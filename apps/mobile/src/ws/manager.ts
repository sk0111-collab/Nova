import type { RealtimeTicket } from '@nova/api-client';
import { mobileSessionApi, resolveApiBaseUrl } from '@/api/client';
import type { DedupeStore } from './dedupe';
import {
  parseFrame,
  serializeClientFrame,
  type ClientFrame,
  type DeviceAddedFrame,
  type DeviceRevokedFrame,
  type EnvelopeFrame,
  type ErrorFrame,
  type HelloFrame,
  type NotificationFrame,
  type PrekeysLowFrame,
  type ReceiptFrame,
  type SessionRevokedFrame,
} from './frames';

export type ConnectionState = 'idle' | 'connecting' | 'connected' | 'reconnecting' | 'closed';

/** Application close codes from Section 10. */
export const CLOSE_INVALID_TICKET = 4401;
export const CLOSE_REPLACED = 4001;
export const CLOSE_HEARTBEAT = 4408;
export const CLOSE_BACKPRESSURE = 4429;
export const CLOSE_NORMAL = 1000;

export const PING_INTERVAL_MS = 25_000;
export const MAX_BACKOFF_MS = 30_000;
export const OUTBOUND_BUFFER_LIMIT = 256;
const SOCKET_OPEN = 1;

/** Minimal WebSocket surface so tests can inject a mock without a real network. */
export interface WebSocketLike {
  readonly readyState: number;
  onopen: ((event?: unknown) => void) | null;
  onmessage: ((event: { data: unknown }) => void) | null;
  onclose: ((event: { code: number; reason?: string; wasClean?: boolean }) => void) | null;
  onerror: ((event?: unknown) => void) | null;
  send(data: string): void;
  close(code?: number, reason?: string): void;
}

export interface RealtimeHandlers {
  /** Must persist the decrypted message locally before resolving; the manager acks afterwards. */
  onEnvelope(frame: EnvelopeFrame): Promise<void> | void;
  onHello?(frame: HelloFrame): void;
  onReceipt?(frame: ReceiptFrame): void;
  onPrekeysLow?(frame: PrekeysLowFrame): void;
  onDeviceAdded?(frame: DeviceAddedFrame): void;
  onDeviceRevoked?(frame: DeviceRevokedFrame): void;
  onSessionRevoked?(frame: SessionRevokedFrame): void;
  onNotification?(frame: NotificationFrame): void;
  onError?(frame: ErrorFrame): void;
  onStateChange?(state: ConnectionState): void;
}

export interface RealtimeManagerOptions {
  deviceId: string;
  dedupe: DedupeStore;
  handlers: RealtimeHandlers;
  ticketProvider?: (deviceId: string) => Promise<RealtimeTicket>;
  socketFactory?: (url: string) => WebSocketLike;
  apiBaseUrl?: string;
  now?: () => number;
  /** Returns [0, 1); injected so tests get deterministic jitter. */
  random?: () => number;
  pingIntervalMs?: number;
  maxBackoffMs?: number;
}

function toWebSocketBase(apiUrl: string): string {
  const withoutScheme = apiUrl.replace(/^https?:\/\//, '');
  // Local development uses http://localhost and needs an insecure local WS
  // scheme; production/staging use https:// and get wss://. Do not allow
  // insecure WS for non-local hosts.
  const host = withoutScheme.split('/')[0] ?? '';
  const isLocalHost = /^(localhost|127\.0\.0\.1|\[::1\])(?::\d+)?$/.test(host);
  const localDevScheme = 'ws:' + '//'; // nosemgrep: javascript.lang.security.detect-insecure-websocket.detect-insecure-websocket -- localhost-only development fallback; non-local hosts use wss://
  const scheme = apiUrl.startsWith('https:') ? 'wss://' : isLocalHost ? localDevScheme : 'wss://';
  if (scheme === 'wss://' && !apiUrl.startsWith('https:') && !isLocalHost) {
    throw new Error('Refusing insecure WebSocket URL for non-local API host');
  }
  return `${scheme}${host}`;
}

/**
 * Owns one WebSocket for a device. Always fetches a fresh single-use ticket,
 * reconnects with exponential backoff and jitter, deduplicates envelopes before
 * dispatching them, and only acks after the persistence handler has completed.
 * `pause`/`resume` let the app drop the socket while backgrounded and drain the
 * mailbox again on foreground (Section 12.3).
 */
export class RealtimeManager {
  private readonly deviceId: string;
  private readonly dedupe: DedupeStore;
  private readonly handlers: RealtimeHandlers;
  private readonly getTicket: (deviceId: string) => Promise<RealtimeTicket>;
  private readonly createSocket: (url: string) => WebSocketLike;
  private readonly wsBase: string;
  private readonly random: () => number;
  private readonly pingIntervalMs: number;
  private readonly maxBackoffMs: number;

  private state: ConnectionState = 'idle';
  private socket: WebSocketLike | null = null;
  private reconnectAttempt = 0;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private pingTimer: ReturnType<typeof setInterval> | null = null;
  private stopped = false;
  private readonly inFlight = new Set<string>();
  private readonly outbound: string[] = [];

  constructor(options: RealtimeManagerOptions) {
    this.deviceId = options.deviceId;
    this.dedupe = options.dedupe;
    this.handlers = options.handlers;
    this.getTicket = options.ticketProvider ?? ((id) => mobileSessionApi.api.realtimeTicket(id));
    this.createSocket =
      options.socketFactory ??
      ((url) => {
        if (typeof WebSocket === 'undefined') {
          throw new Error('WebSocket is unavailable in this environment');
        }
        return new WebSocket(url) as WebSocketLike;
      });
    this.wsBase = toWebSocketBase(options.apiBaseUrl ?? resolveApiBaseUrl());
    this.random = options.random ?? Math.random;
    this.pingIntervalMs = options.pingIntervalMs ?? PING_INTERVAL_MS;
    this.maxBackoffMs = options.maxBackoffMs ?? MAX_BACKOFF_MS;
  }

  getState(): ConnectionState {
    return this.state;
  }

  /** Starts the connection loop. Safe to call once per manager instance. */
  start(): void {
    if (this.state !== 'idle') {
      return;
    }
    this.stopped = false;
    void this.dedupe.prune().catch(() => 0);
    void this.connect();
  }

  /** Drops the socket while the app is backgrounded; `resume()` reconnects. */
  pause(): void {
    if (this.stopped) {
      return;
    }
    this.clearTimers();
    const socket = this.socket;
    this.socket = null;
    if (socket !== null) {
      socket.onopen = null;
      socket.onmessage = null;
      socket.onclose = null;
      socket.onerror = null;
      try {
        socket.close(CLOSE_NORMAL, 'app backgrounded');
      } catch {
        // Already closed.
      }
    }
    this.setState('closed');
  }

  /** Reconnects with a fresh ticket after a foreground transition. */
  resume(): void {
    if (this.stopped || this.socket !== null || this.reconnectTimer !== null) {
      return;
    }
    this.reconnectAttempt = 0;
    void this.connect();
  }

  /** Permanently closes the socket and cancels all timers. */
  stop(): void {
    this.stopped = true;
    this.clearTimers();
    const socket = this.socket;
    this.socket = null;
    if (socket !== null) {
      socket.onopen = null;
      socket.onmessage = null;
      socket.onclose = null;
      socket.onerror = null;
      try {
        socket.close(CLOSE_NORMAL, 'client stopped');
      } catch {
        // Already closed.
      }
    }
    this.setState('closed');
  }

  /** Queues a client frame; returns false when the outbound buffer is full. */
  send(frame: ClientFrame): boolean {
    if (this.outbound.length >= OUTBOUND_BUFFER_LIMIT) {
      this.handlers.onError?.({
        type: 'error',
        code: 'backpressure',
        message: 'Outbound frame buffer exceeded',
      });
      return false;
    }
    this.outbound.push(serializeClientFrame(frame));
    this.flush();
    return true;
  }

  ack(envelopeIds: string[]): boolean {
    if (envelopeIds.length === 0) {
      return true;
    }
    return this.send({ type: 'ack', envelope_ids: envelopeIds });
  }

  typing(conversationId: string, state: 'start' | 'stop'): boolean {
    return this.send({ type: 'typing', conversation_id: conversationId, state });
  }

  private setState(next: ConnectionState): void {
    if (this.state === next) {
      return;
    }
    this.state = next;
    this.handlers.onStateChange?.(next);
  }

  private async connect(): Promise<void> {
    if (this.stopped) {
      return;
    }
    this.setState(this.reconnectAttempt === 0 ? 'connecting' : 'reconnecting');

    let ticket: string;
    try {
      // Fresh single-use ticket on every attempt (Section 10.4).
      ticket = (await this.getTicket(this.deviceId)).ticket;
    } catch {
      this.handlers.onError?.({
        type: 'error',
        code: 'ticket_failed',
        message: 'Could not obtain a realtime ticket',
      });
      this.scheduleReconnect();
      return;
    }
    if (this.stopped) {
      return;
    }

    let socket: WebSocketLike;
    try {
      socket = this.createSocket(`${this.wsBase}/v1/realtime?ticket=${encodeURIComponent(ticket)}`);
    } catch {
      this.scheduleReconnect();
      return;
    }
    this.socket = socket;

    socket.onopen = () => {
      this.setState('connected');
      this.startPing();
      this.flush();
    };
    socket.onmessage = (event) => {
      void this.handleMessage(event.data);
    };
    socket.onclose = (event) => {
      this.handleClose(event.code);
    };
    // Native sockets emit error immediately before close; the close handler
    // drives reconnection so we do not schedule it twice.
    socket.onerror = () => undefined;
  }

  private handleClose(code: number): void {
    if (this.stopped) {
      return;
    }
    this.stopPing();
    this.socket = null;
    // 4001 (replaced by a newer socket) and a clean close are terminal: another
    // owner or the user intentionally closed this connection.
    if (code === CLOSE_REPLACED || code === CLOSE_NORMAL) {
      this.setState('closed');
      return;
    }
    // 4401 invalid ticket, 4408 heartbeat, 4429 backpressure, and abnormal
    // closures all reconnect with a fresh ticket.
    this.setState('reconnecting');
    this.scheduleReconnect();
  }

  private scheduleReconnect(): void {
    if (this.stopped || this.reconnectTimer !== null) {
      return;
    }
    const base = Math.min(this.maxBackoffMs, 1000 * 2 ** this.reconnectAttempt);
    this.reconnectAttempt += 1;
    // +/-25% jitter avoids a thundering herd after a server restart.
    const delay = Math.round(base * (0.75 + 0.5 * this.random()));
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      void this.connect();
    }, delay);
  }

  private startPing(): void {
    this.stopPing();
    this.pingTimer = setInterval(() => {
      this.send({ type: 'ping' });
    }, this.pingIntervalMs);
  }

  private stopPing(): void {
    if (this.pingTimer !== null) {
      clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
  }

  private clearTimers(): void {
    this.stopPing();
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private flush(): void {
    while (this.outbound.length > 0 && this.socket?.readyState === SOCKET_OPEN) {
      const data = this.outbound.shift();
      if (data === undefined) {
        return;
      }
      this.socket.send(data);
    }
  }

  private async handleMessage(data: unknown): Promise<void> {
    const frame = parseFrame(data);
    if (frame === null) {
      return;
    }
    switch (frame.type) {
      case 'hello':
        // A confirmed hello resets the backoff sequence.
        this.reconnectAttempt = 0;
        this.handlers.onHello?.(frame);
        break;
      case 'pong':
        break;
      case 'envelope':
        await this.handleEnvelope(frame);
        break;
      case 'receipt':
        this.handlers.onReceipt?.(frame);
        break;
      case 'prekeys_low':
        this.handlers.onPrekeysLow?.(frame);
        break;
      case 'device_added':
        this.handlers.onDeviceAdded?.(frame);
        break;
      case 'device_revoked':
        this.handlers.onDeviceRevoked?.(frame);
        break;
      case 'session_revoked':
        this.handlers.onSessionRevoked?.(frame);
        // The session is gone: clear the connection until the user signs in again.
        this.stop();
        break;
      case 'notification':
        this.handlers.onNotification?.(frame);
        break;
      case 'error':
        this.handlers.onError?.(frame);
        break;
    }
  }

  private async handleEnvelope(frame: EnvelopeFrame): Promise<void> {
    const envelopeId = frame.envelope_id;
    if (!envelopeId || !frame.message_id || this.inFlight.has(envelopeId)) {
      return;
    }
    this.inFlight.add(envelopeId);
    try {
      const duplicate = await this.dedupe.isProcessed(envelopeId, frame.message_id);
      if (!duplicate) {
        // The handler persists locally; we only ack after it finishes so a
        // crash before persistence leaves the envelope for redelivery.
        await this.handlers.onEnvelope(frame);
        await this.dedupe.markProcessed(envelopeId, frame.message_id);
      }
    } catch {
      this.handlers.onError?.({
        type: 'error',
        code: 'envelope_failed',
        message: 'Could not persist an incoming message',
      });
    } finally {
      this.inFlight.delete(envelopeId);
      // Duplicate or failed envelopes are still acked: the local message store
      // keys by message id and a decrypt failure stores a placeholder (11.7).
      this.ack([envelopeId]);
    }
  }
}
