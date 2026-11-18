package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/httpx"
)

const resetTokenTTL = time.Hour

// ForgotPassword queues a password-reset email when the address is known. It
// always returns success so callers cannot enumerate accounts (Section 8.1).
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	email = normalizeEmail(email)
	var userID uuid.UUID
	err := s.DB.Pool.QueryRow(ctx, `SELECT id FROM users WHERE email = $1 AND status = 'active'`, email).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up reset identity: %w", err)
	}

	token, err := NewToken()
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]string{"token": token.Value, "email": email})
	if err != nil {
		return fmt.Errorf("encode reset email data: %w", err)
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE email_tokens
			SET used_at = now()
			WHERE user_id = $1 AND purpose = 'reset_password' AND used_at IS NULL`, userID); err != nil {
			return fmt.Errorf("invalidate previous reset tokens: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_tokens (user_id, purpose, token_hash, expires_at)
			VALUES ($1, 'reset_password', $2, $3)`,
			userID, token.Hash, time.Now().UTC().Add(resetTokenTTL)); err != nil {
			return fmt.Errorf("insert reset token: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_outbox (to_email, template, data)
			VALUES ($1, 'reset_password', $2)`, email, string(data)); err != nil {
			return fmt.Errorf("queue reset email: %w", err)
		}
		return nil
	})
	return err
}

// ResetPassword consumes a single-use reset token, replaces the password hash,
// and revokes every session belonging to the user.
func (s *Service) ResetPassword(ctx context.Context, token, newPassword string) error {
	digest := TokenHash(token)
	var (
		userID   uuid.UUID
		username string
		email    string
	)
	err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE email_tokens
			SET used_at = now()
			WHERE token_hash = $1
			  AND purpose = 'reset_password'
			  AND used_at IS NULL
			  AND expires_at > now()
			RETURNING user_id`, digest).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidToken
		}
		if err != nil {
			return fmt.Errorf("consume reset token: %w", err)
		}
		if err := tx.QueryRow(ctx, `SELECT username, email FROM users WHERE id = $1`, userID).Scan(&username, &email); err != nil {
			return fmt.Errorf("load reset identity: %w", err)
		}
		if err := ValidatePassword(newPassword, username, email); err != nil {
			return httpx.ValidationError(err.Error(), nil)
		}
		hash, err := HashPassword(newPassword)
		if err != nil {
			return fmt.Errorf("hash new password: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE user_credentials
			SET password_hash = $1, updated_at = now()
			WHERE user_id = $2`, hash, userID); err != nil {
			return fmt.Errorf("store new password: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.revokeUserSessions(ctx, userID, nil)
}

// ChangePassword verifies the current password and replaces it, revoking every
// other session so only the device making the change stays signed in.
func (s *Service) ChangePassword(ctx context.Context, userID, sessionID, currentPassword, newPassword string) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return ErrInvalidAccessToken
	}
	var (
		hash     string
		username string
		email    string
	)
	err = s.DB.Pool.QueryRow(ctx, `
		SELECT c.password_hash, u.username, u.email
		FROM user_credentials c JOIN users u ON u.id = c.user_id
		WHERE c.user_id = $1`, userUUID).Scan(&hash, &username, &email)
	if err != nil {
		return fmt.Errorf("load credentials: %w", err)
	}
	if !VerifyPassword(hash, currentPassword) {
		return ErrInvalidCredentials
	}
	if err := ValidatePassword(newPassword, username, email); err != nil {
		return httpx.ValidationError(err.Error(), nil)
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE user_credentials
		SET password_hash = $1, updated_at = now()
		WHERE user_id = $2`, newHash, userUUID); err != nil {
		return fmt.Errorf("store new password: %w", err)
	}

	var except *uuid.UUID
	if id, err := uuid.Parse(sessionID); err == nil {
		except = &id
	}
	return s.revokeUserSessions(ctx, userUUID, except)
}

func (s *Service) revokeUserSessions(ctx context.Context, userID uuid.UUID, except *uuid.UUID) error {
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT id FROM sessions
		WHERE user_id = $1 AND revoked_at IS NULL AND ($2::uuid IS NULL OR id <> $2)`, userID, except)
	if err != nil {
		return fmt.Errorf("find user sessions: %w", err)
	}
	var toEvict []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan user session: %w", err)
		}
		toEvict = append(toEvict, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate user sessions: %w", err)
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE sessions SET revoked_at = now()
		WHERE user_id = $1 AND revoked_at IS NULL AND ($2::uuid IS NULL OR id <> $2)`, userID, except); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	for _, id := range toEvict {
		s.evictSessionCache(ctx, id)
	}
	return nil
}
