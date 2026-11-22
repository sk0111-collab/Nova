// Package platform holds thin adapters behind interfaces so tests can fake
// external services (Section 4.3, L5 Platform).
package platform

import (
	"context"
	"log/slog"
)

// PushMessage is a generic, privacy-safe push body. Private content is not
// representable: callers build it with notifications.NewPayload.
type PushMessage struct {
	Type  string `json:"type"`
	Title string `json:"title"`
}

// Pusher delivers a push message to a set of device tokens.
type Pusher interface {
	Send(ctx context.Context, tokens []string, message PushMessage) error
}

// LogPusher is the development stub. It records that a push would be sent and
// never calls a real FCM/APNs provider (configured in P13). Tokens are treated
// as credentials and are never written to logs.
type LogPusher struct {
	Logger *slog.Logger
}

// Send implements Pusher.
func (p LogPusher) Send(_ context.Context, tokens []string, message PushMessage) error {
	if len(tokens) == 0 {
		return nil
	}
	logger := p.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("push delivery (log-only provider)",
		"recipient_count", len(tokens),
		"type", message.Type,
		"title", message.Title,
	)
	return nil
}
