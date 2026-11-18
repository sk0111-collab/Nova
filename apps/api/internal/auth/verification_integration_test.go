//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

func TestVerifyEmailAndResendVerification(t *testing.T) {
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
	router.Mount("/v1/auth", auth.NewHandler(service))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	email := "verify-" + suffix + "@example.test"
	username := "v_" + suffix[:12]

	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email)
		_, _ = database.Pool.Exec(ctx, `DELETE FROM email_outbox WHERE to_email = $1`, email)
	})

	rec := postRegister(t, router, email, username, "CorrectHorse9!")
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status = %d (%s)", rec.Code, rec.Body.String())
	}
	firstToken := latestVerificationToken(t, database, email)

	// Resend while the account is still unverified generates a fresh token.
	resent := postAuth(t, router, "/v1/auth/resend-verification", map[string]string{"email": email})
	if resent.Code != http.StatusAccepted {
		t.Fatalf("resend status = %d (%s)", resent.Code, resent.Body.String())
	}
	secondToken := latestVerificationToken(t, database, email)
	if secondToken == firstToken {
		t.Fatal("resend did not generate a new token")
	}
	unknown := postAuth(t, router, "/v1/auth/resend-verification", map[string]string{"email": "nobody-" + suffix + "@example.test"})
	if unknown.Code != http.StatusAccepted {
		t.Fatalf("unknown-email resend status = %d", unknown.Code)
	}

	// Verify with the newest token; the account becomes verified.
	verified := postAuth(t, router, "/v1/auth/verify-email", map[string]string{"token": secondToken})
	if verified.Code != http.StatusNoContent {
		t.Fatalf("verify status = %d (%s)", verified.Code, verified.Body.String())
	}
	var verifiedAt *time.Time
	if err := database.Pool.QueryRow(ctx, `SELECT email_verified_at FROM users WHERE email = $1`, email).Scan(&verifiedAt); err != nil {
		t.Fatalf("query verification timestamp: %v", err)
	}
	if verifiedAt == nil {
		t.Fatal("email_verified_at is still null")
	}

	// The consumed token cannot be used again.
	replayed := postAuth(t, router, "/v1/auth/verify-email", map[string]string{"token": secondToken})
	if replayed.Code != http.StatusBadRequest {
		t.Fatalf("replayed token status = %d (%s)", replayed.Code, replayed.Body.String())
	}

	// A resend for an already-verified account is a silent no-op.
	before := latestVerificationToken(t, database, email)
	if after := postAuth(t, router, "/v1/auth/resend-verification", map[string]string{"email": email}); after.Code != http.StatusAccepted {
		t.Fatalf("verified-account resend status = %d (%s)", after.Code, after.Body.String())
	}
	if got := latestVerificationToken(t, database, email); got != before {
		t.Fatal("resend for a verified account must not generate a new token")
	}
}

func postAuth(t *testing.T, router http.Handler, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nova-Client", "web")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func latestVerificationToken(t *testing.T, database *db.DB, email string) string {
	t.Helper()
	var token string
	err := database.Pool.QueryRow(context.Background(), `
		SELECT data->>'token'
		FROM email_outbox
		WHERE to_email = $1 AND template = 'verify_email'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&token)
	if err != nil {
		t.Fatalf("query verification token: %v", err)
	}
	return token
}
