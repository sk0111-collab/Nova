// Package devices implements the per-device registration and lifecycle
// endpoints from NOVA_BUILD_SPEC.md Section 8.3.
package devices

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/notifications"
)

// Section 8.3 and Section 9.4 limits.
const (
	MaxActiveDevices = 10
	maxPreKeyBytes   = 4096
	maxSigBytes      = 512
	maxNameBytes     = 100
)

// Errors translated to public HTTP responses by the handler.
var (
	ErrDeviceLimit     = errors.New("active device limit reached")
	ErrDeviceNotFound  = errors.New("device not found")
	ErrInvalidDevice   = errors.New("invalid device")
	ErrSessionMismatch = errors.New("session does not belong to caller")
)

// PreKeyInput is one public one-time prekey supplied by a client.
type PreKeyInput struct {
	ID        int64
	PublicKey []byte
}

// RegisterRequest is the decoded device registration payload.
type RegisterRequest struct {
	Name            string
	Platform        string
	RegistrationID  int64
	IdentityKey     []byte
	SignedPreKeyID  int64
	SignedPreKey    []byte
	SignedPreKeySig []byte
	OneTimePreKeys  []PreKeyInput
}

// View is one entry of GET /devices.
type View struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Platform   string     `json:"platform"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	Status     string     `json:"status"`
	Current    bool       `json:"current"`
}

// SessionRevoker is the subset of the auth service used to tear down the
// session bound to a revoked device.
type SessionRevoker interface {
	RevokeSession(ctx context.Context, userID, sessionID string) error
}

// Service owns device registration and lifecycle operations.
type Service struct {
	DB       *db.DB
	hooks    EventHook
	sessions SessionRevoker

	// RegistrationHook observes successful registrations for security spike
	// detection. It receives only the authenticated user ID.
	RegistrationHook func(context.Context, string)
}

// NewService constructs a device service. A nil hook discards events; the API
// wires an outbox-backed hook so the P4 realtime layer can fan them out.
func NewService(database *db.DB, hook EventHook, sessions SessionRevoker) *Service {
	if hook == nil {
		hook = NoopHook{}
	}
	return &Service{DB: database, hooks: hook, sessions: sessions}
}

// SetRegistrationHook wires durable security telemetry for new devices.
func (s *Service) SetRegistrationHook(hook func(context.Context, string)) {
	s.RegistrationHook = hook
}

// Register validates and stores a new device, binds it to the current
// session, and records the new-device notification, email, and event hook.
func (s *Service) Register(ctx context.Context, userID, sessionID string, req RegisterRequest) (string, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return "", ErrInvalidDevice
	}
	sessionUUID, err := uuid.Parse(sessionID)
	if err != nil {
		return "", ErrSessionMismatch
	}
	if err := validateRegister(req); err != nil {
		return "", err
	}

	var ownerID uuid.UUID
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT user_id FROM sessions WHERE id = $1`, sessionUUID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrSessionMismatch
		}
		return "", fmt.Errorf("load session owner: %w", err)
	}
	if ownerID != userUUID {
		return "", ErrSessionMismatch
	}

	deviceID := uuid.New()
	var email string
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var active int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM devices
			WHERE user_id = $1 AND status = 'active'`, userUUID).Scan(&active); err != nil {
			return fmt.Errorf("count active devices: %w", err)
		}
		if active >= MaxActiveDevices {
			return ErrDeviceLimit
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO devices (
				id, user_id, session_id, name, platform, registration_id,
				identity_key, signed_prekey_id, signed_prekey, signed_prekey_sig
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			deviceID, userUUID, sessionUUID, req.Name, req.Platform, req.RegistrationID,
			req.IdentityKey, req.SignedPreKeyID, req.SignedPreKey, req.SignedPreKeySig); err != nil {
			return fmt.Errorf("insert device: %w", err)
		}

		for _, key := range req.OneTimePreKeys {
			if _, err := tx.Exec(ctx, `
				INSERT INTO one_time_prekeys (device_id, key_id, public_key)
				VALUES ($1, $2, $3)
				ON CONFLICT (device_id, key_id) DO UPDATE SET public_key = EXCLUDED.public_key`,
				deviceID, key.ID, key.PublicKey); err != nil {
				return fmt.Errorf("insert one-time prekey: %w", err)
			}
		}

		if _, err := notifications.InsertCreated(ctx, tx, notifications.InsertParams{
			UserID: userUUID, Type: "new_device", EntityType: "device", EntityID: &deviceID,
		}); err != nil {
			return fmt.Errorf("insert new-device notification: %w", err)
		}

		if err := tx.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, userUUID).Scan(&email); err != nil {
			return fmt.Errorf("load user email: %w", err)
		}
		data, err := json.Marshal(map[string]string{
			"name":     req.Name,
			"platform": req.Platform,
		})
		if err != nil {
			return fmt.Errorf("encode new-device email: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_outbox (to_email, template, data)
			VALUES ($1, 'new_device', $2)`, email, data); err != nil {
			return fmt.Errorf("queue new-device email: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	if err := s.hooks.DeviceAdded(ctx, userID, deviceID.String(), sessionID); err != nil {
		// The device is already committed; a failed fan-out is logged by the
		// hook and must not roll back registration.
		_ = err
	}
	if s.RegistrationHook != nil {
		s.RegistrationHook(ctx, userID)
	}
	return deviceID.String(), nil
}

