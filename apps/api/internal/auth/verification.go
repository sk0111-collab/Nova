package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// VerifyEmail consumes a single-use verification token and marks the account
// verified. Expired, used, and unknown tokens all fail identically.
func (s *Service) VerifyEmail(ctx context.Context, token string) error {
	digest := TokenHash(token)
	return s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var userID uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE email_tokens
			SET used_at = now()
			WHERE token_hash = $1
			  AND purpose = 'verify_email'
			  AND used_at IS NULL
			  AND expires_at > now()
			RETURNING user_id`, digest).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidToken
		}
		if err != nil {
			return fmt.Errorf("consume verification token: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE users
			SET email_verified_at = now(), updated_at = now()
			WHERE id = $1 AND email_verified_at IS NULL`, userID); err != nil {
			return fmt.Errorf("mark email verified: %w", err)
		}
		return nil
	})
}

// ResendVerification queues another verification message for an unverified
// account. It always succeeds so callers cannot probe which emails exist.
func (s *Service) ResendVerification(ctx context.Context, email string) error {
	email = normalizeEmail(email)
	var userID uuid.UUID
	var verified bool
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT id, email_verified_at IS NOT NULL
		FROM users WHERE email = $1`, email).Scan(&userID, &verified)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up user for verification resend: %w", err)
	}
	if verified {
		return nil
	}

	token, err := NewToken()
	if err != nil {
		return err
	}
	return s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_tokens (user_id, purpose, token_hash, expires_at)
			VALUES ($1, 'verify_email', $2, $3)`,
			userID, token.Hash, time.Now().UTC().Add(verifyTokenTTL)); err != nil {
			return fmt.Errorf("insert verification token: %w", err)
		}
		data, err := json.Marshal(map[string]string{"token": token.Value, "email": email})
		if err != nil {
			return fmt.Errorf("encode email data: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_outbox (to_email, template, data)
			VALUES ($1, 'verify_email', $2)`, email, string(data)); err != nil {
			return fmt.Errorf("queue verification email: %w", err)
		}
		return nil
	})
}
