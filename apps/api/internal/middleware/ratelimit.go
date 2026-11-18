package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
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
// unavailable the request is allowed and the failure is logged so an outage of
// the cache does not take down the API; /readyz reports the degraded state.
type RateLimit struct {
	Counter Counter
	Limit   int
	Window  time.Duration
	Logger  *slog.Logger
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
		key := "ratelimit:ip:" + clientIP(r)
		count, ttl, err := rl.Counter.Increment(r.Context(), key, window)
		if err != nil {
			if rl.Logger != nil {
				rl.Logger.Warn("rate limiter unavailable, allowing request",
					"request_id", RequestIDFrom(r.Context()),
					"error", err,
				)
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
			retryAfter := int(math.Ceil(ttl.Seconds()))
			httpx.WriteError(w, httpx.RateLimitedError(retryAfter))
			return
		}

		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	if r.RemoteAddr == "" {
		return "unknown"
	}
	return r.RemoteAddr
}
