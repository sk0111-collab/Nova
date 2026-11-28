package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/security"
)

var (
	// ErrInvalidCredentials is returned for unknown, disabled, and bad-password
	// admins so login cannot be used to enumerate accounts.
	ErrInvalidCredentials = errors.New("invalid admin credentials")
	ErrInvalidAdminTicket = errors.New("invalid admin MFA ticket")
	ErrInvalidMFACode     = errors.New("invalid admin MFA code")
	ErrTOTPUnavailable    = errors.New("admin TOTP is not enrolled")
)

const adminTicketPrefix = "nova-admin:ticket:"

type ticketPurpose string

const (
	ticketPurposeLogin ticketPurpose = "login"
	ticketPurposeSetup ticketPurpose = "setup"
)

type ticketData struct {
	AdminID   string        `json:"admin_id"`
	Purpose   ticketPurpose `json:"purpose"`
	Attempts  int           `json:"attempts"`
	IP        string        `json:"ip"`
	UserAgent string        `json:"user_agent"`
}

// LoginResult is the union of the password step and the two MFA outcomes. The
// handler emits only the fields relevant to the returned branch.
type LoginResult struct {
	MFATicket   string
	SetupTicket string
	Setup       *auth.TOTPSetup
	AccessToken string
	Role        string
}

// Service owns admin credential state and ticket storage. Identity and
// RedisClient are optional for credential-only tests; the API wires them so
// user operations can revoke sessions and device sockets.
type Service struct {
	DB          *db.DB
	Redis       redis.UniversalClient
	Config      *config.Config
	Identity    *auth.Service
	RedisClient *redis.Client
	Security    *security.Service

	// FailedLoginHook observes rejected admin password attempts.
	FailedLoginHook func(context.Context, string, string)
}

// NewService constructs the admin credential service.
func NewService(database *db.DB, cache redis.UniversalClient, cfg *config.Config) *Service {
	return &Service{DB: database, Redis: cache, Config: cfg}
}

// SetUserOperations injects the user identity service and Redis client needed
// by suspension and session revocation.
func (s *Service) SetUserOperations(identity *auth.Service, client *redis.Client) {
	s.Identity = identity
	s.RedisClient = client
}

// SetSecurity wires durable security telemetry and the failed-login hook.
func (s *Service) SetSecurity(service *security.Service) {
	s.Security = service
	s.FailedLoginHook = func(ctx context.Context, ip, identifier string) {
		service.RecordFailedLogin(ctx, "admin", ip, identifier)
	}
}

// failedLogin records the attempt before returning the uniform admin error.
func (s *Service) failedLogin(ctx context.Context, email, ip string) error {
	if s.FailedLoginHook != nil {
		s.FailedLoginHook(ctx, ip, "admin:"+email)
	}
	return ErrInvalidCredentials
}

// Login checks the password and returns either a normal MFA ticket or the
// one-time TOTP enrollment material for a newly seeded admin.
func (s *Service) Login(ctx context.Context, email, password, ip, userAgent string) (*LoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var (
		id        uuid.UUID
		hash      string
		role      string
		status    string
		enabled   bool
		encrypted []byte
	)
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT id, password_hash, role, status, totp_enabled, totp_secret_enc
		FROM admin_users WHERE email = $1`, email).
		Scan(&id, &hash, &role, &status, &enabled, &encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = auth.DummyVerifyPassword()
		return nil, s.failedLogin(ctx, email, ip)
	}
	if err != nil {
		return nil, fmt.Errorf("load admin credentials: %w", err)
	}
	if !auth.VerifyPassword(hash, password) || status != "active" {
		return nil, s.failedLogin(ctx, email, ip)
	}

	if enabled {
		ticket, err := s.issueTicket(ctx, ticketPurposeLogin, id.String(), ip, userAgent)
		if err != nil {
			return nil, err
		}
		return &LoginResult{MFATicket: ticket}, nil
	}

	setup, err := s.setupTOTP(ctx, id, email)
	if err != nil {
		return nil, err
	}
	ticket, err := s.issueTicket(ctx, ticketPurposeSetup, id.String(), ip, userAgent)
	if err != nil {
		return nil, err
	}
	return &LoginResult{SetupTicket: ticket, Setup: setup}, nil
}

// ConfirmTOTP completes first-login enrollment and issues the first token.
func (s *Service) ConfirmTOTP(ctx context.Context, ticket, code string) (*LoginResult, error) {
	data, key, err := s.consumeTicket(ctx, ticket, ticketPurposeSetup)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(data.AdminID)
	if err != nil {
		return nil, ErrInvalidAdminTicket
	}
	var encrypted []byte
	err = s.DB.Pool.QueryRow(ctx, `
		SELECT totp_secret_enc FROM admin_users
		WHERE id = $1 AND status = 'active' AND totp_enabled = false`, id).
		Scan(&encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidAdminTicket
	}
	if err != nil {
		return nil, fmt.Errorf("load admin TOTP secret: %w", err)
	}
	secret, err := auth.DecryptSecret(s.Config.DataKey, encrypted)
	if err != nil {
		return nil, err
	}
	if !validTOTP(code, string(secret)) {
		if err := s.restoreTicket(ctx, key, data); err != nil {
			return nil, err
		}
		return nil, ErrInvalidMFACode
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE admin_users SET totp_enabled = true WHERE id = $1`, id); err != nil {
		return nil, fmt.Errorf("enable admin TOTP: %w", err)
	}
	return s.issueToken(ctx, data.AdminID)
}

