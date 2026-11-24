//go:build integration

package users_test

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

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/users"
)

type meResponse struct {
	ID            string          `json:"id"`
	Username      string          `json:"username"`
	Email         string          `json:"email"`
	EmailVerified bool            `json:"email_verified"`
	DisplayName   string          `json:"display_name"`
	Bio           string          `json:"bio"`
	Visibility    string          `json:"visibility"`
	Settings      map[string]bool `json:"settings"`
	Counts        meCounts        `json:"counts"`
}

type meCounts struct {
	Followers int `json:"followers"`
	Following int `json:"following"`
	Posts     int `json:"posts"`
}

func TestGetAndPatchMe(t *testing.T) {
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
	email := "me-" + suffix + "@example.test"
	username := "me_" + suffix[:12]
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

	// Unauthenticated access is rejected before the handler runs.
	unauthorized := usersRequest(t, router, http.MethodGet, "/v1/users/me", nil, "", "ios")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d", unauthorized.Code)
	}

	initial := usersRequest(t, router, http.MethodGet, "/v1/users/me", nil, tokens.AccessToken, "ios")
	if initial.Code != http.StatusOK {
		t.Fatalf("GET /me status = %d (%s)", initial.Code, initial.Body.String())
	}
	var me meResponse
	if err := json.Unmarshal(initial.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode GET /me: %v", err)
	}
	if me.ID != userID.String() || me.Username != username || me.Email != email ||
		!me.EmailVerified || me.Visibility != "public" || me.DisplayName != "Initial Name" {
		t.Fatalf("GET /me body = %#v", me)
	}
	if me.Settings["read_receipts"] != true || me.Settings["show_presence"] != true || me.Settings["show_typing"] != true {
		t.Fatalf("default settings = %#v", me.Settings)
	}
	if me.Counts != (meCounts{}) {
		t.Fatalf("initial counts = %#v", me.Counts)
	}

	// PATCH updates the profile and merges settings without dropping defaults.
	patched := usersRequest(t, router, http.MethodPatch, "/v1/users/me", map[string]any{
		"display_name": "Renamed User",
		"bio":          "Hello Nova",
		"visibility":   "private",
		"settings":     map[string]bool{"read_receipts": false},
	}, tokens.AccessToken, "ios")
	if patched.Code != http.StatusOK {
		t.Fatalf("PATCH /me status = %d (%s)", patched.Code, patched.Body.String())
	}
	if err := json.Unmarshal(patched.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode PATCH /me: %v", err)
	}
	if me.DisplayName != "Renamed User" || me.Bio != "Hello Nova" || me.Visibility != "private" {
		t.Fatalf("PATCH /me body = %#v", me)
	}
	if me.Settings["read_receipts"] != false || me.Settings["show_presence"] != true {
		t.Fatalf("merged settings = %#v", me.Settings)
	}

	persisted := usersRequest(t, router, http.MethodGet, "/v1/users/me", nil, tokens.AccessToken, "ios")
	if persisted.Code != http.StatusOK {
		t.Fatalf("second GET /me status = %d", persisted.Code)
	}
	if err := json.Unmarshal(persisted.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode second GET /me: %v", err)
	}
	if me.DisplayName != "Renamed User" || me.Settings["read_receipts"] != false {
		t.Fatalf("profile update did not persist: %#v", me)
	}

	// Invalid updates are rejected without changing the stored profile.
	invalid := []map[string]any{
		{"bio": strings.Repeat("x", 301)},
		{"visibility": "hidden"},
		{"settings": map[string]bool{"unknown_flag": true}},
		{"display_name": "New Name", "unknown_field": 1},
	}
	for _, body := range invalid {
		rec := usersRequest(t, router, http.MethodPatch, "/v1/users/me", body, tokens.AccessToken, "ios")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid PATCH %v status = %d (%s)", body, rec.Code, rec.Body.String())
		}
	}
	afterInvalid := usersRequest(t, router, http.MethodGet, "/v1/users/me", nil, tokens.AccessToken, "ios")
	if err := json.Unmarshal(afterInvalid.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode GET /me after invalid patches: %v", err)
	}
	if me.DisplayName != "Renamed User" {
		t.Fatal("an invalid patch changed the profile")
	}

	// GET /users/me is marked "A" in Section 8.2, so suspended accounts can still
	// read their profile. PATCH /users/me is "A S" and must reject them.
	if _, err := database.Pool.Exec(ctx, `UPDATE users SET status = 'suspended' WHERE id = $1`, userID); err != nil {
		t.Fatalf("suspend user: %v", err)
	}
	suspendedGet := usersRequest(t, router, http.MethodGet, "/v1/users/me", nil, tokens.AccessToken, "ios")
	if suspendedGet.Code != http.StatusOK {
		t.Fatalf("suspended GET /me status = %d (%s)", suspendedGet.Code, suspendedGet.Body.String())
	}
	suspendedPatch := usersRequest(t, router, http.MethodPatch, "/v1/users/me", map[string]any{"bio": "blocked"}, tokens.AccessToken, "ios")
	if suspendedPatch.Code != http.StatusForbidden {
		t.Fatalf("suspended PATCH /me status = %d (%s)", suspendedPatch.Code, suspendedPatch.Body.String())
	}
}

func seedMeUser(t *testing.T, database *db.DB, email, username, password string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	userID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at)
		VALUES ($1, $2, $3, now())`, userID, email, username); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, $2)`, userID, "Initial Name"); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, userID, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return userID
}

func usersRequest(t *testing.T, router http.Handler, method, path string, body any, token, client string) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nova-Client", client)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
