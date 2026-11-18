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
