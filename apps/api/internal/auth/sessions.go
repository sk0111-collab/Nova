package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// sessionInserter is the subset of pgx used to insert a session row. Both
// *pgx.Pool and pgx.Tx satisfy it, so a refresh rotation can insert the
// replacement and revoke the old session in one transaction.
type sessionInserter interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// createSession inserts a new session row bound to a refresh token and caches
// it in Redis. Each rotation creates a new row with the same family so a replay
// of the previous token can be detected by its revoked row.
func (s *Service) createSession(ctx context.Context, userID uuid.UUID, familyID uuid.UUID, client, userAgent, ip string) (TokenPair, error) {
	pair, sessionID, err := s.insertSession(ctx, s.DB.Pool, userID, familyID, client, userAgent, ip)
	if err != nil {
		return TokenPair{}, err
	}
	s.cacheSession(ctx, sessionID)
	return pair, nil
}

func (s *Service) insertSession(ctx context.Context, q sessionInserter, userID uuid.UUID, familyID uuid.UUID, client, userAgent, ip string) (TokenPair, uuid.UUID, error) {
	refresh, err := NewToken()
	if err != nil {
		return TokenPair{}, uuid.Nil, err
	}
	sessionID := uuid.New()
	var storedIP any
	if ip != "" {
		storedIP = ip
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, user_agent, ip, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		sessionID, userID, familyID, refresh.Hash, client, nullString(userAgent), storedIP,
		time.Now().UTC().Add(refreshTokenTTL)); err != nil {
		return TokenPair{}, uuid.Nil, fmt.Errorf("insert session: %w", err)
	}

	access, err := IssueAccessToken(s.Config.JWTSecret, userID.String(), sessionID.String(), time.Now().UTC())
	if err != nil {
		return TokenPair{}, uuid.Nil, err
	}
	return TokenPair{
		AccessToken:  access,
		ExpiresIn:    AccessTokenExpiresIn(),
		RefreshToken: refresh.Value,
	}, sessionID, nil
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
		return nil, s.failedLogin(ctx, identifier, ip)
	}
	if err != nil {
		return nil, fmt.Errorf("look up login identity: %w", err)
	}
	if !VerifyPassword(passwordHash, password) {
		return nil, s.failedLogin(ctx, identifier, ip)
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

// failedLogin records the attempt before returning the uniform credential
// error so responses never reveal whether the identifier exists.
func (s *Service) failedLogin(ctx context.Context, identifier, ip string) error {
	if s.FailedLoginHook != nil {
		s.FailedLoginHook(ctx, ip, identifier)
	}
	return ErrInvalidCredentials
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

	// Rotate atomically: create the replacement in the same family, carry over
	// device bindings, and revoke the old session. Devices are bound to their
	// login session (Section 9.1) and must follow a rotation or their realtime
	// tickets and message sends would be rejected after a silent refresh.
	var (
		newPair      TokenPair
		newSessionID uuid.UUID
		revokedOld   bool
	)
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		pair, id, err := s.insertSession(ctx, tx, userID, familyID, client, userAgent, ip)
		if err != nil {
			return err
		}
		newPair, newSessionID = pair, id
		if _, err := tx.Exec(ctx, `
			UPDATE devices SET session_id = $1
			WHERE user_id = $2 AND session_id = $3`, newSessionID, userID, sessionID); err != nil {
			return fmt.Errorf("rebind devices to rotated session: %w", err)
		}
		tag, err := tx.Exec(ctx, `
			UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, sessionID)
		if err != nil {
			return fmt.Errorf("revoke rotated session: %w", err)
		}
		revokedOld = tag.RowsAffected() > 0
		return nil
	})
	if err != nil {
		return TokenPair{}, err
	}
	s.cacheSession(ctx, newSessionID)
	if revokedOld {
		s.evictSessionCache(ctx, sessionID)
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

// SessionView is one entry of GET /auth/sessions (Section 8.1). IP addresses
// are masked before they leave the server.
type SessionView struct {
	ID         string    `json:"id"`
	Client     string    `json:"client"`
	UserAgent  string    `json:"user_agent"`
	IPMasked   string    `json:"ip_masked"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	Current    bool      `json:"current"`
}

// ListSessions returns every active session belonging to the caller. Revoked
// and expired sessions are omitted; current flags the session behind the
// request's access token.
func (s *Service) ListSessions(ctx context.Context, userID, currentSessionID string) ([]SessionView, error) {
	id, ok := parseUserID(userID)
	if !ok {
		return nil, ErrInvalidAccessToken
	}
	current, _ := parseSessionID(currentSessionID)

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT id, client, user_agent, host(ip), created_at, last_used_at
		FROM sessions
		WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC, id DESC`, id)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	items := make([]SessionView, 0)
	for rows.Next() {
		var (
			sessionID  uuid.UUID
			view       SessionView
			userAgent  *string
			rawIP      *string
			createdAt  time.Time
			lastUsedAt time.Time
		)
		if err := rows.Scan(&sessionID, &view.Client, &userAgent, &rawIP, &createdAt, &lastUsedAt); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		view.ID = sessionID.String()
		view.CreatedAt = createdAt
		view.LastUsedAt = lastUsedAt
		view.Current = sessionID == current
		if userAgent != nil {
			view.UserAgent = *userAgent
		}
		if rawIP != nil {
			view.IPMasked = maskIP(*rawIP)
		}
		items = append(items, view)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sessions: %w", err)
	}
	return items, nil
}

// RevokeSession revokes a single session owned by the caller. Any other
// user's session (or an unknown/malformed id) is reported as not found so its
// existence cannot be probed (Section 9.3).
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	userUUID, ok := parseUserID(userID)
	if !ok {
		return ErrSessionNotFound
	}
	target, ok := parseSessionID(sessionID)
	if !ok {
		return ErrSessionNotFound
	}
	tag, err := s.DB.Pool.Exec(ctx, `
		UPDATE sessions SET revoked_at = now()
		WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, target, userUUID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrSessionNotFound
	}
	s.evictSessionCache(ctx, target)
	// Device teardown is handled by the devices package in P3.
	return nil
}

// VerifyUserPassword confirms the confirmation password used by account
// deletion. A missing identity still runs a dummy verify for timing parity.
func (s *Service) VerifyUserPassword(ctx context.Context, userID, password string) error {
	id, ok := parseUserID(userID)
	if !ok {
		return ErrInvalidCredentials
	}
	var hash string
	err := s.DB.Pool.QueryRow(ctx, `SELECT password_hash FROM user_credentials WHERE user_id = $1`, id).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		DummyVerifyPassword()
		return ErrInvalidCredentials
	}
	if err != nil {
		return fmt.Errorf("load credentials: %w", err)
	}
	if !VerifyPassword(hash, password) {
		return ErrInvalidCredentials
	}
	return nil
}

// RevokeAllUserSessions tears down every session for a user. It is used by
// account deletion so existing access tokens stop working immediately.
func (s *Service) RevokeAllUserSessions(ctx context.Context, userID string) error {
	id, ok := parseUserID(userID)
	if !ok {
		return ErrInvalidAccessToken
	}
	return s.revokeUserSessions(ctx, id, nil)
}

// maskIP removes host bits: /24 for IPv4 and /48 for IPv6. Returning a network
// prefix keeps session lists useful without exposing a full address.
func maskIP(raw string) string {
	raw = strings.TrimSpace(raw)
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		// inet columns may render with a host prefix (e.g. 192.0.2.1/32).
		prefix, prefixErr := netip.ParsePrefix(raw)
		if prefixErr != nil {
			return ""
		}
		addr = prefix.Addr()
	}
	bits := 48
	if addr.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(addr, bits).Masked().String()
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