// VerifyMFA consumes a login ticket and issues a 10-minute admin token. There
// is deliberately no refresh endpoint (Section 8.11).
func (s *Service) VerifyMFA(ctx context.Context, ticket, code string) (*LoginResult, error) {
	data, key, err := s.consumeTicket(ctx, ticket, ticketPurposeLogin)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(data.AdminID)
	if err != nil {
		return nil, ErrInvalidAdminTicket
	}
	var encrypted []byte
	err = s.DB.Pool.QueryRow(ctx, `
		SELECT totp_secret_enc FROM admin_users
		WHERE id = $1 AND status = 'active' AND totp_enabled = true`, id).
		Scan(&encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidAdminTicket
	}
	if err != nil {
		return nil, fmt.Errorf("load admin TOTP secret: %w", err)
	}
	secret, err := auth.DecryptSecret(s.Config.DataKey, encrypted)
	if err != nil {
		return nil, err
	}
	if !validTOTP(code, string(secret)) {
		if err := s.restoreTicket(ctx, key, data); err != nil {
			return nil, err
		}
		return nil, ErrInvalidMFACode
	}
	return s.issueToken(ctx, data.AdminID)
}

// validTOTP follows Section 9.2: six digits, 30-second period, SHA1, ±1 step.
func validTOTP(code, secret string) bool {
	ok, err := totp.ValidateCustom(code, secret, time.Now(), totp.ValidateOpts{
		Period: 30, Skew: 1, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	return err == nil && ok
}

func (s *Service) setupTOTP(ctx context.Context, id uuid.UUID, email string) (*auth.TOTPSetup, error) {
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer: "Nova Admin", AccountName: email, Period: 30,
		SecretSize: 20, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	if err != nil {
		return nil, fmt.Errorf("generate admin TOTP secret: %w", err)
	}
	encrypted, err := auth.EncryptSecret(s.Config.DataKey, []byte(key.Secret()))
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE admin_users
		SET totp_secret_enc = $1, totp_enabled = false
		WHERE id = $2`, encrypted, id); err != nil {
		return nil, fmt.Errorf("store admin TOTP secret: %w", err)
	}
	return &auth.TOTPSetup{OTPAuthURI: key.URL(), Secret: key.Secret()}, nil
}

func (s *Service) issueToken(ctx context.Context, adminID string) (*LoginResult, error) {
	var role string
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT role FROM admin_users WHERE id = $1 AND status = 'active'`, adminID).
		Scan(&role); err != nil {
		return nil, fmt.Errorf("load admin role: %w", err)
	}
	token, err := IssueAccessToken(s.Config.AdminJWTSecret, adminID, role, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return &LoginResult{AccessToken: token, Role: role}, nil
}

func (s *Service) issueTicket(ctx context.Context, purpose ticketPurpose, adminID, ip, userAgent string) (string, error) {
	if s.Redis == nil {
		return "", ErrInvalidAdminTicket
	}
	ticket, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	data := ticketData{AdminID: adminID, Purpose: purpose, IP: ip, UserAgent: userAgent}
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("encode admin MFA ticket: %w", err)
	}
	key := ticketKey(ticket.Hash)
	if err := s.Redis.Set(ctx, key, string(encoded), mfaTicketTTL).Err(); err != nil {
		return "", fmt.Errorf("store admin MFA ticket: %w", err)
	}
	return ticket.Value, nil
}

func (s *Service) consumeTicket(ctx context.Context, raw string, purpose ticketPurpose) (*ticketData, string, error) {
	if s.Redis == nil || strings.TrimSpace(raw) == "" {
		return nil, "", ErrInvalidAdminTicket
	}
	key := ticketKey(auth.TokenHash(raw))
	encoded, err := s.Redis.GetDel(ctx, key).Result()
	if err != nil {
		return nil, "", ErrInvalidAdminTicket
	}
	var data ticketData
	if err := json.Unmarshal([]byte(encoded), &data); err != nil || data.Purpose != purpose || data.Attempts >= maxMFAAttempts {
		return nil, "", ErrInvalidAdminTicket
	}
	return &data, key, nil
}

func (s *Service) restoreTicket(ctx context.Context, key string, data *ticketData) error {
	if s.Redis == nil {
		return ErrInvalidAdminTicket
	}
	data.Attempts++
	if data.Attempts >= maxMFAAttempts {
		return ErrInvalidAdminTicket
	}
	ttl, err := s.Redis.TTL(ctx, key).Result()
	if err != nil || ttl <= 0 {
		ttl = mfaTicketTTL
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode admin MFA ticket: %w", err)
	}
	if err := s.Redis.Set(ctx, key, string(encoded), ttl).Err(); err != nil {
		return fmt.Errorf("restore admin MFA ticket: %w", err)
	}
	return ErrInvalidMFACode
}

func ticketKey(hash []byte) string {
	return adminTicketPrefix + base64.RawURLEncoding.EncodeToString(hash)
}
