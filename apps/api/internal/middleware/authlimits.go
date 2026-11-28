package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// Section 9.4 limits are scoped per endpoint. Identity values are hashed and
// combined with the client IP so one user cannot fill another's bucket.
const authLimitMaxBodyBytes = 1 << 20

type authLimitRule struct {
	paths    []string
	limit    int
	window   time.Duration
	scope    string
	identity string // JSON body field used for the key, when present
}

var authLimitRules = []authLimitRule{
	{paths: []string{"/v1/auth/login"}, limit: 5, window: time.Minute, scope: "login-identity", identity: "identifier"},
	{paths: []string{"/v1/auth/login"}, limit: 20, window: time.Minute, scope: "login-ip"},
	{paths: []string{"/v1/auth/register"}, limit: 3, window: time.Hour, scope: "register-ip"},
	{paths: []string{"/v1/auth/password/forgot", "/v1/auth/resend-verification"}, limit: 3, window: time.Hour, scope: "email", identity: "email"},
	{paths: []string{"/v1/auth/password/forgot", "/v1/auth/resend-verification"}, limit: 10, window: time.Hour, scope: "forgot-ip"},
}

// anonymousAuthPaths receive the default anonymous limit when no specific
// rule applies. Authenticated /v1/auth routes are limited per user by the
// router after the access token has been verified.
var anonymousAuthPaths = map[string]struct{}{
	"/v1/auth/register":              {},
	"/v1/auth/verify-email":          {},
	"/v1/auth/resend-verification":   {},
	"/v1/auth/login":                 {},
	"/v1/auth/refresh":               {},
	"/v1/auth/password/forgot":       {},
	"/v1/auth/password/reset":        {},
	"/v1/auth/mfa/verify":            {},
	"/v1/auth/passkeys/login/begin":  {},
	"/v1/auth/passkeys/login/finish": {},
}

// AuthLimits enforces the per-endpoint Section 9.4 limits on /v1/auth. It is
// intentionally fail-closed: if the counter store is unavailable, auth calls
// are rejected rather than served without protection.
type AuthLimits struct {
	Counter        Counter
	Logger         *slog.Logger
	TrustedProxies []netip.Prefix
	HitHook        HitHook
}

// Handler wraps an auth router with the applicable limits.
func (a AuthLimits) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, anonymous := anonymousAuthPaths[r.URL.Path]; !anonymous {
			next.ServeHTTP(w, r)
			return
		}
		if a.Counter == nil {
			writeAuthLimitError(w, 60)
			return
		}

		ip := clientIP(r, a.TrustedProxies)
		matched := false
		for _, rule := range authLimitRules {
			if !rule.matches(r.URL.Path) {
				continue
			}
			matched = true
			key := "ratelimit:auth:" + rule.scope + ":" + ip
			if rule.identity != "" {
				if value := jsonStringField(r, rule.identity); value != "" {
					key += ":" + hashedIdentity(value)
				}
			}
			if !a.allow(w, r, key, rule.limit, rule.window) {
				return
			}
		}
		if !matched && !a.allow(w, r, "ratelimit:auth:anon:"+ip, 120, time.Minute) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (rule authLimitRule) matches(path string) bool {
	for _, candidate := range rule.paths {
		if path == candidate {
			return true
		}
	}
	return false
}

func (a AuthLimits) allow(w http.ResponseWriter, r *http.Request, key string, limit int, window time.Duration) bool {
	count, ttl, err := a.Counter.Increment(r.Context(), key, window)
	if err != nil {
		if a.Logger != nil {
			a.Logger.Warn("auth rate limiter unavailable",
				"request_id", RequestIDFrom(r.Context()),
				"error", err,
			)
		}
		writeAuthLimitError(w, 60)
		return false
	}
	if int(count) > limit {
		if a.HitHook != nil {
			a.HitHook(r.Context(), key, r.URL.Path, count)
		}
		retryAfter := int(math.Ceil(ttl.Seconds()))
		writeAuthLimitError(w, retryAfter)
		return false
	}
	remaining := limit - int(count)
	if remaining < 0 {
		remaining = 0
	}
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	return true
}

func writeAuthLimitError(w http.ResponseWriter, retryAfter int) {
	if retryAfter < 1 {
		retryAfter = 1
	}
	httpx.WriteError(w, httpx.RateLimitedError(retryAfter))
}

// jsonStringField reads one string field for a limiter key and restores the
// body so the downstream handler still sees the original request.
func jsonStringField(r *http.Request, field string) string {
	if r.Body == nil {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, authLimitMaxBodyBytes+1))
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if err != nil || int64(len(raw)) > authLimitMaxBodyBytes {
		return ""
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	value, ok := payload[field]
	if !ok {
		return ""
	}
	var text string
	if err := json.Unmarshal(value, &text); err != nil {
		return ""
	}
	return text
}

func hashedIdentity(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	digest := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(digest[:8])
}
