import type { GroupEvent } from '@nova/api-client';

/** Human-readable, content-free text for a group system message. */
export function groupEventText(event: GroupEvent, currentUserId?: string): string {
  const actor =
    event.actor_user_id === currentUserId
      ? 'You'
      : event.actor_display_name || event.actor_username;
  const target =
    event.target_user_id === currentUserId
      ? 'you'
      : event.target_display_name || event.target_username || 'a member';

  switch (event.type) {
    case 'created':
      return `${actor} created the group`;
    case 'member_added':
      return `${actor} added ${target}`;
    case 'member_removed':
      return `${actor} removed ${target}`;
    case 'member_left':
      return `${target === 'you' ? 'You' : target} left the group`;
    case 'renamed':
      return `${actor} renamed the group`;
    case 'role_changed':
      return `${actor} changed ${target}'s role`;
    default:
      return `${actor} updated the group`;
  }
}
