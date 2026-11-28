package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// Fixed-window limiter: one Redis counter per client IP per window.
const rateLimitScript = `
local current = redis.call('INCR', KEYS[1])
if current == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return {current, redis.call('PTTL', KEYS[1])}
`

var rateLimitLua = redis.NewScript(rateLimitScript)

// Counter is the store behind the fixed-window limiter. RedisCounter is the
// production implementation; tests can substitute a fake.
type Counter interface {
	Increment(ctx context.Context, key string, window time.Duration) (int64, time.Duration, error)
}

// HitHook observes a request rejected by any fixed-window limiter. It receives
// the limiter key, request path, and the counter value that exceeded the limit.
// Keys never contain passwords, tokens, or message content.
type HitHook func(context.Context, string, string, int64)

// RedisCounter implements Counter with Redis.
type RedisCounter struct {
	Client redis.UniversalClient
}

// Increment atomically increments key and returns the new count and remaining
// time-to-live.
func (c RedisCounter) Increment(ctx context.Context, key string, window time.Duration) (int64, time.Duration, error) {
	values, err := rateLimitLua.Run(ctx, c.Client, []string{key}, window.Milliseconds()).Slice()
	if err != nil {
		return 0, 0, err
	}
	if len(values) != 2 {
		return 0, 0, fmt.Errorf("unexpected rate-limit script result length %d", len(values))
	}
	count, ok := values[0].(int64)
	if !ok {
		return 0, 0, fmt.Errorf("unexpected rate-limit count type %T", values[0])
	}
	ttlMillis, ok := values[1].(int64)
	if !ok {
		return 0, 0, fmt.Errorf("unexpected rate-limit ttl type %T", values[1])
	}
	return count, time.Duration(ttlMillis) * time.Millisecond, nil
}

// RateLimit applies a per-IP fixed-window limit. When the counter store is
// unavailable the default is to allow the request and log the failure so a
// cache outage does not take down the API; set FailClosed for sensitive routes
// such as /auth/*, which must reject requests when the limiter is unavailable.
type RateLimit struct {
	Counter        Counter
	Limit          int
	Window         time.Duration
	Logger         *slog.Logger
	FailClosed     bool
	TrustedProxies []netip.Prefix
	HitHook        HitHook
	// KeyFunc overrides the default per-IP key. Returning an empty key skips
	// limiting, which is useful when an identity is only available after
	// another middleware has run.
	KeyFunc func(*http.Request) string
}

// Handler enforces the limit.
func (rl RateLimit) Handler(next http.Handler) http.Handler {
	limit := rl.Limit
	if limit <= 0 {
		limit = 300
	}
	window := rl.Window
	if window <= 0 {
		window = time.Minute
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Liveness and readiness probes must never consume rate-limit budget.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}

		key := "ratelimit:ip:" + clientIP(r, rl.TrustedProxies)
		if rl.KeyFunc != nil {
			scoped := rl.KeyFunc(r)
			if scoped == "" {
				next.ServeHTTP(w, r)
				return
			}
			key = scoped
		}
		count, ttl, err := rl.Counter.Increment(r.Context(), key, window)
		if err != nil {
			if rl.Logger != nil {
				rl.Logger.Warn("rate limiter unavailable",
					"request_id", RequestIDFrom(r.Context()),
					"fail_closed", rl.FailClosed,
					"error", err,
				)
			}
			if rl.FailClosed {
				httpx.WriteError(w, httpx.RateLimitedError(60))
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		remaining := limit - int(count)
		if remaining < 0 {
			remaining = 0
		}
		w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%d", limit))
		w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%d", remaining))

		if int(count) > limit {
			if rl.HitHook != nil {
				rl.HitHook(r.Context(), key, r.URL.Path, count)
			}
			retryAfter := int(math.Ceil(ttl.Seconds()))
			httpx.WriteError(w, httpx.RateLimitedError(retryAfter))
			return
		}

		next.ServeHTTP(w, r)
	})
}

// clientIP returns the address used as the limiter key. Forwarding headers are
// trusted only when the immediate peer is inside one of trustedProxies.
func clientIP(r *http.Request, trustedProxies []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, peerErr := netip.ParseAddr(host)
	if len(trustedProxies) > 0 && peerErr == nil {
		for _, prefix := range trustedProxies {
			if !prefix.Contains(peer) {
				continue
			}
			if forwarded := firstForwardedAddress(r.Header.Get("X-Forwarded-For")); forwarded != "" {
				return forwarded
			}
			if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
				if addr, err := netip.ParseAddr(real); err == nil {
					return addr.String()
				}
			}
			break
		}
	}
	if host == "" {
		return "unknown"
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.String()
	}
	return host
}

func firstForwardedAddress(header string) string {
	if header == "" {
		return ""
	}
	first := strings.TrimSpace(strings.Split(header, ",")[0])
	addr, err := netip.ParseAddr(first)
	if err != nil {
		return ""
	}
	return addr.String()
}
