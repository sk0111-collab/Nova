// Package keys implements signed-prekey rotation, one-time-prekey
// replenishment, and prekey bundle retrieval from Section 8.3.
package keys

import (
	"context"
	"encoding/base64"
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
	// LowPreKeyThreshold is the one-time-prekey count below which a device is
	// notified to replenish its supply (Section 10.2 prekeys_low frame).
	LowPreKeyThreshold = 20
)

// Errors translated to public HTTP responses by the handler.
var (
	ErrDeviceNotFound = errors.New("device not found")
	ErrUserNotFound   = errors.New("user not found")
	ErrPreKeyLimit    = errors.New("one-time prekey limit reached")
	ErrBlocked        = errors.New("bundles are unavailable between blocked users")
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

// PreKeyHook notifies the realtime layer when a device's one-time prekey
// supply runs low after a bundle consumption.
type PreKeyHook interface {
	PreKeysLow(ctx context.Context, deviceID string, count int) error
}

// NoopPreKeyHook discards prekey notifications.
type NoopPreKeyHook struct{}

// PreKeysLow implements PreKeyHook.
func (NoopPreKeyHook) PreKeysLow(context.Context, string, int) error { return nil }

// Service owns key-storage operations.
type Service struct {
	DB      *db.DB
	preKeys PreKeyHook
}

// NewService constructs a keys service.
func NewService(database *db.DB) *Service {
	return &Service{DB: database, preKeys: NoopPreKeyHook{}}
}

// SetPreKeyHook installs the hook notified when a device's one-time prekeys
// run low.
func (s *Service) SetPreKeyHook(hook PreKeyHook) {
	if hook == nil {
		hook = NoopPreKeyHook{}
	}
	s.preKeys = hook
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

// BundleResponse is the POST /keys/bundles response.
type BundleResponse struct {
	UserID  string         `json:"user_id"`
	Devices []DeviceBundle `json:"devices"`
}

// DeviceBundle is one active device's public key material with a single
// one-time prekey consumed for this fetch.
type DeviceBundle struct {
	DeviceID       string           `json:"device_id"`
	RegistrationID int64            `json:"registration_id"`
	IdentityKey    string           `json:"identity_key"`
	SignedPreKey   SignedPreKeyView `json:"signed_prekey"`
	OneTimePreKey  *PreKeyView      `json:"one_time_prekey"`
}

// SignedPreKeyView is the JSON shape of a signed prekey.
type SignedPreKeyView struct {
	ID        int64  `json:"id"`
	PublicKey string `json:"public_key"`
	Signature string `json:"signature"`
}

// PreKeyView is the JSON shape of a public one-time prekey.
type PreKeyView struct {
	ID        int64  `json:"id"`
	PublicKey string `json:"public_key"`
}

// Bundles returns the target user's active-device bundles. It atomically
// consumes one one-time prekey per device using FOR UPDATE SKIP LOCKED, so 50
// parallel claims can never receive the same key. Bundles are refused when
// either user has blocked the other (Section 8.3).
func (s *Service) Bundles(ctx context.Context, callerUserID, targetUserID string) (*BundleResponse, error) {
	caller, err := uuid.Parse(callerUserID)
	if err != nil {
		return nil, ErrInvalidKey
	}
	target, err := uuid.Parse(targetUserID)
	if err != nil {
		return nil, ErrUserNotFound
	}

	var exists bool
	if err := s.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, target).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check target user: %w", err)
	}
	if !exists {
		return nil, ErrUserNotFound
	}
	var blocked bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM blocks
			WHERE (blocker_id = $1 AND blocked_id = $2)
			   OR (blocker_id = $2 AND blocked_id = $1)
		)`, caller, target).Scan(&blocked); err != nil {
		return nil, fmt.Errorf("check block relationship: %w", err)
	}
	if blocked {
		return nil, ErrBlocked
	}

	response := &BundleResponse{UserID: target.String(), Devices: make([]DeviceBundle, 0)}
	type lowPreKeys struct {
		deviceID string
		count    int
	}
	lowDevices := make([]lowPreKeys, 0)
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		// Collect the devices and close the result set before running any
		// nested queries: a pgx transaction has a single connection, so Query
		// and QueryRow cannot be interleaved on it.
		type targetDevice struct {
			id             uuid.UUID
			registrationID int64
			identityKey    []byte
			signedKey      []byte
			signature      []byte
			keyID          int64
		}
		rows, err := tx.Query(ctx, `
			SELECT id, registration_id, identity_key, signed_prekey_id,
			       signed_prekey, signed_prekey_sig
			FROM devices
			WHERE user_id = $1 AND status = 'active'
			ORDER BY created_at, id`, target)
		if err != nil {
			return fmt.Errorf("query target devices: %w", err)
		}
		devices := make([]targetDevice, 0)
		for rows.Next() {
			var device targetDevice
			if err := rows.Scan(&device.id, &device.registrationID, &device.identityKey,
				&device.keyID, &device.signedKey, &device.signature); err != nil {
				rows.Close()
				return fmt.Errorf("scan target device: %w", err)
			}
			devices = append(devices, device)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate target devices: %w", err)
		}
		rows.Close()

		for _, device := range devices {
			bundle := DeviceBundle{
				DeviceID:       device.id.String(),
				RegistrationID: device.registrationID,
				IdentityKey:    base64.StdEncoding.EncodeToString(device.identityKey),
				SignedPreKey: SignedPreKeyView{
					ID:        device.keyID,
					PublicKey: base64.StdEncoding.EncodeToString(device.signedKey),
					Signature: base64.StdEncoding.EncodeToString(device.signature),
				},
			}
			var consumedID int64
			var publicKey []byte
			err := tx.QueryRow(ctx, `
				DELETE FROM one_time_prekeys
				WHERE ctid = (
					SELECT ctid FROM one_time_prekeys
					WHERE device_id = $1
					FOR UPDATE SKIP LOCKED
					LIMIT 1
				)
				RETURNING key_id, public_key`, device.id).Scan(&consumedID, &publicKey)
			if err == nil {
				bundle.OneTimePreKey = &PreKeyView{
					ID:        consumedID,
					PublicKey: base64.StdEncoding.EncodeToString(publicKey),
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("consume one-time prekey: %w", err)
			}
			// A device with fewer than the threshold of remaining one-time
			// prekeys is notified to replenish after the batch commits.
			var remaining int
			if err := tx.QueryRow(ctx,
				`SELECT count(*) FROM one_time_prekeys WHERE device_id = $1`, device.id).
				Scan(&remaining); err != nil {
				return fmt.Errorf("count remaining one-time prekeys: %w", err)
			}
			if remaining < LowPreKeyThreshold {
				lowDevices = append(lowDevices, lowPreKeys{deviceID: device.id.String(), count: remaining})
			}
			response.Devices = append(response.Devices, bundle)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, low := range lowDevices {
		_ = s.preKeys.PreKeysLow(ctx, low.deviceID, low.count)
	}
	return response, nil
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
