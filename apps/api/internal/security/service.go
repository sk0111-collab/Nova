// Package security records the durable and counter-based security telemetry
// exposed to administrators by Section 8.11. It never stores passwords, TOTP
// secrets, tokens, private message content, or raw login identifiers.
package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/middleware"
)

// Event kinds stored in the durable security_events table.
const (
	KindFailedLogin        = "failed_login"
	KindRateLimitHit       = "rate_limit_hit"
	KindDeviceRegistration = "device_registration"
	CounterWindow          = time.Hour

	CounterKeyFailedLogin        = "security:1h:failed_login"
	CounterKeyRateLimitHit       = "security:1h:rate_limit_hit"
	CounterKeyDeviceRegistration = "security:1h:device_registration"

	counterFailedLogin      = CounterKeyFailedLogin
	counterRateLimitHit     = CounterKeyRateLimitHit
	counterDeviceRegistered = CounterKeyDeviceRegistration
)

// ValidKind reports whether a query filter names a stored event kind.
func ValidKind(kind string) bool {
	switch kind {
	case KindFailedLogin, KindRateLimitHit, KindDeviceRegistration:
		return true
	default:
		return false
	}
}

// Service persists durable events and maintains fixed one-hour Redis counters.
type Service struct {
	DB     *db.DB
	Redis  redis.UniversalClient
	Logger *slog.Logger
}

// NewService constructs the security telemetry service.
func NewService(database *db.DB, cache redis.UniversalClient, logger *slog.Logger) *Service {
	return &Service{DB: database, Redis: cache, Logger: logger}
}

// Event is the exact wire shape of one durable security event. Raw identifiers,
// tokens, and secrets are never included.
type Event struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	IP        *string         `json:"ip"`
	UserID    *string         `json:"user_id"`
	Scope     string          `json:"scope"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt time.Time       `json:"created_at"`
}

// Counters are current one-hour Redis window counts. The per-IP and per-user
// fields use the endpoint's corresponding query filter, falling back to the
// global window when the filter is absent.
type Counters struct {
	FailedLogins1H        int64 `json:"failed_logins_1h"`
	FailedLoginsIP1H      int64 `json:"failed_logins_ip_1h"`
	RateLimitHits1H       int64 `json:"rate_limit_hits_1h"`
	DeviceRegistrations1H int64 `json:"device_registrations_1h"`
}

// ListResult is the exact GET /admin/security/events response shape.
type ListResult struct {
	Items      []Event  `json:"items"`
	NextCursor *string  `json:"next_cursor"`
	Counters   Counters `json:"counters"`
}

// Filter narrows the durable event query. All fields are optional.
type Filter struct {
	Kind   string
	IP     string
	UserID string
	Scope  string
	Page   httpx.PageParams
}

// RecordFailedLogin records one rejected password attempt. plane is "user" or
// "admin"; identifier is hashed before it leaves this function.
func (s *Service) RecordFailedLogin(ctx context.Context, plane, ip, identifier string) {
	if s == nil || s.DB == nil {
		return
	}
	normalized := strings.ToLower(strings.TrimSpace(identifier))
	identifierHash := hashValue(normalized)
	detail, err := json.Marshal(map[string]string{"plane": plane})
	if err != nil {
		s.warn(ctx, "encode failed-login detail", err)
		return
	}
	ipValue := parseIP(ip)
	identityKey := shortHash(ip + "|" + hex.EncodeToString(identifierHash))
	s.insert(ctx, KindFailedLogin, ipValue, nil, identifierHash, plane, detail)
	s.increment(ctx, counterFailedLogin)
	s.increment(ctx, counterFailedLogin+":ip:"+ip)
	s.increment(ctx, counterFailedLogin+":identity:"+identityKey)
}

// RecordRateLimitHit records one request rejected by a fixed-window limiter.
// key is the non-secret limiter bucket key; its hash is stored instead.
func (s *Service) RecordRateLimitHit(ctx context.Context, key, path string, _ int64) {
	if s == nil || s.DB == nil {
		return
	}
	scope := rateLimitScope(key)
	detail, err := json.Marshal(map[string]string{
		"scope": scope, "key_hash": shortHash(key), "path": path,
	})
	if err != nil {
		s.warn(ctx, "encode rate-limit detail", err)
		return
	}
	s.insert(ctx, KindRateLimitHit, parseIP(ipFromKey(key)), nil, nil, scope, detail)
	s.increment(ctx, counterRateLimitHit)
	s.increment(ctx, counterRateLimitHit+":"+shortHash(key))
}

// RecordDeviceRegistration records one successful new-device registration for
// spike detection. The device ID is deliberately omitted.
func (s *Service) RecordDeviceRegistration(ctx context.Context, userID string) {
	if s == nil || s.DB == nil {
		return
	}
	detail, err := json.Marshal(map[string]string{"scope": "user"})
	if err != nil {
		s.warn(ctx, "encode device-registration detail", err)
		return
	}
	var user *uuid.UUID
	if parsed, err := uuid.Parse(userID); err == nil {
		user = &parsed
	}
	s.insert(ctx, KindDeviceRegistration, netip.Prefix{}, user, nil, "user", detail)
	s.increment(ctx, counterDeviceRegistered)
	if user != nil {
		s.increment(ctx, counterDeviceRegistered+":user:"+user.String())
	}
}

// List returns a cursor-paginated durable event page plus live Redis counters.
func (s *Service) List(ctx context.Context, filter Filter) (ListResult, error) {
	result := ListResult{Items: make([]Event, 0, filter.Page.Limit+1)}
	var kind, ipFilter, userFilter, scopeFilter any
	if filter.Kind != "" {
		kind = filter.Kind
	}
	if filter.IP != "" {
		if parsed, err := netip.ParseAddr(filter.IP); err == nil {
			ipFilter = parsed
		}
	}
	if filter.UserID != "" {
		if parsed, err := uuid.Parse(filter.UserID); err == nil {
			userFilter = parsed
		}
	}
	if filter.Scope != "" {
		scopeFilter = filter.Scope
	}
	var cursorTime, cursorID any
	if filter.Page.Cursor != nil {
		id, err := parseEventCursorID(filter.Page.Cursor.ID)
		if err != nil {
			return result, httpx.ValidationError("cursor is invalid", nil)
		}
		cursorTime, cursorID = filter.Page.Cursor.Time, id
	}

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT id, kind, ip, user_id, scope, detail, created_at
		FROM security_events
		WHERE ($1::text IS NULL OR kind = $1)
		  AND ($2::inet IS NULL OR ip = $2)
		  AND ($3::uuid IS NULL OR user_id = $3)
		  AND ($4::text IS NULL OR scope = $4)
		  AND ($5::timestamptz IS NULL OR $6::bigint IS NULL OR (created_at, id) < ($5::timestamptz, $6::bigint))
		ORDER BY created_at DESC, id DESC
		LIMIT $7`, kind, ipFilter, userFilter, scopeFilter, cursorTime, cursorID, filter.Page.Limit+1)
	if err != nil {
		return result, fmt.Errorf("list security events: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var event Event
		var ip netip.Prefix
		var user *uuid.UUID
		var detail []byte
		if err := rows.Scan(&event.ID, &event.Kind, &ip, &user, &event.Scope, &detail, &event.CreatedAt); err != nil {
			return result, fmt.Errorf("scan security event: %w", err)
		}
		if ip.IsValid() {
			value := ip.Addr().String()
			event.IP = &value
		}
		if user != nil {
			value := user.String()
			event.UserID = &value
		}
		event.Detail = json.RawMessage(detail)
		result.Items = append(result.Items, event)
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("iterate security events: %w", err)
	}
	if len(result.Items) > filter.Page.Limit {
		last := result.Items[filter.Page.Limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, fmt.Sprintf("%d", last.ID))
		result.NextCursor = &encoded
		result.Items = result.Items[:filter.Page.Limit]
	}

	result.Counters = s.Counters(ctx, filter.IP, filter.UserID)
	return result, nil
}

