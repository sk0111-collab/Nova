package main

import (
	"context"
	"log/slog"
	"net/http"
	pathpkg "path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/middleware"
	"github.com/nova/nova/apps/api/internal/observability"
)

// healthChecker is implemented by the Postgres pool and the Redis client.
type healthChecker interface {
	Ping(ctx context.Context) error
}

// redisPinger adapts go-redis to healthChecker.
type redisPinger struct {
	client *redis.Client
}

func (p redisPinger) Ping(ctx context.Context) error {
	return p.client.Ping(ctx).Err()
}

// authUserLimitKey returns a per-user limiter key for a valid bearer token, or
// an empty key when the request has none (those are handled by AuthLimits).
func authUserLimitKey(secret []byte) func(*http.Request) string {
	return func(r *http.Request) string {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(raw) == "" {
			return ""
		}
		claims, err := auth.ParseAccessToken(secret, strings.TrimSpace(raw))
		if err != nil || claims.Subject == "" {
			return ""
		}
		return "ratelimit:user:" + claims.Subject
	}
}

// userLimit applies a per-user fixed-window limit. When path is non-empty the
// limit only applies to POSTs matching it, either exactly or as a chi-style
// wildcard pattern using stdlib path.Match semantics (for example
// /v1/posts/*/comments). Exact matches keep working as before.
func userLimitWithHook(counter middleware.Counter, logger *slog.Logger, secret []byte, limit int, window time.Duration, path string, hitHook middleware.HitHook) func(http.Handler) http.Handler {
	return middleware.RateLimit{
		Counter:    counter,
		Limit:      limit,
		Window:     window,
		Logger:     logger,
		FailClosed: true,
		HitHook:    hitHook,
		KeyFunc: func(r *http.Request) string {
			if path != "" && (r.Method != http.MethodPost || !routeMatches(path, r.URL.Path)) {
				return ""
			}
			key := authUserLimitKey(secret)(r)
			if key == "" || path == "" {
				return key
			}
			// Endpoint-specific limits need their own counter. Sharing the
			// default per-user key lets every default-limit hit consume the
			// stricter endpoint bucket (e.g. POST /devices 5/hour).
			return key + ":" + path
		},
	}.Handler
}

// userLimit is the no-telemetry form used by unit tests.
func userLimit(counter middleware.Counter, logger *slog.Logger, secret []byte, limit int, window time.Duration, path string) func(http.Handler) http.Handler {
	return userLimitWithHook(counter, logger, secret, limit, window, path, nil)
}

// routeMatches supports both exact paths and chi-style '*' wildcards. A
// wildcard never crosses a '/' boundary, matching path.Match.
func routeMatches(pattern, actual string) bool {
	if pattern == actual {
		return true
	}
	matched, err := pathpkg.Match(pattern, actual)
	return err == nil && matched
}

// routerHooks carries security telemetry observers into every limiter.
type routerHooks struct {
	RateLimitHit middleware.HitHook
	Metrics      *observability.Metrics
}

// newRouter builds the HTTP handler without security telemetry. Tests use this
// form; the API process calls newRouterWithSecurity.
func newRouter(cfg *config.Config, database, cache healthChecker, limiter middleware.Counter, logger *slog.Logger, handlers ...http.Handler) http.Handler {
	return newRouterWithSecurity(cfg, database, cache, limiter, logger, routerHooks{}, handlers...)
}

