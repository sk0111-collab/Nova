import { parseFrame, serializeClientFrame } from './frames';

describe('parseFrame', () => {
  it('parses a known server frame', () => {
    expect(
      parseFrame(
        JSON.stringify({
          type: 'envelope',
          envelope_id: 'env-1',
          message_id: 'msg-1',
          conversation_id: 'conv-1',
          sender_user_id: 'user-1',
          sender_device_id: 'dev-1',
          envelope_type: 3,
          ciphertext: 'YmFzZTY0',
          created_at: '2026-01-01T00:00:00Z',
        }),
      ),
    ).toMatchObject({ type: 'envelope', envelope_id: 'env-1' });
  });

  it('parses a notification frame', () => {
    expect(parseFrame(JSON.stringify({ type: 'notification', notification_id: 'nt-1' }))).toEqual({
      type: 'notification',
      notification_id: 'nt-1',
    });
  });

  it.each(['not json', '{}', '{"type":"unknown"}', '[]'])('ignores %p', (data) => {
    expect(parseFrame(data)).toBeNull();
  });

  it('ignores non-string data', () => {
    expect(parseFrame({ type: 'pong' })).toBeNull();
  });
});

describe('serializeClientFrame', () => {
  it('serializes ack, ping and typing frames as JSON', () => {
    expect(JSON.parse(serializeClientFrame({ type: 'ack', envelope_ids: ['env-1'] }))).toEqual({
      type: 'ack',
      envelope_ids: ['env-1'],
    });
    expect(serializeClientFrame({ type: 'ping' })).toBe('{"type":"ping"}');
    expect(
      JSON.parse(
        serializeClientFrame({
          type: 'typing',
          conversation_id: 'conv-1',
          state: 'start',
        }),
      ),
    ).toEqual({ type: 'typing', conversation_id: 'conv-1', state: 'start' });
  });
});
