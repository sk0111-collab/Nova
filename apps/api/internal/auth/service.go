// Package auth implements the identity endpoints and security primitives from
// NOVA_BUILD_SPEC.md Sections 8.1, 9.1, and 9.2.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

// Errors returned by the service layer. Handlers translate them to the public
// error shapes defined in Section 7.2.
var (
	ErrUsernameTaken       = errors.New("username is already taken")
	ErrInvalidToken        = errors.New("invalid or expired token")
	ErrInvalidCredentials  = errors.New("invalid credentials")
	ErrEmailUnverified     = errors.New("email is not verified")
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
	ErrSessionRevoked      = errors.New("session has been revoked")
	ErrSessionNotFound     = errors.New("session not found")
)

// Service owns the state used by the identity endpoints.
type Service struct {
	DB     *db.DB
	Redis  redis.UniversalClient
	Config *config.Config
	Logger *slog.Logger

	// FailedLoginHook observes rejected password attempts with the client IP
	// and submitted identifier. The security service hashes the identifier.
	FailedLoginHook func(context.Context, string, string)

	webAuthn    *webauthn.WebAuthn
	webAuthnErr error
}

// NewService constructs an identity service.
func NewService(database *db.DB, cache redis.UniversalClient, cfg *config.Config, logger *slog.Logger) *Service {
	wa, err := newWebAuthn(cfg)
	return &Service{
		DB: database, Redis: cache, Config: cfg, Logger: logger,
		webAuthn: wa, webAuthnErr: err,
	}
}

// SetFailedLoginHook wires durable security telemetry for rejected logins.
func (s *Service) SetFailedLoginHook(hook func(context.Context, string, string)) {
	s.FailedLoginHook = hook
}

// TokenResult is a freshly generated opaque token and its SHA-256 digest.
type TokenResult struct {
	Value string
	Hash  []byte
}

// NewToken returns a 32-byte crypto/rand token encoded with base64url. The raw
// value is sent once; only the hash of that exact value is persisted, matching
// TokenHash so VerifyEmail and refresh can recompute the same digest.
func NewToken() (TokenResult, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return TokenResult{}, fmt.Errorf("generate token: %w", err)
	}
	value := base64.RawURLEncoding.EncodeToString(raw)
	return TokenResult{
		Value: value,
		Hash:  TokenHash(value),
	}, nil
}

// TokenHash returns the SHA-256 digest of an opaque token.
func TokenHash(token string) []byte {
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func normalizeUsername(username string) string {
	normalized := strings.ToLower(strings.TrimSpace(username))
	var b strings.Builder
	for _, r := range normalized {
		b.WriteRune(r)
	}
	return b.String()
}
