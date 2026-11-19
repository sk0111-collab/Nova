package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type countingCounter struct {
	mu     sync.Mutex
	counts map[string]int64
	err    error
}

func (c *countingCounter) Increment(_ context.Context, key string, _ time.Duration) (int64, time.Duration, error) {
	if c.err != nil {
		return 0, 0, c.err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = make(map[string]int64)
	}
	c.counts[key]++
	return c.counts[key], time.Minute, nil
}

func authLimitRouter(counter *countingCounter) http.Handler {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return newRouter(testConfig(), stubPinger{}, stubPinger{}, counter, testLogger(), ok)
}

func loginRequest(handler http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/auth/login", strings.NewReader(`{"identifier":"user@example.test","password":"pw"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestRouterAppliesAuthLimits(t *testing.T) {
	router := authLimitRouter(&countingCounter{})
	for i := 0; i < 5; i++ {
		if rec := loginRequest(router); rec.Code != http.StatusOK {
			t.Fatalf("login request %d status = %d (%s)", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := loginRequest(router)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth login status = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 has no Retry-After header")
	}
}

func TestRouterAuthLimitsFailClosed(t *testing.T) {
	counter := &countingCounter{err: errors.New("redis down")}
	router := authLimitRouter(counter)
	rec := loginRequest(router)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("fail-closed 429 has no Retry-After header")
	}
}
