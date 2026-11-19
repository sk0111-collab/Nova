package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	refreshTokenTTL = 30 * 24 * time.Hour
	sessionCacheTTL = 60 * time.Second
	sessionCacheKey = "sess:"
)

// TokenPair is the token bundle returned by login and refresh. RefreshToken is
// only serialized to JSON for mobile clients; web clients receive it in a
// cookie instead (Section 8.1).
type TokenPair struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	User         *User  `json:"user,omitempty"`
}

// User is the authenticated user summary embedded in login responses.
type User struct {
	ID            string `json:"id"`
	Username      string `json:"username"`
	Email         string `json:"email"`
	DisplayName   string `json:"display_name"`
	EmailVerified bool   `json:"email_verified"`
}

// LoginResult carries either a token pair or an MFA challenge.
type LoginResult struct {
	Tokens      *TokenPair
	MFARequired bool
	MFATicket   string
}

// createSession inserts a new session row bound to a refresh token and caches
// it in Redis. Each rotation creates a new row with the same family so a replay
// of the previous token can be detected by its revoked row.
func (s *Service) createSession(ctx context.Context, userID uuid.UUID, familyID uuid.UUID, client, userAgent, ip string) (TokenPair, error) {
	refresh, err := NewToken()
	if err != nil {
		return TokenPair{}, err
	}
	sessionID := uuid.New()
	var storedIP any
	if ip != "" {
		storedIP = ip
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, user_agent, ip, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		sessionID, userID, familyID, refresh.Hash, client, nullString(userAgent), storedIP,
		time.Now().UTC().Add(refreshTokenTTL)); err != nil {
		return TokenPair{}, fmt.Errorf("insert session: %w", err)
	}
	s.cacheSession(ctx, sessionID)

	access, err := IssueAccessToken(s.Config.JWTSecret, userID.String(), sessionID.String(), time.Now().UTC())
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:  access,
		ExpiresIn:    AccessTokenExpiresIn(),
		RefreshToken: refresh.Value,
	}, nil
}

// Login authenticates a verified user by email or username and issues tokens.
// Missing identifiers still run a dummy Argon2id verify for timing parity.
func (s *Service) Login(ctx context.Context, identifier, password, client, userAgent, ip string) (*LoginResult, error) {
	identifier = normalizeEmail(identifier)
	var (
		userID       uuid.UUID
		passwordHash string
		totpEnabled  bool
		verified     bool
	)
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT u.id, c.password_hash, c.totp_enabled, u.email_verified_at IS NOT NULL
		FROM users u
		JOIN user_credentials c ON c.user_id = u.id
		WHERE (u.email = $1 OR u.username = $1)
		  AND u.status = 'active'`, identifier).Scan(&userID, &passwordHash, &totpEnabled, &verified)
	if errors.Is(err, pgx.ErrNoRows) {
		DummyVerifyPassword()
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("look up login identity: %w", err)
	}
	if !VerifyPassword(passwordHash, password) {
		return nil, ErrInvalidCredentials
	}
	if !verified {
		return nil, ErrEmailUnverified
	}
	if totpEnabled {
		ticket, err := s.issueMFATicket(ctx, userID, client, userAgent, ip)
		if err != nil {
			return nil, err
		}
		return &LoginResult{MFARequired: true, MFATicket: ticket}, nil
	}

	pair, err := s.createSession(ctx, userID, uuid.New(), client, userAgent, ip)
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

// Refresh rotates a refresh token. A token belonging to a revoked session is
// treated as reuse and revokes every session in its family (Section 8.1).
func (s *Service) Refresh(ctx context.Context, rawToken, client, userAgent, ip string) (TokenPair, error) {
	digest := TokenHash(rawToken)
	var (
		sessionID uuid.UUID
		userID    uuid.UUID
		familyID  uuid.UUID
		revoked   bool
	)
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT id, user_id, family_id, revoked_at IS NOT NULL
		FROM sessions WHERE refresh_token_hash = $1`, digest).
		Scan(&sessionID, &userID, &familyID, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenPair{}, ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, fmt.Errorf("look up refresh token: %w", err)
	}
	if revoked {
		if err := s.revokeFamily(ctx, familyID); err != nil {
			return TokenPair{}, err
		}
		return TokenPair{}, ErrInvalidRefreshToken
	}

	// Rotate: create a new session in the same family and revoke the old one.
	newPair, err := s.createSession(ctx, userID, familyID, client, userAgent, ip)
	if err != nil {
		return TokenPair{}, err
	}
	if err := s.revokeSession(ctx, sessionID); err != nil {
		return TokenPair{}, err
	}
	return newPair, nil
}

