package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/nova/nova/apps/api/internal/db"
)

// EventHook reports device lifecycle changes to the realtime layer. WS
// delivery is implemented in P4; the default hook records the domain event in
// the outbox table so the outbox_publisher can fan it out to the user's other
// devices.
type EventHook interface {
	DeviceAdded(ctx context.Context, userID, deviceID, excludeSessionID string) error
	DeviceRevoked(ctx context.Context, userID, deviceID, excludeSessionID string) error
}

// Event is the payload written to the outbox table for device events.
type Event struct {
	Type             string `json:"type"`
	UserID           string `json:"user_id"`
	DeviceID         string `json:"device_id"`
	ExcludeSessionID string `json:"exclude_session_id,omitempty"`
}

// OutboxHook persists device events for the P4 realtime fan-out.
type OutboxHook struct {
	DB     *db.DB
	Logger *slog.Logger
}

// DeviceAdded records a device_added event.
func (h OutboxHook) DeviceAdded(ctx context.Context, userID, deviceID, excludeSessionID string) error {
	return h.publish(ctx, "device_added", userID, deviceID, excludeSessionID)
}

// DeviceRevoked records a device_revoked event.
func (h OutboxHook) DeviceRevoked(ctx context.Context, userID, deviceID, excludeSessionID string) error {
	return h.publish(ctx, "device_revoked", userID, deviceID, excludeSessionID)
}

func (h OutboxHook) publish(ctx context.Context, eventType, userID, deviceID, excludeSessionID string) error {
	payload, err := json.Marshal(Event{
		Type:             eventType,
		UserID:           userID,
		DeviceID:         deviceID,
		ExcludeSessionID: excludeSessionID,
	})
	if err != nil {
		return fmt.Errorf("encode device event: %w", err)
	}
	if _, err := h.DB.Pool.Exec(ctx, `
		INSERT INTO outbox (topic, payload) VALUES ($1, $2)`, eventType, payload); err != nil {
		return fmt.Errorf("publish device event: %w", err)
	}
	return nil
}

// NoopHook discards device events. It is used in tests and in processes that
// do not participate in realtime fan-out.
type NoopHook struct{}

// DeviceAdded implements EventHook.
func (NoopHook) DeviceAdded(context.Context, string, string, string) error { return nil }

// DeviceRevoked implements EventHook.
func (NoopHook) DeviceRevoked(context.Context, string, string, string) error { return nil }
