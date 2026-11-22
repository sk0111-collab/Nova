//go:build integration

package notifications_test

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
	"github.com/nova/nova/apps/api/internal/notifications"
	"github.com/nova/nova/apps/api/internal/platform"
)

func TestPushRegisterOwnershipAndUnregister(t *testing.T) {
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

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identity := auth.NewService(database, rdb, cfg, logger)
	service := notifications.NewService(database, &countingPusher{})
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/push", notifications.NewHandler(service, identity.RequireAuth))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	email := "push-" + suffix + "@example.test"
	username := "push_" + suffix
	password := "CorrectHorse9!"
	userID := seedPushUser(t, database, email, username, password)
	t.Cleanup(func() { _, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID) })
	deviceID := seedPushDevice(t, database, userID)
	access := pushLogin(t, router, email, password)

	register := pushRequest(t, router, http.MethodPost, "/v1/push/register", access, map[string]any{
		"device_id": deviceID.String(),
		"provider":  "fcm",
		"token":     "push-token-" + suffix,
	})
	if register.Code != http.StatusNoContent {
		t.Fatalf("register status = %d (%s)", register.Code, register.Body.String())
	}
	var stored int
	if err := database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM push_tokens WHERE device_id = $1 AND provider = 'fcm'`, deviceID,
	).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("stored tokens = %d, err = %v", stored, err)
	}

	// Invalid provider and missing body are rejected before any DB write.
	invalid := pushRequest(t, router, http.MethodPost, "/v1/push/register", access, map[string]any{
		"device_id": deviceID.String(), "provider": "sms", "token": "x",
	})
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid provider status = %d (%s)", invalid.Code, invalid.Body.String())
	}

	// A device owned by another user is indistinguishable from a missing one.
	otherID := seedPushUser(t, database, "other-"+suffix+"@example.test", "oth_"+suffix, password)
	t.Cleanup(func() { _, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, otherID) })
	foreignDevice := seedPushDevice(t, database, otherID)
	foreign := pushRequest(t, router, http.MethodPost, "/v1/push/register", access, map[string]any{
		"device_id": foreignDevice.String(), "provider": "apns", "token": "foreign-token",
	})
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign device status = %d (%s)", foreign.Code, foreign.Body.String())
	}

	// Unauthenticated calls are rejected.
	anonymous := pushRequest(t, router, http.MethodPost, "/v1/push/register", "", map[string]any{
		"device_id": deviceID.String(), "provider": "fcm", "token": "another",
	})
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d (%s)", anonymous.Code, anonymous.Body.String())
	}

	removed := pushRequest(t, router, http.MethodDelete, "/v1/push/register", access, map[string]any{
		"device_id": deviceID.String(),
	})
	if removed.Code != http.StatusNoContent {
		t.Fatalf("unregister status = %d (%s)", removed.Code, removed.Body.String())
	}
	if err := database.Pool.QueryRow(ctx, `SELECT count(*) FROM push_tokens WHERE device_id = $1`, deviceID).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("tokens after unregister = %d, err = %v", stored, err)
	}
}

type countingPusher struct{ calls int }

func (p *countingPusher) Send(_ context.Context, _ []string, _ platform.PushMessage) error {
	p.calls++
	return nil
}

func pushRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nova-Client", "ios")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func pushLogin(t *testing.T, router http.Handler, email, password string) string {
	t.Helper()
	rec := pushRequest(t, router, http.MethodPost, "/v1/auth/login", "", map[string]string{
		"identifier": email, "password": password,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	return body.AccessToken
}

func seedPushUser(t *testing.T, database *db.DB, email, username, password string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	id := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at)
		VALUES ($1, $2, $3, now())`, id, email, username); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Push Test')`, id); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}

func seedPushDevice(t *testing.T, database *db.DB, userID uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	key := bytes.Repeat([]byte{1}, 65)
	sig := bytes.Repeat([]byte{2}, 64)
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO devices (id, user_id, name, platform, registration_id,
			identity_key, signed_prekey_id, signed_prekey, signed_prekey_sig)
		VALUES ($1, $2, 'Push Phone', 'android', 1, $3, 1, $4, $5)`,
		id, userID, key, key, sig); err != nil {
		t.Fatalf("insert device: %v", err)
	}
	return id
}