// Counters reads the live one-hour Redis windows.
func (s *Service) Counters(ctx context.Context, ip, userID string) Counters {
	var counters Counters
	counters.FailedLogins1H = s.count(ctx, counterFailedLogin)
	counters.RateLimitHits1H = s.count(ctx, counterRateLimitHit)
	counters.DeviceRegistrations1H = s.count(ctx, counterDeviceRegistered)
	if parsed, err := netip.ParseAddr(ip); err == nil {
		counters.FailedLoginsIP1H = s.count(ctx, counterFailedLogin+":ip:"+parsed.String())
	} else {
		counters.FailedLoginsIP1H = counters.FailedLogins1H
	}
	if parsed, err := uuid.Parse(userID); err == nil {
		counters.DeviceRegistrations1H = s.count(ctx, counterDeviceRegistered+":user:"+parsed.String())
	}
	return counters
}

func (s *Service) insert(ctx context.Context, kind string, ip netip.Prefix, userID *uuid.UUID, identifierHash []byte, scope string, detail []byte) {
	if _, err := s.DB.Pool.Exec(ctx, `
		INSERT INTO security_events (kind, ip, user_id, identifier_hash, scope, detail)
		VALUES ($1, $2, $3, $4, $5, $6)`, kind, nullPrefix(ip), userID, identifierHash, scope, detail); err != nil {
		s.warn(ctx, "persist security event", err)
	}
}

func (s *Service) increment(ctx context.Context, key string) {
	if s.Redis == nil {
		return
	}
	if _, _, err := (middleware.RedisCounter{Client: s.Redis}).Increment(ctx, key, CounterWindow); err != nil {
		s.warn(ctx, "increment security counter", err)
	}
}

func (s *Service) count(ctx context.Context, key string) int64 {
	if s.Redis == nil {
		return 0
	}
	value, err := s.Redis.Get(ctx, key).Int64()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			s.warn(ctx, "read security counter", err)
		}
		return 0
	}
	return value
}

func (s *Service) warn(ctx context.Context, message string, err error) {
	if s.Logger == nil {
		return
	}
	s.Logger.Warn(message, "request_id", middleware.RequestIDFrom(ctx), "error", err)
}

func nullPrefix(prefix netip.Prefix) any {
	if !prefix.IsValid() {
		return nil
	}
	return prefix
}

func parseIP(raw string) netip.Prefix {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Prefix{}
	}
	return netip.PrefixFrom(addr, addr.BitLen())
}

func hashValue(value string) []byte {
	digest := sha256.Sum256([]byte(value))
	return digest[:]
}

func shortHash(value string) string {
	digest := hashValue(value)
	return hex.EncodeToString(digest[:8])
}

func parseEventCursorID(raw string) (int64, error) {
	var id int64
	_, err := fmt.Sscanf(raw, "%d", &id)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid security event cursor")
	}
	return id, nil
}

func rateLimitScope(key string) string {
	switch {
	case strings.HasPrefix(key, "ratelimit:auth:"):
		return "auth"
	case strings.HasPrefix(key, "ratelimit:user:"):
		return "user"
	case strings.HasPrefix(key, "ratelimit:ip:"):
		return "ip"
	default:
		return "other"
	}
}

func ipFromKey(key string) string {
	parts := strings.Split(key, ":")
	if len(parts) >= 3 && (parts[1] == "ip" || parts[1] == "auth") {
		return parts[2]
	}
	return ""
}
