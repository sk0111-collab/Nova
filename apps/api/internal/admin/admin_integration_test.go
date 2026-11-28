//go:build integration

package admin_test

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
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/admin"
	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

// TestAdminUserTokenIsolation is verification T-016: tokens from one identity
// plane are rejected by the other. The guarded handlers are test-local so the
// check does not require adding a route outside Section 8.11.
func TestAdminUserTokenIsolation(t *testing.T) {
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
	admins := admin.NewService(database, rdb, cfg)
	var ok http.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	router := chi.NewRouter()
	router.Get("/v1/profile", http.HandlerFunc(identity.RequireAuth(ok).ServeHTTP))
	router.Get("/v1/admin/reports", http.HandlerFunc(admins.RequireAdmin(ok).ServeHTTP))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	adminID := uuid.New()
	userID := uuid.New()
	sessionID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO admin_users (id, email, password_hash, role)
		VALUES ($1, $2, $3, $4)`, adminID, "admin-t16-"+suffix+"@example.test",
		"not-used-in-this-test", admin.RoleModerator); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, username, email) VALUES ($1, $2, $3)`,
		userID, "t16_"+suffix[:12], "user-t16-"+suffix+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, expires_at)
		VALUES ($1, $2, $3, $4, 'web', $5)`, sessionID, userID, uuid.New(),
		[]byte("t16-refresh-"+suffix), time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
		_, _ = database.Pool.Exec(ctx, `DELETE FROM admin_users WHERE id = $1`, adminID)
	})

	now := time.Now().UTC()
	userToken, err := auth.IssueAccessToken(cfg.JWTSecret, userID.String(), sessionID.String(), now)
	if err != nil {
		t.Fatalf("issue user token: %v", err)
	}
	adminToken, err := admin.IssueAccessToken(cfg.AdminJWTSecret, adminID.String(), admin.RoleModerator, now)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	cases := []struct {
		name   string
		path   string
		token  string
		status int
	}{
		{"user token on user route", "/v1/profile", userToken, http.StatusNoContent},
		{"admin token on admin route", "/v1/admin/reports", adminToken, http.StatusNoContent},
		{"admin token on user route", "/v1/profile", adminToken, http.StatusUnauthorized},
		{"user token on admin route", "/v1/admin/reports", userToken, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.status, rec.Body.String())
			}
		})
	}
}

// TestAdminLoginRequiresTOTP proves a seeded admin cannot obtain a token with
// only a password: first login enrolls TOTP, later logins require a code.
func TestAdminLoginRequiresTOTP(t *testing.T) {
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

	router := admin.NewHandler(admin.NewService(database, rdb, cfg))
	email := "admin-mfa-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16] + "@example.test"
	password := "StrongAdminPass9!"
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	var adminID = uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO admin_users (id, email, password_hash, role)
		VALUES ($1, $2, $3, $4)`, adminID, email, hash, admin.RoleModerator); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM admin_users WHERE id = $1`, adminID)
	})

	loginBody := map[string]string{"email": email, "password": password}
	first := postAdminJSON(t, router, "/auth/login", loginBody)
	if first.Code != http.StatusOK {
		t.Fatalf("first login status = %d (%s)", first.Code, first.Body.String())
	}
	var setup struct {
		SetupRequired bool   `json:"setup_required"`
		SetupTicket   string `json:"setup_ticket"`
		OTPAuthURI    string `json:"otpauth_uri"`
		Secret        string `json:"secret"`
		ExpiresIn     int    `json:"expires_in"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &setup); err != nil {
		t.Fatalf("decode setup: %v", err)
	}
	if !setup.SetupRequired || setup.SetupTicket == "" || setup.Secret == "" ||
		!strings.HasPrefix(setup.OTPAuthURI, "otpauth://totp/") || setup.ExpiresIn != 300 {
		t.Fatalf("setup body = %#v", setup)
	}
	var firstFields map[string]json.RawMessage
	if err := json.Unmarshal(first.Body.Bytes(), &firstFields); err != nil {
		t.Fatalf("decode setup fields: %v", err)
	}
	if _, ok := firstFields["access_token"]; ok {
		t.Fatal("first login issued a token before TOTP enrollment")
	}

	badConfirm := postAdminJSON(t, router, "/auth/totp/confirm",
		map[string]string{"setup_ticket": setup.SetupTicket, "code": "abcdef"})
	if badConfirm.Code != http.StatusUnauthorized {
		t.Fatalf("bad confirm status = %d (%s)", badConfirm.Code, badConfirm.Body.String())
	}
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("generate TOTP: %v", err)
	}
	confirmed := postAdminJSON(t, router, "/auth/totp/confirm",
		map[string]string{"setup_ticket": setup.SetupTicket, "code": code})
	assertAdminToken(t, cfg, confirmed, adminID.String())

	second := postAdminJSON(t, router, "/auth/login", loginBody)
	if second.Code != http.StatusOK {
		t.Fatalf("second login status = %d (%s)", second.Code, second.Body.String())
	}
	var challenge struct {
		MFATicket string `json:"mfa_ticket"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &challenge); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	if challenge.MFATicket == "" {
		t.Fatalf("second login body = %s", second.Body.String())
	}
	code, err = totp.GenerateCode(setup.Secret, time.Now())
	if err != nil {
		t.Fatalf("generate second TOTP: %v", err)
	}
	verified := postAdminJSON(t, router, "/auth/mfa/verify",
		map[string]string{"mfa_ticket": challenge.MFATicket, "code": code})
	assertAdminToken(t, cfg, verified, adminID.String())
}

func assertAdminToken(t *testing.T, cfg *config.Config, rec *httptest.ResponseRecorder, adminID string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("token status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Role        string `json:"role"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode token: %v", err)
	}
	claims, err := admin.ParseAccessToken(cfg.AdminJWTSecret, body.AccessToken)
	if err != nil {
		t.Fatalf("parse admin token: %v", err)
	}
	if claims.Subject != adminID || claims.Audience[0] != "nova-admin" ||
		body.ExpiresIn != 600 || body.Role != admin.RoleModerator {
		t.Fatalf("token body = %#v, audience = %v", body, claims.Audience)
	}
	if claims.ExpiresAt.Sub(claims.IssuedAt.Time) != 10*time.Minute {
		t.Fatalf("admin token ttl = %v", claims.ExpiresAt.Sub(claims.IssuedAt.Time))
	}
}

func postAdminJSON(t *testing.T, router http.Handler, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
