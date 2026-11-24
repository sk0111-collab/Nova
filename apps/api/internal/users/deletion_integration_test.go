//go:build integration

package users_test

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
	"github.com/nova/nova/apps/api/internal/users"
)

func TestDeleteMeSoftDelete(t *testing.T) {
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

	identity := auth.NewService(database, rdb, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	profiles := users.NewService(database, identity, newFakeAvatarBlob())
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/users", users.NewHandler(profiles, identity.RequireAuth))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	email := "delete-" + suffix + "@example.test"
	username := "del_" + suffix[:12]
	password := "CorrectHorse9!"
	userID := seedMeUser(t, database, email, username, password)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	login := usersRequest(t, router, http.MethodPost, "/v1/auth/login", map[string]string{
		"identifier": email, "password": password,
	}, "", "ios")
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", login.Code, login.Body.String())
	}
	var tokens struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if tokens.AccessToken == "" {
		t.Fatal("login returned no access token")
	}

	// A wrong confirmation password leaves the account untouched.
	wrong := usersRequest(t, router, http.MethodDelete, "/v1/users/me", map[string]string{
		"password": "WrongHorse9!",
	}, tokens.AccessToken, "ios")
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password delete status = %d (%s)", wrong.Code, wrong.Body.String())
	}
	var status string
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, userID).Scan(&status); err != nil {
		t.Fatalf("query status after bad password: %v", err)
	}
	if status != "active" {
		t.Fatalf("status after bad password = %q, want active", status)
	}

	missingPassword := usersRequest(t, router, http.MethodDelete, "/v1/users/me", map[string]any{}, tokens.AccessToken, "ios")
	if missingPassword.Code != http.StatusBadRequest {
		t.Fatalf("missing password delete status = %d (%s)", missingPassword.Code, missingPassword.Body.String())
	}

	// Correct password soft-deletes the account and revokes all sessions.
	deleted := usersRequest(t, router, http.MethodDelete, "/v1/users/me", map[string]string{
		"password": password,
	}, tokens.AccessToken, "ios")
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("delete status = %d (%s)", deleted.Code, deleted.Body.String())
	}
	var deletedAtSet bool
	if err := database.Pool.QueryRow(ctx, `
		SELECT status, deleted_at IS NOT NULL FROM users WHERE id = $1`, userID).Scan(&status, &deletedAtSet); err != nil {
		t.Fatalf("query soft-deleted user: %v", err)
	}
	if status != "deleted" || !deletedAtSet {
		t.Fatalf("status = %q, deleted_at set = %t", status, deletedAtSet)
	}
	var total, revoked int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE revoked_at IS NOT NULL) FROM sessions WHERE user_id = $1`, userID).
		Scan(&total, &revoked); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if total == 0 || total != revoked {
		t.Fatalf("sessions total = %d, revoked = %d", total, revoked)
	}

	// The deleted account can no longer use its token or log in again.
	me := usersRequest(t, router, http.MethodGet, "/v1/users/me", nil, tokens.AccessToken, "ios")
	if me.Code != http.StatusUnauthorized {
		t.Fatalf("post-delete profile status = %d (%s)", me.Code, me.Body.String())
	}
	relgin := usersRequest(t, router, http.MethodPost, "/v1/auth/login", map[string]string{
		"identifier": email, "password": password,
	}, "", "ios")
	if relgin.Code != http.StatusUnauthorized {
		t.Fatalf("post-delete login status = %d (%s)", relgin.Code, relgin.Body.String())
	}
}