// Logout revokes the current session. Device revocation is handled by the
// devices package in P3; here we only tear down the session.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	id, err := uuid.Parse(sessionID)
	if err != nil {
		return ErrInvalidAccessToken
	}
	return s.revokeSession(ctx, id)
}

// SessionActive checks the Redis cache first, then the database. It refreshes
// the cache on a DB hit (Section 8.1).
func (s *Service) SessionActive(ctx context.Context, sessionID string) (bool, error) {
	id, ok := parseSessionID(sessionID)
	if !ok {
		return false, nil
	}
	if s.Redis != nil {
		val, err := s.Redis.Get(ctx, sessionCacheKey+id.String()).Result()
		if err == nil && val == "1" {
			return true, nil
		}
	}
	var active bool
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT revoked_at IS NULL AND expires_at > now() FROM sessions WHERE id = $1`, id).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check session: %w", err)
	}
	if active {
		s.cacheSession(ctx, id)
	}
	return active, nil
}

func (s *Service) cacheSession(ctx context.Context, sessionID uuid.UUID) {
	if s.Redis != nil {
		_ = s.Redis.Set(ctx, sessionCacheKey+sessionID.String(), "1", sessionCacheTTL).Err()
	}
}

func (s *Service) revokeSession(ctx context.Context, sessionID uuid.UUID) error {
	tag, err := s.DB.Pool.Exec(ctx, `
		UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, sessionID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if tag.RowsAffected() > 0 {
		s.evictSessionCache(ctx, sessionID)
	}
	return nil
}

func (s *Service) revokeFamily(ctx context.Context, familyID uuid.UUID) error {
	rows, err := s.DB.Pool.Query(ctx, `SELECT id FROM sessions WHERE family_id = $1 AND revoked_at IS NULL`, familyID)
	if err != nil {
		return fmt.Errorf("find family sessions: %w", err)
	}
	var toEvict []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan family session: %w", err)
		}
		toEvict = append(toEvict, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate family sessions: %w", err)
	}
	if _, err := s.DB.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE family_id = $1 AND revoked_at IS NULL`, familyID); err != nil {
		return fmt.Errorf("revoke session family: %w", err)
	}
	for _, id := range toEvict {
		s.evictSessionCache(ctx, id)
	}
	return nil
}

func (s *Service) evictSessionCache(ctx context.Context, sessionID uuid.UUID) {
	if s.Redis == nil {
		return
	}
	_ = s.Redis.Del(ctx, sessionCacheKey+sessionID.String()).Err()
	// A realtime subscriber will consume this and push `session_revoked` to the
	// user's devices (Section 10); delivery is wired up with the WS hub in P4.
	_ = s.Redis.Publish(ctx, "session_revoked", sessionID.String()).Err()
}

func (s *Service) loadUser(ctx context.Context, userID uuid.UUID) (*User, error) {
	var user User
	var id uuid.UUID
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT u.id, u.username, u.email, p.display_name, u.email_verified_at IS NOT NULL
		FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id
		WHERE u.id = $1`, userID).
		Scan(&id, &user.Username, &user.Email, &user.DisplayName, &user.EmailVerified)
	if err != nil {
		return nil, fmt.Errorf("load user: %w", err)
	}
	user.ID = id.String()
	return &user, nil
}

func (s *Service) issueMFATicket(ctx context.Context, userID uuid.UUID, client, userAgent, ip string) (string, error) {
	ticket, err := NewToken()
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(mfaTicketData{
		UserID: userID.String(), Client: client, UserAgent: userAgent, IP: ip, Attempts: 0,
	})
	if err != nil {
		return "", fmt.Errorf("encode MFA ticket: %w", err)
	}
	if s.Redis != nil {
		if err := s.Redis.Set(ctx, sessionCacheKey+"mfa:"+ticket.Value, string(data), 5*time.Minute).Err(); err != nil {
			return "", fmt.Errorf("store MFA ticket: %w", err)
		}
	}
	return ticket.Value, nil
}

type mfaTicketData struct {
	UserID    string `json:"user_id"`
	Client    string `json:"client"`
	UserAgent string `json:"user_agent"`
	IP        string `json:"ip"`
	Attempts  int    `json:"attempts"`
}

func nullString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func parseSessionID(raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	return id, err == nil
}

func parseUserID(raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	return id, err == nil
}
