package notifications

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/platform"
)

// ErrDeviceNotFound is returned when the target device is not an active device
// owned by the authenticated user. The handler maps it to 404 so a caller
// cannot enumerate other users' devices.
var ErrDeviceNotFound = errors.New("device not found")

// RegisterRequest is the body of POST /push/register.
type RegisterRequest struct {
	DeviceID string
	Provider string
	Token    string
}

// Service stores push tokens and sends generic pushes (Section 8.8).
type Service struct {
	DB     *db.DB
	Pusher platform.Pusher
}

// NewService builds the push service. The pusher is a log-only stub in dev.
func NewService(database *db.DB, pusher platform.Pusher) *Service {
	return &Service{DB: database, Pusher: pusher}
}

// Register stores the device's provider token, replacing any prior token for
// the same (provider, token) pair. Device ownership is verified server-side.
func (s *Service) Register(ctx context.Context, userID string, req RegisterRequest) error {
	deviceUUID, err := s.ownedDevice(ctx, userID, req.DeviceID)
	if err != nil {
		return err
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		INSERT INTO push_tokens (device_id, provider, token)
		VALUES ($1, $2, $3)
		ON CONFLICT (provider, token) DO UPDATE
			SET device_id = EXCLUDED.device_id, created_at = now()`,
		deviceUUID, req.Provider, req.Token,
	); err != nil {
		return fmt.Errorf("store push token: %w", err)
	}
	return nil
}

// Unregister removes all push tokens belonging to the caller's device.
func (s *Service) Unregister(ctx context.Context, userID, deviceID string) error {
	deviceUUID, err := s.ownedDevice(ctx, userID, deviceID)
	if err != nil {
		return err
	}
	if _, err := s.DB.Pool.Exec(ctx, `DELETE FROM push_tokens WHERE device_id = $1`, deviceUUID); err != nil {
		return fmt.Errorf("delete push tokens: %w", err)
	}
	return nil
}

// NotifyNewMessage sends a content-free push to every registered token of the
// user's devices. It is the entry point the message fan-out calls in P10; it
// lives here now so the log-only provider and payload builder are exercised.
func (s *Service) NotifyNewMessage(ctx context.Context, userID string) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("parse user id: %w", err)
	}
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT pt.token FROM push_tokens pt
		JOIN devices d ON d.id = pt.device_id
		WHERE d.user_id = $1 AND d.status = 'active'`, userUUID)
	if err != nil {
		return fmt.Errorf("list push tokens: %w", err)
	}
	defer rows.Close()

	tokens := make([]string, 0)
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return fmt.Errorf("scan push token: %w", err)
		}
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate push tokens: %w", err)
	}

	payload := NewPayload(NewMessage)
	return s.Pusher.Send(ctx, tokens, platform.PushMessage{
		Type:  string(payload.Type),
		Title: payload.Title,
	})
}

// NotifyNotification sends the generic Section 8.8 "notification" signal.
// It carries no entity id, actor id, or content: those stay in the database.
// Pushes are skipped when the user has no active devices with tokens.
func (s *Service) NotifyNotification(ctx context.Context, userID string) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("parse user id: %w", err)
	}
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT pt.token FROM push_tokens pt
		JOIN devices d ON d.id = pt.device_id
		WHERE d.user_id = $1 AND d.status = 'active'`, userUUID)
	if err != nil {
		return fmt.Errorf("list push tokens: %w", err)
	}
	defer rows.Close()

	tokens := make([]string, 0)
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return fmt.Errorf("scan push token: %w", err)
		}
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate push tokens: %w", err)
	}
	if len(tokens) == 0 {
		return nil
	}

	payload := NewPayload(Notification)
	return s.Pusher.Send(ctx, tokens, platform.PushMessage{
		Type:  string(payload.Type),
		Title: payload.Title,
	})
}

// ownedDevice returns the UUID of an active device owned by userID.
func (s *Service) ownedDevice(ctx context.Context, userID, deviceID string) (uuid.UUID, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse user id: %w", err)
	}
	deviceUUID, err := uuid.Parse(deviceID)
	if err != nil {
		return uuid.Nil, ErrDeviceNotFound
	}

	var ownerID uuid.UUID
	err = s.DB.Pool.QueryRow(ctx, `
		SELECT user_id FROM devices WHERE id = $1 AND status = 'active'`, deviceUUID).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrDeviceNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("load device owner: %w", err)
	}
	if ownerID != userUUID {
		return uuid.Nil, ErrDeviceNotFound
	}
	return deviceUUID, nil
}
