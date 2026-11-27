import { describe, expect, it } from 'vitest';
import type { GroupEvent } from '@nova/api-client';
import { groupEventText } from './group-events';

function event(overrides: Partial<GroupEvent>): GroupEvent {
  return {
    id: 'event-1',
    type: 'created',
    actor_user_id: 'actor',
    actor_username: 'alice',
    actor_display_name: 'Alice',
    created_at: '2026-01-01T00:00:00.000Z',
    ...overrides,
  };
}

describe('groupEventText', () => {
  it('uses local names and never includes message content', () => {
    expect(groupEventText(event({ type: 'created' }), 'actor')).toBe('You created the group');
    expect(
      groupEventText(
        event({
          type: 'member_added',
          target_user_id: 'target',
          target_username: 'bob',
          target_display_name: 'Bob',
        }),
        'actor',
      ),
    ).toBe('You added Bob');
  });

  it('describes self-leave and role changes', () => {
    expect(groupEventText(event({ type: 'member_left', target_user_id: 'actor' }), 'actor')).toBe(
      'You left the group',
    );
    expect(
      groupEventText(
        event({
          type: 'role_changed',
          target_user_id: 'target',
          target_display_name: 'Bob',
        }),
      ),
    ).toBe("Alice changed Bob's role");
  });
});
