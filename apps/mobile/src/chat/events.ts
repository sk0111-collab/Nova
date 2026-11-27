/** Lightweight event bus connecting global realtime handlers to chat views. */

export type ChatEvent =
  | { kind: 'message'; conversationId: string }
  | { kind: 'receipt'; conversationId: string; messageId: string }
  | { kind: 'group-changed'; conversationId: string }
  | { kind: 'devices-changed' }
  | { kind: 'app-lock-changed' };

type Listener = (event: ChatEvent) => void;

const listeners = new Set<Listener>();

export function subscribeChatEvents(listener: Listener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function emitChatEvent(event: ChatEvent): void {
  for (const listener of listeners) {
    listener(event);
  }
}

/** The conversation currently on screen; incoming messages there are marked read. */
let activeConversationId: string | null = null;

export function setActiveConversation(conversationId: string | null): void {
  activeConversationId = conversationId;
}

export function getActiveConversation(): string | null {
  return activeConversationId;
}
