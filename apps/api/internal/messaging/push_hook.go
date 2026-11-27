package messaging

import "context"

// PushHook sends the content-free "new_message" signal after a message
// commits. The interface stays local so messaging does not depend on the push
// service; the API wires the notifications service into it at startup.
type PushHook interface {
	NotifyNewMessage(ctx context.Context, userID string) error
}

// NoopPushHook is used when no push service is configured (tests and tools).
type NoopPushHook struct{}

// NotifyNewMessage implements PushHook.
func (NoopPushHook) NotifyNewMessage(context.Context, string) error { return nil }

// SetPushHook installs the hook notified for each message recipient.
func (s *Service) SetPushHook(hook PushHook) {
	if hook == nil {
		hook = NoopPushHook{}
	}
	s.pushes = hook
}
