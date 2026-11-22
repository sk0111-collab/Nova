/** Realtime protocol frames from Section 10 of the build spec. */

export interface HelloFrame {
  type: 'hello';
  device_id: string;
  server_time: string;
}

export interface EnvelopeFrame {
  type: 'envelope';
  envelope_id: string;
  message_id: string;
  conversation_id: string;
  sender_user_id: string;
  sender_device_id: string;
  envelope_type: number;
  ciphertext: string;
  created_at: string;
}

export interface ReceiptFrame {
  type: 'receipt';
  message_id: string;
  conversation_id: string;
  user_id: string;
  kind: 'delivered' | 'read';
  at: string;
}

export interface PrekeysLowFrame {
  type: 'prekeys_low';
  count: number;
}

export interface DeviceInfo {
  id: string;
  name: string;
  platform: string;
}

export interface DeviceAddedFrame {
  type: 'device_added';
  device: DeviceInfo;
}

export interface DeviceRevokedFrame {
  type: 'device_revoked';
  device_id: string;
}

export interface SessionRevokedFrame {
  type: 'session_revoked';
}

export interface NotificationFrame {
  type: 'notification';
  notification_id: string;
}

export interface PongFrame {
  type: 'pong';
}

export interface ErrorFrame {
  type: 'error';
  code: string;
  message: string;
}

export type ServerFrame =
  | HelloFrame
  | EnvelopeFrame
  | ReceiptFrame
  | PrekeysLowFrame
  | DeviceAddedFrame
  | DeviceRevokedFrame
  | SessionRevokedFrame
  | NotificationFrame
  | PongFrame
  | ErrorFrame;

const SERVER_FRAME_TYPES = new Set<ServerFrame['type']>([
  'hello',
  'envelope',
  'receipt',
  'prekeys_low',
  'device_added',
  'device_revoked',
  'session_revoked',
  'notification',
  'pong',
  'error',
]);

/** Parses a JSON text frame; unknown/malformed frames are ignored for forward compatibility. */
export function parseFrame(data: unknown): ServerFrame | null {
  if (typeof data !== 'string') {
    return null;
  }
  let value: unknown;
  try {
    value = JSON.parse(data);
  } catch {
    return null;
  }
  if (typeof value !== 'object' || value === null) {
    return null;
  }
  const type = (value as { type?: unknown }).type;
  if (typeof type !== 'string' || !SERVER_FRAME_TYPES.has(type as ServerFrame['type'])) {
    return null;
  }
  return value as ServerFrame;
}

export type ClientFrame =
  | { type: 'ack'; envelope_ids: string[] }
  | { type: 'ping' }
  | { type: 'typing'; conversation_id: string; state: 'start' | 'stop' };

export function serializeClientFrame(frame: ClientFrame): string {
  return JSON.stringify(frame);
}