// newRouterWithSecurity builds the HTTP handler and wires limiter hit telemetry.
// Optional handlers are mounted in order:
// handlers[0] at /v1/auth, handlers[1] at /v1/users, handlers[2] at
// /v1/devices, handlers[3] at /v1/keys, handlers[4] at /v1/conversations,
// handlers[5] at /v1/messages, handlers[6] at /v1/realtime, handlers[7] at
// /v1/receipts, handlers[8] at /v1/push, handlers[9] at /v1/attachments,
// handlers[10] at /v1/follow-requests, handlers[11] at /v1/blocks,
// handlers[12] at /v1/media, handlers[13] at /v1/posts, handlers[14] at
// /v1/comments, handlers[15] at /v1/feed, handlers[16] at /v1/stories,
// handlers[17] at /v1/search, handlers[18] at /v1/notifications,
// handlers[19] at /v1/admin, and handlers[20] at /v1/reports. Tests omit them
// as needed.
func newRouterWithSecurity(cfg *config.Config, database, cache healthChecker, limiter middleware.Counter, logger *slog.Logger, hooks routerHooks, handlers ...http.Handler) http.Handler {
	// Keep every existing call site unchanged while attaching telemetry to the
	// shared per-user limiter.
	userLimit := func(counter middleware.Counter, logger *slog.Logger, secret []byte, limit int, window time.Duration, path string) func(http.Handler) http.Handler {
		return userLimitWithHook(counter, logger, secret, limit, window, path, hooks.RateLimitHit)
	}
	router := chi.NewRouter()

	router.Use(middleware.RequestID)
	router.Use(middleware.Metrics(hooks.Metrics))
	router.Use(middleware.Recover(logger))
	router.Use(middleware.AccessLog(logger))
	router.Use(middleware.CORS{AllowedOrigins: []string{cfg.WebOrigin, cfg.AdminOrigin}}.Handler)
	router.Use(middleware.SecurityHeaders(cfg.IsProduction()))
	router.Use(middleware.RateLimit{
		Counter:        limiter,
		Limit:          300,
		Window:         time.Minute,
		Logger:         logger,
		TrustedProxies: cfg.TrustedProxies,
		HitHook:        hooks.RateLimitHit,
	}.Handler)

	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	router.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		checks := map[string]string{"postgres": "ok", "redis": "ok"}
		ready := true

		if err := database.Ping(ctx); err != nil {
			checks["postgres"] = "unavailable"
			ready = false
		}
		if err := cache.Ping(ctx); err != nil {
			checks["redis"] = "unavailable"
			ready = false
		}

		if !ready {
			httpx.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "unavailable",
				"checks": checks,
			})
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "checks": checks})
	})

	if len(handlers) > 0 && handlers[0] != nil {
		router.Route("/v1/auth", func(r chi.Router) {
			// Per-endpoint Section 9.4 limits for anonymous auth calls.
			r.Use(middleware.AuthLimits{
				Counter:        limiter,
				Logger:         logger,
				TrustedProxies: cfg.TrustedProxies,
				HitHook:        hooks.RateLimitHit,
			}.Handler)
			// Authenticated auth calls use the per-user default of 600/min.
			// The token is parsed here because identity is not yet in the
			// request context; RequireAuth still validates the session.
			r.Use(middleware.RateLimit{
				Counter:    limiter,
				Limit:      600,
				Window:     time.Minute,
				Logger:     logger,
				FailClosed: true,
				HitHook:    hooks.RateLimitHit,
				KeyFunc:    authUserLimitKey(cfg.JWTSecret),
			}.Handler)
			r.Mount("/", handlers[0])
		})
	}
	if len(handlers) > 1 && handlers[1] != nil {
		router.Route("/v1/users", func(r chi.Router) {
			r.Mount("/", handlers[1])
		})
	}
	if len(handlers) > 2 && handlers[2] != nil {
		router.Route("/v1/devices", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			// POST /devices: 5/hour per user (Section 9.4).
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 5, time.Hour, "/v1/devices"))
			r.Mount("/", handlers[2])
		})
	}
	if len(handlers) > 3 && handlers[3] != nil {
		router.Route("/v1/keys", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			// POST /keys/bundles: 60/min per user (Section 9.4).
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 60, time.Minute, "/v1/keys/bundles"))
			r.Mount("/", handlers[3])
		})
	}
	if len(handlers) > 4 && handlers[4] != nil {
		router.Route("/v1/conversations", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[4])
		})
	}
	if len(handlers) > 5 && handlers[5] != nil {
		router.Route("/v1/messages", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			// POST /messages: 120/min per user (Section 9.4).
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 120, time.Minute, "/v1/messages"))
			r.Mount("/", handlers[5])
		})
	}
	if len(handlers) > 6 && handlers[6] != nil {
		router.Route("/v1/realtime", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[6])
		})
	}
	if len(handlers) > 7 && handlers[7] != nil {
		router.Route("/v1/receipts", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[7])
		})
	}
	if len(handlers) > 8 && handlers[8] != nil {
		router.Route("/v1/push", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[8])
		})
	}
	if len(handlers) > 9 && handlers[9] != nil {
		router.Route("/v1/attachments", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[9])
		})
	}
	if len(handlers) > 10 && handlers[10] != nil {
		router.Route("/v1/follow-requests", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[10])
		})
	}
	if len(handlers) > 11 && handlers[11] != nil {
		router.Route("/v1/blocks", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[11])
		})
	}
	if len(handlers) > 12 && handlers[12] != nil {
		router.Route("/v1/media", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[12])
		})
	}
	if len(handlers) > 13 && handlers[13] != nil {
		router.Route("/v1/posts", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			// POST /posts: 30/hour per user (Section 9.4).
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 30, time.Hour, "/v1/posts"))
			// POST /posts/{id}/comments: 60/hour per user. The wildcard keeps
			// one counter bucket across every post id.
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 60, time.Hour, "/v1/posts/*/comments"))
			r.Mount("/", handlers[13])
		})
	}
	if len(handlers) > 14 && handlers[14] != nil {
		router.Route("/v1/comments", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			// POST /comments: 60/hour per user (Section 9.4).
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 60, time.Hour, "/v1/comments"))
			r.Mount("/", handlers[14])
		})
	}
	if len(handlers) > 15 && handlers[15] != nil {
		router.Route("/v1/feed", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[15])
		})
	}
	if len(handlers) > 16 && handlers[16] != nil {
		router.Route("/v1/stories", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[16])
		})
	}
	if len(handlers) > 17 && handlers[17] != nil {
		router.Route("/v1/search", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[17])
		})
	}
	if len(handlers) > 18 && handlers[18] != nil {
		router.Route("/v1/notifications", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			r.Mount("/", handlers[18])
		})
	}
	if len(handlers) > 19 && handlers[19] != nil {
		// Admin routes use NOVA_ADMIN_JWT_SECRET and never share the user
		// per-user limiter keys or refresh cookies (Section 8.11).
		router.Route("/v1/admin", func(r chi.Router) {
			r.Mount("/", handlers[19])
		})
	}
	if len(handlers) > 20 && handlers[20] != nil {
		router.Route("/v1/reports", func(r chi.Router) {
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 600, time.Minute, ""))
			// POST /reports: 20/hour per user (Section 9.4).
			r.Use(userLimit(limiter, logger, cfg.JWTSecret, 20, time.Hour, "/v1/reports"))
			r.Mount("/", handlers[20])
		})
	}

	return router
}
