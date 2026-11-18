package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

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

func newRouter(cfg *config.Config, database, cache healthChecker, limiter middleware.Counter, logger *slog.Logger, authHandler ...http.Handler) http.Handler {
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

	if len(authHandler) > 0 && authHandler[0] != nil {
		router.Route("/v1/auth", func(r chi.Router) {
			r.Mount("/", authHandler[0])
		})
	}

	return router
}
