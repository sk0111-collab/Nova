package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/httpx"
)

const (
	webAuthnSessionTTL  = 5 * time.Minute
	webAuthnRegPrefix   = sessionCacheKey + "webauthn:reg:"
	webAuthnLoginPrefix = sessionCacheKey + "webauthn:login:"
)

var (
	// ErrPasskeyUnavailable means WebAuthn could not be configured from the
	// current environment.
	ErrPasskeyUnavailable = errors.New("passkeys are not configured")
	// ErrPasskeySession means the ceremony state is missing, expired, or already
	// consumed.
	ErrPasskeySession = errors.New("invalid passkey ceremony")
)

func newWebAuthn(cfg *config.Config) (*webauthn.WebAuthn, error) {
	if cfg == nil {
		return nil, ErrPasskeyUnavailable
	}
	return webauthn.New(&webauthn.Config{
		RPID:                  cfg.WebAuthnRPID,
		RPDisplayName:         cfg.WebAuthnRPName,
		RPOrigins:             []string{cfg.WebOrigin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		},
	})
}

// webAuthnUser adapts an account to the go-webauthn User interface.
type webAuthnUser struct {
	id          uuid.UUID
	name        string
	displayName string
	credentials []webauthn.Credential
}

func (u webAuthnUser) WebAuthnID() []byte                         { id := u.id; return id[:] }
func (u webAuthnUser) WebAuthnName() string                       { return u.name }
func (u webAuthnUser) WebAuthnDisplayName() string                { return u.displayName }
func (u webAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// webAuthnSession is the ceremony state kept in Redis. The login variant is
// addressed by a one-time session_ref returned to the client.
type webAuthnSession struct {
	Session      webauthn.SessionData `json:"session"`
	UserID       string               `json:"user_id,omitempty"`
	Discoverable bool                 `json:"discoverable,omitempty"`
	Client       string               `json:"client,omitempty"`
	UserAgent    string               `json:"user_agent,omitempty"`
	IP           string               `json:"ip,omitempty"`
}

// loadWebAuthnUser loads the account and its stored passkeys.
func (s *Service) loadWebAuthnUser(ctx context.Context, userID uuid.UUID) (*webAuthnUser, error) {
	var user webAuthnUser
	var displayName string
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT u.username, p.display_name
		FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id
		WHERE u.id = $1 AND u.status = 'active'`, userID).Scan(&user.name, &displayName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("load passkey user: %w", err)
	}
	user.id = userID
	user.displayName = displayName
	if displayName != "" {
		user.name = displayName
	}

	rows, err := s.DB.Pool.Query(ctx, `SELECT credential FROM passkeys WHERE user_id = $1 ORDER BY created_at`, userID)
	if err != nil {
		return nil, fmt.Errorf("list passkeys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan passkey: %w", err)
		}
		var credential webauthn.Credential
		if err := json.Unmarshal(raw, &credential); err != nil {
			return nil, fmt.Errorf("decode stored passkey: %w", err)
		}
		user.credentials = append(user.credentials, credential)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate passkeys: %w", err)
	}
	return &user, nil
}

func (s *Service) requireWebAuthn() error {
	if s.webAuthnErr != nil {
		return fmt.Errorf("%w: %w", ErrPasskeyUnavailable, s.webAuthnErr)
	}
	if s.webAuthn == nil {
		return ErrPasskeyUnavailable
	}
	return nil
}

func (s *Service) storeWebAuthnSession(ctx context.Context, key string, state webAuthnSession) error {
	if s.Redis == nil {
		return ErrPasskeySession
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode passkey session: %w", err)
	}
	return s.Redis.Set(ctx, key, string(encoded), webAuthnSessionTTL).Err()
}

func (s *Service) takeWebAuthnSession(ctx context.Context, key string) (*webAuthnSession, error) {
	if s.Redis == nil {
		return nil, ErrPasskeySession
	}
	raw, err := s.Redis.GetDel(ctx, key).Result()
	if err != nil {
		return nil, ErrPasskeySession
	}
	var state webAuthnSession
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return nil, ErrPasskeySession
	}
	return &state, nil
}

// PasskeyRegisterBegin returns WebAuthn creation options for the signed-in user.
// Ceremony state is bound to the current access-token session.
func (s *Service) PasskeyRegisterBegin(ctx context.Context, userID, sessionID string) (any, error) {
	if err := s.requireWebAuthn(); err != nil {
		return nil, err
	}
	id, ok := parseSessionID(sessionID)
	if !ok {
		return nil, ErrInvalidAccessToken
	}
	userUUID, ok := parseUserID(userID)
	if !ok {
		return nil, ErrInvalidAccessToken
	}
	user, err := s.loadWebAuthnUser(ctx, userUUID)
	if err != nil {
		return nil, err
	}
	options, session, err := s.webAuthn.BeginRegistration(user)
	if err != nil {
		return nil, fmt.Errorf("begin passkey registration: %w", err)
	}
	state := webAuthnSession{Session: *session, UserID: userID}
	if err := s.storeWebAuthnSession(ctx, webAuthnRegPrefix+id.String(), state); err != nil {
		return nil, err
	}
	return options, nil
}

// PasskeyRegisterFinish verifies the attestation and stores the credential.
func (s *Service) PasskeyRegisterFinish(ctx context.Context, userID, sessionID, name string, body []byte) (uuid.UUID, error) {
	if err := s.requireWebAuthn(); err != nil {
		return uuid.Nil, err
	}
	id, ok := parseSessionID(sessionID)
	if !ok {
		return uuid.Nil, ErrInvalidAccessToken
	}
	userUUID, ok := parseUserID(userID)
	if !ok {
		return uuid.Nil, ErrInvalidAccessToken
	}
	state, err := s.takeWebAuthnSession(ctx, webAuthnRegPrefix+id.String())
	if err != nil {
		return uuid.Nil, err
	}
	sessionUserID, err := uuid.FromBytes(state.Session.UserID)
	if err != nil || sessionUserID != userUUID {
		return uuid.Nil, ErrPasskeySession
	}
	user, err := s.loadWebAuthnUser(ctx, userUUID)
	if err != nil {
		return uuid.Nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
	if err != nil {
		return uuid.Nil, ErrPasskeySession
	}
	credential, err := s.webAuthn.CreateCredential(user, state.Session, parsed)
	if err != nil {
		return uuid.Nil, ErrPasskeySession
	}
	encoded, err := json.Marshal(credential)
	if err != nil {
		return uuid.Nil, fmt.Errorf("encode passkey: %w", err)
	}
	if name == "" {
		name = "Passkey"
	}
	passkeyID := uuid.New()
	_, err = s.DB.Pool.Exec(ctx, `
		INSERT INTO passkeys (id, user_id, credential_id, credential, name, last_used_at)
		VALUES ($1, $2, $3, $4, $5, now())`,
		passkeyID, userUUID, credential.ID, string(encoded), name)
	if err != nil {
		return uuid.Nil, fmt.Errorf("store passkey: %w", err)
	}
	return passkeyID, nil
}

// PasskeyLoginBegin returns WebAuthn request options. An identifier limits the
// allowed credentials; without one a discoverable passkey login is used.
func (s *Service) PasskeyLoginBegin(ctx context.Context, identifier, client, userAgent, ip string) (any, string, error) {
	if err := s.requireWebAuthn(); err != nil {
		return nil, "", err
	}
	var (
		options any
		session *webauthn.SessionData
		state   webAuthnSession
	)
	if identifier == "" {
		assertion, sess, err := s.webAuthn.BeginDiscoverableLogin()
		if err != nil {
			return nil, "", fmt.Errorf("begin passkey login: %w", err)
		}
		options, session, state.Discoverable = assertion, sess, true
	} else {
		user, err := s.webAuthnUserByIdentifier(ctx, identifier)
		if err != nil {
			return nil, "", err
		}
		assertion, sess, err := s.webAuthn.BeginLogin(user)
		if err != nil {
			return nil, "", fmt.Errorf("begin passkey login: %w", err)
		}
		options, session, state.UserID = assertion, sess, user.id.String()
	}
	state.Session = *session
	state.Client, state.UserAgent, state.IP = client, userAgent, ip

	ref, err := NewToken()
	if err != nil {
		return nil, "", err
	}
	if err := s.storeWebAuthnSession(ctx, webAuthnLoginPrefix+ref.Value, state); err != nil {
		return nil, "", err
	}
	return options, ref.Value, nil
}

// PasskeyLoginFinish validates an assertion and issues a token pair.
func (s *Service) PasskeyLoginFinish(ctx context.Context, ref string, assertion []byte, client, userAgent, ip string) (*LoginResult, error) {
	if err := s.requireWebAuthn(); err != nil {
		return nil, err
	}
	state, err := s.takeWebAuthnSession(ctx, webAuthnLoginPrefix+ref)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(assertion)
	if err != nil {
		return nil, ErrPasskeySession
	}

	var user *webAuthnUser
	var credential *webauthn.Credential
	if state.Discoverable {
		handler := func(_, userHandle []byte) (webauthn.User, error) {
			id, parseErr := uuid.FromBytes(userHandle)
			if parseErr != nil {
				return nil, ErrPasskeySession
			}
			loaded, loadErr := s.loadWebAuthnUser(ctx, id)
			if loadErr != nil {
				return nil, loadErr
			}
			user = loaded
			return loaded, nil
		}
		loginUser, validatedCredential, validateErr := s.webAuthn.ValidatePasskeyLogin(handler, state.Session, parsed)
		credential, err = validatedCredential, validateErr
		if err == nil && loginUser != nil {
			if typedUser, ok := loginUser.(*webAuthnUser); ok {
				user = typedUser
			}
		}
	} else {
		id, ok := parseUserID(state.UserID)
		if !ok {
			return nil, ErrPasskeySession
		}
		user, err = s.loadWebAuthnUser(ctx, id)
		if err != nil {
			return nil, err
		}
		credential, err = s.webAuthn.ValidateLogin(user, state.Session, parsed)
	}
	if err != nil {
		return nil, ErrPasskeySession
	}
	if credential == nil {
		return nil, ErrPasskeySession
	}
	if user == nil {
		if id, ok := parseUserID(state.UserID); ok {
			user, err = s.loadWebAuthnUser(ctx, id)
			if err != nil {
				return nil, err
			}
		}
	}
	if user == nil {
		return nil, ErrPasskeySession
	}

	encoded, err := json.Marshal(credential)
	if err != nil {
		return nil, fmt.Errorf("encode passkey: %w", err)
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE passkeys
		SET credential = $1, last_used_at = now()
		WHERE user_id = $2 AND credential_id = $3`,
		string(encoded), user.id, credential.ID); err != nil {
		return nil, fmt.Errorf("update passkey: %w", err)
	}

	pair, err := s.createSession(ctx, user.id, uuid.New(), client, userAgent, ip)
	if err != nil {
		return nil, err
	}
	summary, err := s.loadUser(ctx, user.id)
	if err != nil {
		return nil, err
	}
	pair.User = summary
	return &LoginResult{Tokens: &pair}, nil
}

func (s *Service) webAuthnUserByIdentifier(ctx context.Context, identifier string) (*webAuthnUser, error) {
	var userID uuid.UUID
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT id FROM users
		WHERE (email = $1 OR username = $1) AND status = 'active'`,
		normalizeEmail(identifier)).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("look up passkey identity: %w", err)
	}
	return s.loadWebAuthnUser(ctx, userID)
}

// readCeremonyBody reads a bounded WebAuthn response body.
func readCeremonyBody(r io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, httpx.DefaultMaxBodyBytes+1))
}
