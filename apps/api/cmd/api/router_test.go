package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
)

type stubPinger struct {
	err error
}

func (s stubPinger) Ping(context.Context) error { return s.err }

type stubCounter struct{}

func (stubCounter) Increment(context.Context, string, time.Duration) (int64, time.Duration, error) {
	return 1, time.Minute, nil
}

func testConfig() *config.Config {
	return &config.Config{
		Env:         config.EnvDevelopment,
		WebOrigin:   "http://localhost:3000",
		AdminOrigin: "http://localhost:3001",
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestHealthz(t *testing.T) {
	router := newRouter(testConfig(), stubPinger{}, stubPinger{}, stubCounter{}, testLogger())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body = %#v", body)
	}
}

func TestReadyzBothHealthy(t *testing.T) {
	router := newRouter(testConfig(), stubPinger{}, stubPinger{}, stubCounter{}, testLogger())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestReadyzPostgresDown(t *testing.T) {
	router := newRouter(testConfig(), stubPinger{err: errors.New("down")}, stubPinger{}, stubCounter{}, testLogger())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
	assertCheck(t, rec.Body.Bytes(), "postgres", "unavailable")
}

func TestReadyzRedisDown(t *testing.T) {
	router := newRouter(testConfig(), stubPinger{}, stubPinger{err: errors.New("down")}, stubCounter{}, testLogger())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
	assertCheck(t, rec.Body.Bytes(), "redis", "unavailable")
}

func assertCheck(t *testing.T, body []byte, name, want string) {
	t.Helper()
	var parsed struct {
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if parsed.Checks[name] != want {
		t.Fatalf("checks = %#v", parsed.Checks)
	}
}

type recordingCounter struct {
	keys []string
}

func (c *recordingCounter) Increment(_ context.Context, key string, _ time.Duration) (int64, time.Duration, error) {
	c.keys = append(c.keys, key)
	return 1, time.Hour, nil
}

func TestReportsRateLimitIsTwentyPerHour(t *testing.T) {
	secret := []byte("test-jwt-secret")
	const userID = "11111111-1111-1111-1111-111111111111"
	token, err := auth.IssueAccessToken(secret, userID, "22222222-2222-2222-2222-222222222222", time.Now())
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	cfg := testConfig()
	cfg.JWTSecret = secret
	handlers := make([]http.Handler, 21)
	handlers[20] = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	router := newRouter(cfg, stubPinger{}, stubPinger{}, &countingCounter{}, testLogger(), handlers...)

	for attempt := 1; attempt <= 21; attempt++ {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/reports", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		want := http.StatusCreated
		if attempt == 21 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("attempt %d status = %d, want %d (%s)", attempt, rec.Code, want, rec.Body.String())
		}
		if attempt == 21 && rec.Header().Get("Retry-After") == "" {
			t.Fatal("rate-limited response has no Retry-After header")
		}
	}
}

func TestUserLimitScopesEndpointCounters(t *testing.T) {
	secret := []byte("test-jwt-secret")
	const userID = "11111111-1111-1111-1111-111111111111"
	token, err := auth.IssueAccessToken(secret, userID, "22222222-2222-2222-2222-222222222222", time.Now())
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	counter := &recordingCounter{}
	handler := userLimit(counter, testLogger(), secret, 5, time.Hour, "/v1/devices")(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/devices", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	want := "ratelimit:user:" + userID + ":/v1/devices"
	if len(counter.keys) != 1 || counter.keys[0] != want {
		t.Fatalf("counter keys = %#v, want [%q]", counter.keys, want)
	}
}