// List returns all of the caller's devices, newest first.
func (s *Service) List(ctx context.Context, userID, currentSessionID string) ([]View, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrInvalidDevice
	}
	current, _ := uuid.Parse(currentSessionID)

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT id, name, platform, created_at, last_seen_at, status, session_id
		FROM devices WHERE user_id = $1
		ORDER BY created_at DESC, id DESC`, id)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()

	items := make([]View, 0)
	for rows.Next() {
		var item View
		var id uuid.UUID
		var sessionID *uuid.UUID
		if err := rows.Scan(&id, &item.Name, &item.Platform, &item.CreatedAt,
			&item.LastSeenAt, &item.Status, &sessionID); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		item.ID = id.String()
		if sessionID != nil && *sessionID == current {
			item.Current = true
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate devices: %w", err)
	}
	return items, nil
}

// Revoke marks one of the caller's devices revoked, tears down its session,
// deletes its pending envelopes, and emits a device_revoked event.
func (s *Service) Revoke(ctx context.Context, userID, deviceID, currentSessionID string) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return ErrDeviceNotFound
	}
	target, err := uuid.Parse(deviceID)
	if err != nil {
		return ErrDeviceNotFound
	}

	var sessionID *uuid.UUID
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT session_id FROM devices
			WHERE id = $1 AND user_id = $2 AND status = 'active'`,
			target, userUUID).Scan(&sessionID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrDeviceNotFound
			}
			return fmt.Errorf("load device: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE devices SET status = 'revoked', revoked_at = now()
			WHERE id = $1 AND user_id = $2`, target, userUUID); err != nil {
			return fmt.Errorf("revoke device: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM message_envelopes WHERE recipient_device_id = $1`, target); err != nil {
			return fmt.Errorf("delete pending envelopes: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if sessionID != nil && s.sessions != nil {
		// A missing or already-revoked session is not an error here; the
		// device itself was owned by the caller and has been revoked.
		_ = s.sessions.RevokeSession(ctx, userID, sessionID.String())
	}
	if err := s.hooks.DeviceRevoked(ctx, userID, deviceID, currentSessionID); err != nil {
		_ = err
	}
	return nil
}

func validateRegister(req RegisterRequest) error {
	if strings.TrimSpace(req.Name) == "" || len(req.Name) > maxNameBytes {
		return ErrInvalidDevice
	}
	switch req.Platform {
	case "ios", "android", "web":
	default:
		return ErrInvalidDevice
	}
	if req.RegistrationID <= 0 {
		return ErrInvalidDevice
	}
	if len(req.IdentityKey) == 0 || len(req.IdentityKey) > maxPreKeyBytes {
		return ErrInvalidDevice
	}
	if req.SignedPreKeyID <= 0 || len(req.SignedPreKey) == 0 ||
		len(req.SignedPreKey) > maxPreKeyBytes || len(req.SignedPreKeySig) == 0 ||
		len(req.SignedPreKeySig) > maxSigBytes {
		return ErrInvalidDevice
	}
	if len(req.OneTimePreKeys) < 1 || len(req.OneTimePreKeys) > 100 {
		return ErrInvalidDevice
	}
	for _, key := range req.OneTimePreKeys {
		if key.ID <= 0 || len(key.PublicKey) == 0 || len(key.PublicKey) > maxPreKeyBytes {
			return ErrInvalidDevice
		}
	}
	return nil
}

// DecodeKey decodes a base64-encoded public key from a request body.
func DecodeKey(value string) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) == 0 || len(decoded) > maxPreKeyBytes {
		return nil, ErrInvalidDevice
	}
	return decoded, nil
}

// DecodeSignature decodes a base64-encoded signature from a request body.
func DecodeSignature(value string) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) == 0 || len(decoded) > maxSigBytes {
		return nil, ErrInvalidDevice
	}
	return decoded, nil
}
