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

const verifyTokenTTL = 24 * time.Hour

// Register creates an unverified account and queues a verification email. It
// returns a surrogate user ID even when the email already exists so callers
// cannot enumerate registered addresses; username conflicts are the documented
// exception.
func (s *Service) Register(ctx context.Context, email, username, password string) (uuid.UUID, error) {
	email = normalizeEmail(email)
	username = normalizeUsername(username)

	if err := ValidatePassword(password, username, email); err != nil {
		return uuid.Nil, httpx.ValidationError(err.Error(), nil)
	}

	hash, err := HashPassword(password)
	if err != nil {
		return uuid.Nil, fmt.Errorf("hash password: %w", err)
	}
	token, err := NewToken()
	if err != nil {
		return uuid.Nil, err
	}

	var userID uuid.UUID
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var taken int
		err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE username = $1`, username).Scan(&taken)
		if err == nil {
			return ErrUsernameTaken
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check username: %w", err)
		}

		var existingID uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&existingID)
		if err == nil {
			userID = existingID
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check email: %w", err)
		}

		err = tx.QueryRow(ctx, `
			INSERT INTO users (email, username)
			VALUES ($1, $2)
			RETURNING id`, email, username).Scan(&userID)
		if err != nil {
			return fmt.Errorf("insert user: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_profiles (user_id) VALUES ($1)`, userID); err != nil {
			return fmt.Errorf("insert profile: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, userID, hash); err != nil {
			return fmt.Errorf("insert credentials: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_tokens (user_id, purpose, token_hash, expires_at)
			VALUES ($1, 'verify_email', $2, $3)`, userID, token.Hash, time.Now().UTC().Add(verifyTokenTTL)); err != nil {
			return fmt.Errorf("insert verification token: %w", err)
		}

		data, err := json.Marshal(map[string]string{
			"token": token.Value,
			"email": email,
		})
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
	if err != nil {
		return uuid.Nil, err
	}
	return userID, nil
}
