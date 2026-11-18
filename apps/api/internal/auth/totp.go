package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

const (
	mfaTicketTTL      = 5 * time.Minute
	maxMFAAttempts    = 5
	recoveryCodeCount = 10
)

var (
	// ErrInvalidMFACode covers wrong TOTP and wrong/spent recovery codes.
	ErrInvalidMFACode = errors.New("invalid MFA code")
	// ErrInvalidMFATicket covers missing, expired, and exhausted MFA tickets.
	ErrInvalidMFATicket = errors.New("invalid MFA ticket")
	// ErrMFAUnavailable is returned when TOTP has not been enrolled.
	ErrMFAUnavailable = errors.New("TOTP is not enrolled")
)

// TOTPSetup is shown once when enrollment begins.
type TOTPSetup struct {
	OTPAuthURI string `json:"otpauth_uri"`
	Secret     string `json:"secret"`
}

// TOTPSetup generates a TOTP secret, stores it encrypted, and returns the
// authenticator URI. totp_enabled stays false until Confirm succeeds.
func (s *Service) TOTPSetup(ctx context.Context, userID string) (*TOTPSetup, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrInvalidAccessToken
	}
	var email string
	if err := s.DB.Pool.QueryRow(ctx, `SELECT email FROM users WHERE id = $1`, id).Scan(&email); err != nil {
		return nil, fmt.Errorf("load MFA identity: %w", err)
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer: "Nova", AccountName: email, Period: 30,
		SecretSize: 20, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		return nil, fmt.Errorf("generate TOTP secret: %w", err)
	}
	encrypted, err := encryptWithDataKey(s.Config.DataKey, []byte(key.Secret()))
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE user_credentials
		SET totp_secret_enc = $1, totp_enabled = false, updated_at = now()
		WHERE user_id = $2`, encrypted, id); err != nil {
		return nil, fmt.Errorf("store TOTP secret: %w", err)
	}
	return &TOTPSetup{OTPAuthURI: key.URL(), Secret: key.Secret()}, nil
}

// TOTPConfirm enables TOTP after a valid code and returns ten single-use
// recovery codes. Only their hashes are stored.
func (s *Service) TOTPConfirm(ctx context.Context, userID, code string) ([]string, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrInvalidAccessToken
	}
	var encrypted []byte
	if err := s.DB.Pool.QueryRow(ctx, `SELECT totp_secret_enc FROM user_credentials WHERE user_id = $1`, id).Scan(&encrypted); err != nil {
		return nil, fmt.Errorf("load TOTP secret: %w", err)
	}
	if len(encrypted) == 0 {
		return nil, ErrMFAUnavailable
	}
	secret, err := decryptWithDataKey(s.Config.DataKey, encrypted)
	if err != nil {
		return nil, err
	}
	if !totp.Validate(code, string(secret)) {
		return nil, ErrInvalidMFACode
	}
	codes, err := newRecoveryCodes(recoveryCodeCount)
	if err != nil {
		return nil, err
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			DELETE FROM mfa_recovery_codes WHERE user_id = $1`, id); err != nil {
			return fmt.Errorf("clear old recovery codes: %w", err)
		}
		for _, value := range codes {
			if _, err := tx.Exec(ctx, `
				INSERT INTO mfa_recovery_codes (user_id, code_hash)
				VALUES ($1, $2)`, id, recoveryCodeHash(value)); err != nil {
				return fmt.Errorf("store recovery code: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE user_credentials SET totp_enabled = true, updated_at = now() WHERE user_id = $1`, id); err != nil {
			return fmt.Errorf("enable TOTP: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// TOTPDisable requires both the password and a valid second factor.
func (s *Service) TOTPDisable(ctx context.Context, userID, password, code string) error {
	id, err := uuid.Parse(userID)
	if err != nil {
		return ErrInvalidAccessToken
	}
	var hash string
	if err := s.DB.Pool.QueryRow(ctx, `SELECT password_hash FROM user_credentials WHERE user_id = $1`, id).Scan(&hash); err != nil {
		return fmt.Errorf("load credentials: %w", err)
	}
	if !VerifyPassword(hash, password) {
		return ErrInvalidCredentials
	}
	valid, err := s.verifyMFAValue(ctx, id, code)
	if err != nil {
		return err
	}
	if !valid {
		return ErrInvalidMFACode
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			DELETE FROM mfa_recovery_codes WHERE user_id = $1`, id); err != nil {
			return fmt.Errorf("delete recovery codes: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE user_credentials
			SET totp_enabled = false, totp_secret_enc = NULL, updated_at = now()
			WHERE user_id = $1`, id); err != nil {
			return fmt.Errorf("disable TOTP: %w", err)
		}
		return nil
	})
	return err
}

// VerifyMFA consumes an mfa_ticket and a TOTP or recovery code, then issues a
// token pair. A ticket allows at most five failed attempts.
func (s *Service) VerifyMFA(ctx context.Context, ticket, code string) (*LoginResult, error) {
	if s.Redis == nil {
		return nil, ErrInvalidMFATicket
	}
	key := sessionCacheKey + "mfa:" + ticket
	raw, err := s.Redis.GetDel(ctx, key).Result()
	if err != nil {
		return nil, ErrInvalidMFATicket
	}
	var data mfaTicketData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, ErrInvalidMFATicket
	}
	if data.Attempts >= maxMFAAttempts {
		return nil, ErrInvalidMFATicket
	}
	userID, err := uuid.Parse(data.UserID)
	if err != nil {
		return nil, ErrInvalidMFATicket
	}
	valid, err := s.verifyMFAValue(ctx, userID, code)
	if err != nil {
		return nil, err
	}
	if !valid {
		data.Attempts++
		ttl, err := s.Redis.TTL(ctx, key).Result()
		if err != nil || ttl <= 0 {
			ttl = mfaTicketTTL
		}
		if data.Attempts < maxMFAAttempts {
			encoded, err := json.Marshal(data)
			if err != nil {
				return nil, fmt.Errorf("encode MFA ticket: %w", err)
			}
			_ = s.Redis.Set(ctx, key, string(encoded), ttl).Err()
		}
		return nil, ErrInvalidMFACode
	}

	pair, err := s.createSession(ctx, userID, uuid.New(), data.Client, data.UserAgent, data.IP)
	if err != nil {
		return nil, err
	}
	user, err := s.loadUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	pair.User = user
	return &LoginResult{Tokens: &pair}, nil
}

// verifyMFAValue accepts either a current TOTP code or an unused recovery code.
// A spent recovery code is consumed atomically.
func (s *Service) verifyMFAValue(ctx context.Context, userID uuid.UUID, code string) (bool, error) {
	var encrypted []byte
	var enabled bool
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT totp_secret_enc, totp_enabled FROM user_credentials WHERE user_id = $1`, userID).
		Scan(&encrypted, &enabled)
	if err != nil {
		return false, fmt.Errorf("load MFA state: %w", err)
	}
	if enabled && len(encrypted) > 0 {
		secret, err := decryptWithDataKey(s.Config.DataKey, encrypted)
		if err != nil {
			return false, err
		}
		if totp.Validate(code, string(secret)) {
			return true, nil
		}
	}
	tag, err := s.DB.Pool.Exec(ctx, `
		UPDATE mfa_recovery_codes
		SET used_at = now()
		WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`,
		userID, recoveryCodeHash(code))
	if err != nil {
		return false, fmt.Errorf("consume recovery code: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func recoveryCodeHash(code string) []byte {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	digest := sha256.Sum256([]byte(normalized))
	return digest[:]
}

func newRecoveryCodes(count int) ([]string, error) {
	encoding := base32.StdEncoding.WithPadding(base32.NoPadding)
	codes := make([]string, count)
	for i := range codes {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("generate recovery code: %w", err)
		}
		value := encoding.EncodeToString(raw)
		codes[i] = value[:4] + "-" + value[4:8] + "-" + value[8:12] + "-" + value[12:16]
	}
	return codes, nil
}
