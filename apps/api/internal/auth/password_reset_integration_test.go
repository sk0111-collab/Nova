//go:build integration

package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

func TestPasswordForgotResetAndChange(t *testing.T) {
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
	email := "reset-" + suffix + "@example.test"
	username := "lr_" + suffix[:12]
	password := "CorrectHorse9!"
	userID := seedLoginUser(t, database, email, username, password, true)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
		_, _ = database.Pool.Exec(ctx, `DELETE FROM email_outbox WHERE to_email = $1`, email)
	})

	// Both known and unknown addresses return the same accepted response.
	known := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/forgot", "web", map[string]string{"email": email}, nil)
	if known.Code != http.StatusAccepted {
		t.Fatalf("forgot status = %d (%s)", known.Code, known.Body.String())
	}
	unknown := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/forgot", "web", map[string]string{
		"email": "nobody-" + suffix + "@example.test",
	}, nil)
	if unknown.Code != http.StatusAccepted {
		t.Fatalf("unknown forgot status = %d", unknown.Code)
	}
	firstToken := latestResetToken(t, database, email)

	// Requesting another reset invalidates the earlier token.
	again := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/forgot", "web", map[string]string{"email": email}, nil)
	if again.Code != http.StatusAccepted {
		t.Fatalf("second forgot status = %d", again.Code)
	}
	secondToken := latestResetToken(t, database, email)
	if secondToken == firstToken {
		t.Fatal("second forgot did not generate a new token")
	}

	// Existing sessions are collected before the reset.
	firstLogin := loginForPassword(t, router, email, password)
	secondLogin := loginForPassword(t, router, email, password)

	reused := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/reset", "web", map[string]string{
		"token": firstToken, "new_password": "NewCorrectHorse9!",
	}, nil)
	if reused.Code != http.StatusBadRequest {
		t.Fatalf("old reset token status = %d (%s)", reused.Code, reused.Body.String())
	}
	weak := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/reset", "web", map[string]string{
		"token": secondToken, "new_password": "short",
	}, nil)
	if weak.Code != http.StatusBadRequest {
		t.Fatalf("weak password status = %d (%s)", weak.Code, weak.Body.String())
	}
	reset := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/reset", "web", map[string]string{
		"token": secondToken, "new_password": "NewCorrectHorse9!",
	}, nil)
	if reset.Code != http.StatusNoContent {
		t.Fatalf("reset status = %d (%s)", reset.Code, reset.Body.String())
	}
	replayed := doAuthRequest(t, router, http.MethodPost, "/v1/auth/password/reset", "web", map[string]string{
		"token": secondToken, "new_password": "AnotherHorse9!",
	}, nil)
	if replayed.Code != http.StatusBadRequest {
		t.Fatalf("replayed reset token status = %d", replayed.Code)
	}

	// A reset revokes every session, including ones created before it.
	for _, token := range []string{firstLogin, secondLogin} {
		rec := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/logout", "web", nil, token)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("session after reset status = %d (%s)", rec.Code, rec.Body.String())
		}
	}
	if rec := loginForPassword(t, router, email, password); rec != "" {
		t.Fatal("old password still authenticates after reset")
	}
	currentSession := loginForPassword(t, router, email, "NewCorrectHorse9!")
	otherSession := loginForPassword(t, router, email, "NewCorrectHorse9!")

	// A password change keeps the requesting session and revokes the others.
	wrongCurrent := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/password/change", "web", map[string]string{
		"current_password": "WrongHorse9!", "new_password": "ChangedHorse9!",
	}, currentSession)
	if wrongCurrent.Code != http.StatusUnauthorized {
		t.Fatalf("wrong current password status = %d", wrongCurrent.Code)
	}
	change := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/password/change", "web", map[string]string{
		"current_password": "NewCorrectHorse9!", "new_password": "ChangedHorse9!",
	}, currentSession)
	if change.Code != http.StatusNoContent {
		t.Fatalf("change status = %d (%s)", change.Code, change.Body.String())
	}
	if rec := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/logout", "web", nil, currentSession); rec.Code != http.StatusNoContent {
		t.Fatalf("changing session should stay active: %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/logout", "web", nil, otherSession); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other session after change status = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := loginForPassword(t, router, email, "ChangedHorse9!"); rec == "" {
		t.Fatal("new password does not authenticate after change")
	}
}

func loginForPassword(t *testing.T, router http.Handler, email, password string) string {
	t.Helper()
	rec := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", map[string]string{
		"identifier": email, "password": password,
	}, nil)
	if rec.Code != http.StatusOK {
		return ""
	}
	var tokens struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	return tokens.AccessToken
}

func latestResetToken(t *testing.T, database *db.DB, email string) string {
	t.Helper()
	var token string
	err := database.Pool.QueryRow(context.Background(), `
		SELECT data->>'token'
		FROM email_outbox
		WHERE to_email = $1 AND template = 'reset_password'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&token)
	if err != nil {
		t.Fatalf("query reset token: %v", err)
	}
	return token
}
