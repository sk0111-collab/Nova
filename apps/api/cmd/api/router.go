package main

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/middleware"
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

// newRouter builds the HTTP handler. Optional handlers are mounted in order:
// handlers[0] at /v1/auth and handlers[1] at /v1/users. Tests omit both.
func newRouter(cfg *config.Config, database, cache healthChecker, limiter middleware.Counter, logger *slog.Logger, handlers ...http.Handler) http.Handler {
	router := chi.NewRouter()

	router.Use(middleware.RequestID)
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

	return router
}
