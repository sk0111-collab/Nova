package middleware

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type mappingCounter struct {
	mu     sync.Mutex
	counts map[string]int64
	ttl    time.Duration
	err    error
}

func (m *mappingCounter) Increment(_ context.Context, key string, _ time.Duration) (int64, time.Duration, error) {
	if m.err != nil {
		return 0, 0, m.err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.counts == nil {
		m.counts = make(map[string]int64)
	}
	m.counts[key]++
	return m.counts[key], m.ttl, nil
}

func newAuthLimitsHandler(counter Counter, t *testing.T) http.Handler {
	t.Helper()
	return AuthLimits{Counter: counter}.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read restored body: %v", err)
		}
		w.Header().Set("X-Body-Seen", string(raw))
		w.WriteHeader(http.StatusOK)
	}))
}

func authLimitRequest(handler http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func assertRateLimited(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (%s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response has no Retry-After header")
	}
	if !strings.Contains(rec.Body.String(), `"code":"rate_limited"`) {
		t.Fatalf("unexpected 429 body: %s", rec.Body.String())
	}
}

func TestAuthLoginLimitsArePerIdentityAndPerIP(t *testing.T) {
	counter := &mappingCounter{ttl: 45 * time.Second}
	handler := newAuthLimitsHandler(counter, t)
	body := `{"identifier":"user@example.test","password":"pw"}`

	for i := 0; i < 5; i++ {
		rec := authLimitRequest(handler, "/v1/auth/login", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d status = %d (%s)", i+1, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("X-Body-Seen"); got != body {
			t.Fatalf("body not preserved for handler: %q", got)
		}
	}
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/login", body))

	// A different identity from the same IP has its own 5/min bucket, but the
	// shared IP bucket (20/min) is already at five.
	for i := 0; i < 5; i++ {
		other := `{"identifier":"other@example.test","password":"pw"}`
		if rec := authLimitRequest(handler, "/v1/auth/login", other); rec.Code != http.StatusOK {
			t.Fatalf("other identity request %d status = %d", i+1, rec.Code)
		}
	}

	// Rotating identities bypass the identity bucket but not the IP bucket.
	for i := 0; i < 10; i++ {
		unique := fmt.Sprintf(`{"identifier":"unique-%d@example.test","password":"pw"}`, i)
		if rec := authLimitRequest(handler, "/v1/auth/login", unique); rec.Code != http.StatusOK {
			t.Fatalf("unique identity request %d status = %d", i+1, rec.Code)
		}
	}
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/login", `{"identifier":"final@example.test","password":"pw"}`))
}

func TestAuthRegisterLimit(t *testing.T) {
	handler := newAuthLimitsHandler(&mappingCounter{ttl: time.Hour}, t)
	for i := 0; i < 3; i++ {
		if rec := authLimitRequest(handler, "/v1/auth/register", `{}`); rec.Code != http.StatusOK {
			t.Fatalf("register request %d status = %d", i+1, rec.Code)
		}
	}
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/register", `{}`))
}

func TestAuthForgotLimitsArePerEmailAndPerIP(t *testing.T) {
	handler := newAuthLimitsHandler(&mappingCounter{ttl: time.Hour}, t)
	body := `{"email":"victim@example.test"}`
	for i := 0; i < 3; i++ {
		if rec := authLimitRequest(handler, "/v1/auth/password/forgot", body); rec.Code != http.StatusOK {
			t.Fatalf("forgot request %d status = %d", i+1, rec.Code)
		}
	}
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/password/forgot", body))

	// Resend-verification shares the per-email bucket.
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/resend-verification", `{"email":"VICTIM@example.test"}`))

	// A different email still has its own bucket; the IP bucket allows 10/h.
	for i := 0; i < 7; i++ {
		other := fmt.Sprintf(`{"email":"other-%d@example.test"}`, i)
		if rec := authLimitRequest(handler, "/v1/auth/password/forgot", other); rec.Code != http.StatusOK {
			t.Fatalf("other email request %d status = %d", i+1, rec.Code)
		}
	}
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/password/forgot", `{"email":"last@example.test"}`))
}

func TestAuthDefaultAnonymousLimit(t *testing.T) {
	handler := newAuthLimitsHandler(&mappingCounter{ttl: time.Minute}, t)
	for i := 0; i < 120; i++ {
		if rec := authLimitRequest(handler, "/v1/auth/refresh", `{}`); rec.Code != http.StatusOK {
			t.Fatalf("refresh request %d status = %d", i+1, rec.Code)
		}
	}
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/refresh", `{}`))
}

func TestAuthLimitsFailClosed(t *testing.T) {
	handler := AuthLimits{Counter: &mappingCounter{err: errors.New("redis down")}}.Handler(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Fatal("handler must not run when the limiter is down")
		}))
	assertRateLimited(t, authLimitRequest(handler, "/v1/auth/login", `{"identifier":"a@example.test"}`))
}

func TestAuthLimitsSkipAuthenticatedRoutes(t *testing.T) {
	handler := AuthLimits{Counter: nil}.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := authLimitRequest(handler, "/v1/auth/logout", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated route status = %d (%s)", rec.Code, rec.Body.String())
	}
}
