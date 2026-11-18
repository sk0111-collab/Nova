package middleware

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestRequestIDSetsHeaderAndContext(t *testing.T) {
	var seen string
	handler := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = RequestIDFrom(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	header := rec.Header().Get(RequestIDHeader)
	if header == "" || header != seen {
		t.Fatalf("header = %q, context = %q", header, seen)
	}
}

func TestRequestIDIgnoresClientValue(t *testing.T) {
	handler := RequestID(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.Header.Set(RequestIDHeader, "attacker-supplied")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get(RequestIDHeader) == "attacker-supplied" {
		t.Fatal("client-supplied request ID was trusted")
	}
}

func TestRecoverWritesInternalError(t *testing.T) {
	handler := Recover(testLogger())(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("panic leaked: %s", rec.Body.String())
	}
}

func TestCORSPreflightAllowedOrigin(t *testing.T) {
	handler := CORS{AllowedOrigins: []string{"http://localhost:3000"}}.Handler(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodOptions, "/v1/auth/login", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "authorization, x-nova-client, x-evil")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Fatalf("Allow-Origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("Allow-Credentials = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); strings.Contains(got, "x-evil") {
		t.Fatalf("disallowed header echoed: %q", got)
	}
}

func TestCORSRejectsDisallowedOrigin(t *testing.T) {
	handler := CORS{AllowedOrigins: []string{"http://localhost:3000"}}.Handler(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
	)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("disallowed origin received CORS headers")
	}
}

func TestSecurityHeaders(t *testing.T) {
	handler := SecurityHeaders(true)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	for header, want := range map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "no-referrer",
		"Strict-Transport-Security": "max-age=63072000; includeSubDomains",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}
}

type fakeCounter struct {
	count int64
	ttl   time.Duration
	err   error
}

func (f fakeCounter) Increment(context.Context, string, time.Duration) (int64, time.Duration, error) {
	return f.count, f.ttl, f.err
}

func TestRateLimitAllowsUnderLimit(t *testing.T) {
	handler := RateLimit{Counter: fakeCounter{count: 2, ttl: time.Minute}, Limit: 5, Window: time.Minute}.
		Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("X-RateLimit-Remaining"); got != "3" {
		t.Fatalf("remaining = %q", got)
	}
}

func TestRateLimitRejectsOverLimit(t *testing.T) {
	handler := RateLimit{Counter: fakeCounter{count: 6, ttl: 1500 * time.Millisecond}, Limit: 5, Window: time.Minute}.
		Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Fatal("handler must not run")
		}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Fatalf("Retry-After = %q", got)
	}
}

func TestRateLimitFailsOpenWhenStoreDown(t *testing.T) {
	handler := RateLimit{
		Counter: fakeCounter{err: errors.New("redis down")},
		Limit:   5,
		Window:  time.Minute,
		Logger:  testLogger(),
	}.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestClientIP(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.9:41234"
	if got := clientIP(req, nil); got != "203.0.113.9" {
		t.Fatalf("ip = %q", got)
	}
}

type recordingCounter struct {
	key string
}

func (r *recordingCounter) Increment(_ context.Context, key string, _ time.Duration) (int64, time.Duration, error) {
	r.key = key
	return 1, time.Minute, nil
}

func TestRateLimitSkipsHealthProbes(t *testing.T) {
	counter := &recordingCounter{}
	handler := RateLimit{Counter: counter, Limit: 1, Window: time.Minute}.Handler(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
	)
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
	}
	if counter.key != "" {
		t.Fatalf("health probes consumed limiter budget: key = %q", counter.key)
	}
}

func TestRateLimitFailClosedWhenStoreDown(t *testing.T) {
	handler := RateLimit{
		Counter:    fakeCounter{err: errors.New("redis down")},
		Limit:      5,
		Window:     time.Minute,
		Logger:     testLogger(),
		FailClosed: true,
	}.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("handler must not run when fail-closed limiter is down")
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/auth/login", nil))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got == "" {
		t.Fatal("fail-closed response has no Retry-After")
	}
}

func TestTrustedProxyClientIP(t *testing.T) {
	counter := &recordingCounter{}
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	handler := RateLimit{Counter: counter, Limit: 5, Window: time.Minute, TrustedProxies: trusted}.Handler(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
	)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/test", nil)
	req.RemoteAddr = "10.1.2.3:40000"
	req.Header.Set("X-Forwarded-For", "203.0.113.7, 10.1.2.3")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if counter.key != "ratelimit:ip:203.0.113.7" {
		t.Fatalf("limiter key = %q", counter.key)
	}
}

func TestUntrustedProxyHeaderIgnored(t *testing.T) {
	counter := &recordingCounter{}
	handler := RateLimit{Counter: counter, Limit: 5, Window: time.Minute}.Handler(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
	)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/test", nil)
	req.RemoteAddr = "203.0.113.9:40000"
	req.Header.Set("X-Forwarded-For", "198.51.100.4")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if counter.key != "ratelimit:ip:203.0.113.9" {
		t.Fatalf("limiter key = %q", counter.key)
	}
}
