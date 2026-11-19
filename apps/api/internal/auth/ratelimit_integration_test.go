//go:build integration

package auth_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/middleware"
)

// TestAuthRateLimitsReturn429AndRetryAfter exercises the real Redis counter
// behind the Section 9.4 auth limits. IPs are varied with trusted forwarding
// headers so each run uses fresh keys.
func TestAuthRateLimitsReturn429AndRetryAfter(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run tests via make test-integration)", err)
	}
	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		t.Fatalf("connect database: %v", err)
	}
	defer database.Close()

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Fatalf("parse Redis URL: %v", err)
	}
	rdb := redis.NewClient(redisOptions)
	defer func() { _ = rdb.Close() }()

	service := auth.NewService(database, rdb, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	router := chi.NewRouter()
	router.Route("/v1/auth", func(r chi.Router) {
		r.Use(middleware.AuthLimits{
			Counter:        middleware.RedisCounter{Client: rdb},
			Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
			TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")},
		}.Handler)
		r.Mount("/", auth.NewHandler(service))
	})

	run := func(ip, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nova-Client", "ios")
		req.Header.Set("X-Forwarded-For", ip)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	assertLimited := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429 (%s)", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("429 response has no Retry-After header")
		}
		if seconds, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || seconds < 1 {
			t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), `"code":"rate_limited"`) {
			t.Fatalf("unexpected 429 body: %s", rec.Body.String())
		}
	}

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	seed, err := strconv.ParseUint(suffix[:4], 16, 16)
	if err != nil {
		t.Fatalf("parse ip seed: %v", err)
	}
	nextIP := 1
	uniqueIP := func() string {
		ip := fmt.Sprintf("198.51.%d.%d", int(seed%250)+1, nextIP)
		nextIP++
		return ip
	}

	// Login: five attempts per (IP, identifier), then 429 with Retry-After.
	loginIP := uniqueIP()
	loginBody := fmt.Sprintf(`{"identifier":"nobody-%s@example.test","password":"wrong"}`, suffix)
	for i := 0; i < 5; i++ {
		rec := run(loginIP, "/v1/auth/login", loginBody)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("login %d was limited too early", i+1)
		}
	}
	assertLimited(run(loginIP, "/v1/auth/login", loginBody))

	// Register: three attempts per IP per hour.
	registerIP := uniqueIP()
	for i := 0; i < 3; i++ {
		rec := run(registerIP, "/v1/auth/register", `{}`)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("register %d was limited too early", i+1)
		}
	}
	assertLimited(run(registerIP, "/v1/auth/register", `{}`))

	// Password forgot: three attempts per email per hour.
	forgotIP := uniqueIP()
	forgotBody := fmt.Sprintf(`{"email":"forgot-%s@example.test"}`, suffix)
	for i := 0; i < 3; i++ {
		rec := run(forgotIP, "/v1/auth/password/forgot", forgotBody)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("forgot %d was limited too early", i+1)
		}
	}
	assertLimited(run(forgotIP, "/v1/auth/password/forgot", forgotBody))

	// Other anonymous auth endpoints get the 120/min per-IP default.
	defaultIP := uniqueIP()
	for i := 0; i < 120; i++ {
		rec := run(defaultIP, "/v1/auth/refresh", `{}`)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("refresh %d was limited too early", i+1)
		}
	}
	assertLimited(run(defaultIP, "/v1/auth/refresh", `{}`))
}
