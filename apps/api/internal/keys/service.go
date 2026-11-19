// Package keys implements signed-prekey rotation, one-time-prekey
// replenishment, and prekey bundle retrieval from Section 8.3.
package keys

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
)

// Limits from Section 8.3.
const (
	MaxPreKeysPerCall = 100
	MaxStoredPreKeys  = 500
	maxKeyBytes       = 4096
	maxSigBytes       = 512
)

// Errors translated to public HTTP responses by the handler.
var (
	ErrDeviceNotFound = errors.New("device not found")
	ErrPreKeyLimit    = errors.New("one-time prekey limit reached")
	ErrInvalidKey     = errors.New("invalid key material")
)

// PreKeyInput is one public one-time prekey supplied by a client.
type PreKeyInput struct {
	ID        int64
	PublicKey []byte
}

// SignedPreKey is a device's current signed prekey material.
type SignedPreKey struct {
	ID        int64
	PublicKey []byte
	Signature []byte
}

// Service owns key-storage operations.
type Service struct {
	DB *db.DB
}

// NewService constructs a keys service.
func NewService(database *db.DB) *Service {
	return &Service{DB: database}
}

// UpdateSignedPreKey replaces the caller device's signed prekey.
func (s *Service) UpdateSignedPreKey(ctx context.Context, userID, deviceID string, key SignedPreKey) error {
	deviceUUID, userUUID, err := s.ownedDevice(ctx, userID, deviceID)
	if err != nil {
		return err
	}
	if err := validateSignedPreKey(key); err != nil {
		return err
	}
	tag, err := s.DB.Pool.Exec(ctx, `
		UPDATE devices
		SET signed_prekey_id = $1, signed_prekey = $2, signed_prekey_sig = $3,
		    signed_prekey_at = now()
		WHERE id = $4 AND user_id = $5 AND status = 'active'`,
		key.ID, key.PublicKey, key.Signature, deviceUUID, userUUID)
	if err != nil {
		return fmt.Errorf("update signed prekey: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

// AddPreKeys stores one-time prekeys for a caller-owned device, enforcing the
// 500-key cap atomically so concurrent replenishment cannot exceed it.
func (s *Service) AddPreKeys(ctx context.Context, userID, deviceID string, keys []PreKeyInput) error {
	deviceUUID, _, err := s.ownedDevice(ctx, userID, deviceID)
	if err != nil {
		return err
	}
	if len(keys) == 0 || len(keys) > MaxPreKeysPerCall {
		return ErrInvalidKey
	}
	for _, key := range keys {
		if key.ID <= 0 || len(key.PublicKey) == 0 || len(key.PublicKey) > maxKeyBytes {
			return ErrInvalidKey
		}
	}

	return s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		for _, key := range keys {
			if _, err := tx.Exec(ctx, `
				INSERT INTO one_time_prekeys (device_id, key_id, public_key)
				VALUES ($1, $2, $3)
				ON CONFLICT (device_id, key_id) DO UPDATE SET public_key = EXCLUDED.public_key`,
				deviceUUID, key.ID, key.PublicKey); err != nil {
				return fmt.Errorf("insert one-time prekey: %w", err)
			}
		}
		var count int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM one_time_prekeys WHERE device_id = $1`, deviceUUID).Scan(&count); err != nil {
			return fmt.Errorf("count one-time prekeys: %w", err)
		}
		if count > MaxStoredPreKeys {
			return ErrPreKeyLimit
		}
		return nil
	})
}

// PreKeyCount returns the number of stored one-time prekeys for a device.
func (s *Service) PreKeyCount(ctx context.Context, userID, deviceID string) (int, error) {
	deviceUUID, _, err := s.ownedDevice(ctx, userID, deviceID)
	if err != nil {
		return 0, err
	}
	var count int
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT count(*) FROM one_time_prekeys WHERE device_id = $1`, deviceUUID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count one-time prekeys: %w", err)
	}
	return count, nil
}

func (s *Service) ownedDevice(ctx context.Context, userID, deviceID string) (uuid.UUID, uuid.UUID, error) {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrInvalidKey
	}
	deviceUUID, err := uuid.Parse(deviceID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrDeviceNotFound
	}
	var ownerID uuid.UUID
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT user_id FROM devices WHERE id = $1`, deviceUUID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, uuid.Nil, ErrDeviceNotFound
		}
		return uuid.Nil, uuid.Nil, fmt.Errorf("load device owner: %w", err)
	}
	if ownerID != userUUID {
		return uuid.Nil, uuid.Nil, ErrDeviceNotFound
	}
	return deviceUUID, userUUID, nil
}

func validateSignedPreKey(key SignedPreKey) error {
	if key.ID <= 0 || len(key.PublicKey) == 0 || len(key.PublicKey) > maxKeyBytes ||
		len(key.Signature) == 0 || len(key.Signature) > maxSigBytes {
		return ErrInvalidKey
	}
	return nil
}
