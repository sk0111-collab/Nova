//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/nova/nova/apps/api/internal/realtime"
)

type loginResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	User         struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
}

type authErrorResponse struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Details map[string]string `json:"details"`
	} `json:"error"`
}

func TestLoginRefreshRotationAndLogout(t *testing.T) {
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
	verifiedEmail := "login-" + suffix + "@example.test"
	unverifiedEmail := "unverified-" + suffix + "@example.test"
	password := "CorrectHorse9!"
	verifiedID := seedLoginUser(t, database, verifiedEmail, "lv_"+suffix[:12], password, true)
	unverifiedID := seedLoginUser(t, database, unverifiedEmail, "lu_"+suffix[:12], password, false)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{verifiedID, unverifiedID})
	})

	// Unverified accounts get a specific 403 reason; every credential failure
	// is an identical 401.
	unverified := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", map[string]string{
		"identifier": unverifiedEmail, "password": password,
	}, nil)
	if unverified.Code != http.StatusForbidden {
		t.Fatalf("unverified login status = %d (%s)", unverified.Code, unverified.Body.String())
	}
	var unverifiedErr authErrorResponse
	if err := json.Unmarshal(unverified.Body.Bytes(), &unverifiedErr); err != nil {
		t.Fatalf("decode unverified error: %v", err)
	}
	if unverifiedErr.Error.Code != "forbidden" || unverifiedErr.Error.Details["reason"] != "email_unverified" {
		t.Fatalf("unverified error = %#v", unverifiedErr)
	}
	for _, creds := range []map[string]string{
		{"identifier": "nobody-" + suffix + "@example.test", "password": password},
		{"identifier": verifiedEmail, "password": "WrongHorse9!"},
	} {
		rec := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", creds, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad credentials status = %d (%s)", rec.Code, rec.Body.String())
		}
	}

	// Web login: the refresh token is only in the cookie, never in JSON.
	webLogin := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", map[string]string{
		"identifier": verifiedEmail, "password": password,
	}, nil)
	if webLogin.Code != http.StatusOK {
		t.Fatalf("web login status = %d (%s)", webLogin.Code, webLogin.Body.String())
	}
	var webTokens loginResponse
	if err := json.Unmarshal(webLogin.Body.Bytes(), &webTokens); err != nil {
		t.Fatalf("decode web login: %v", err)
	}
	if webTokens.AccessToken == "" || webTokens.ExpiresIn != 900 {
		t.Fatalf("web tokens = %#v", webTokens)
	}
	if webTokens.RefreshToken != "" {
		t.Fatal("web login leaked the refresh token into JSON")
	}
	if webTokens.User.ID != verifiedID.String() {
		t.Fatalf("web login user id = %q, want %q", webTokens.User.ID, verifiedID)
	}
	webCookie := refreshCookie(t, webLogin)
	assertSecureRefreshCookie(t, webCookie)

	// Mobile login: the refresh token is JSON-only and stored by the client.
	mobileLogin := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "ios", map[string]string{
		"identifier": verifiedEmail, "password": password,
	}, nil)
	if mobileLogin.Code != http.StatusOK {
		t.Fatalf("mobile login status = %d (%s)", mobileLogin.Code, mobileLogin.Body.String())
	}
	var mobileTokens loginResponse
	if err := json.Unmarshal(mobileLogin.Body.Bytes(), &mobileTokens); err != nil {
		t.Fatalf("decode mobile login: %v", err)
	}
	if mobileTokens.RefreshToken == "" {
		t.Fatal("mobile login did not return a refresh token")
	}
	if len(mobileLogin.Result().Cookies()) != 0 {
		t.Fatal("mobile login must not set a refresh cookie")
	}
	claims, err := auth.ParseAccessToken(cfg.JWTSecret, mobileTokens.AccessToken)
	if err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	oldSessionID, err := uuid.Parse(claims.SID)
	if err != nil {
		t.Fatalf("access token sid is not a UUID: %v", err)
	}
	var familyID uuid.UUID
	if err := database.Pool.QueryRow(ctx, `SELECT family_id FROM sessions WHERE id = $1`, oldSessionID).Scan(&familyID); err != nil {
		t.Fatalf("query session family: %v", err)
	}

	// Rotation issues a new token pair in the same family and revokes the old
	// session row.
	rotated := doAuthRequest(t, router, http.MethodPost, "/v1/auth/refresh", "ios", map[string]string{
		"refresh_token": mobileTokens.RefreshToken,
	}, nil)
	if rotated.Code != http.StatusOK {
		t.Fatalf("refresh status = %d (%s)", rotated.Code, rotated.Body.String())
	}
	var rotatedTokens loginResponse
	if err := json.Unmarshal(rotated.Body.Bytes(), &rotatedTokens); err != nil {
		t.Fatalf("decode refresh: %v", err)
	}
	if rotatedTokens.RefreshToken == "" || rotatedTokens.RefreshToken == mobileTokens.RefreshToken {
		t.Fatal("refresh did not rotate the refresh token")
	}
	rotatedClaims, err := auth.ParseAccessToken(cfg.JWTSecret, rotatedTokens.AccessToken)
	if err != nil {
		t.Fatalf("parse rotated access token: %v", err)
	}
	newSessionID, err := uuid.Parse(rotatedClaims.SID)
	if err != nil {
		t.Fatalf("rotated sid is not a UUID: %v", err)
	}
	if newSessionID == oldSessionID {
		t.Fatal("refresh reused the same session id")
	}
	var newFamilyID uuid.UUID
	if err := database.Pool.QueryRow(ctx, `SELECT family_id FROM sessions WHERE id = $1`, newSessionID).Scan(&newFamilyID); err != nil {
		t.Fatalf("query rotated family: %v", err)
	}
	if newFamilyID != familyID {
		t.Fatalf("rotated family = %s, want %s", newFamilyID, familyID)
	}
	assertSessionState(t, database, oldSessionID, true)
	assertSessionState(t, database, newSessionID, false)

	// Replaying the revoked token revokes every session in the family.
	reuse := doAuthRequest(t, router, http.MethodPost, "/v1/auth/refresh", "ios", map[string]string{
		"refresh_token": mobileTokens.RefreshToken,
	}, nil)
	if reuse.Code != http.StatusUnauthorized {
		t.Fatalf("reuse status = %d (%s)", reuse.Code, reuse.Body.String())
	}
	assertSessionState(t, database, newSessionID, true)
	var active int
	if err := database.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE family_id = $1 AND revoked_at IS NULL`, familyID).Scan(&active); err != nil {
		t.Fatalf("count active family sessions: %v", err)
	}
	if active != 0 {
		t.Fatalf("%d active sessions remain in a revoked family", active)
	}

	// A revoked session is rejected on the next authenticated call.
	revokedCall := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/logout", "ios", nil, rotatedTokens.AccessToken)
	if revokedCall.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session call status = %d (%s)", revokedCall.Code, revokedCall.Body.String())
	}

	// Web refresh reads the cookie and issues a replacement cookie.
	webRefresh := doAuthRequest(t, router, http.MethodPost, "/v1/auth/refresh", "web", map[string]any{}, []*http.Cookie{webCookie})
	if webRefresh.Code != http.StatusOK {
		t.Fatalf("web refresh status = %d (%s)", webRefresh.Code, webRefresh.Body.String())
	}
	var webRefreshed loginResponse
	if err := json.Unmarshal(webRefresh.Body.Bytes(), &webRefreshed); err != nil {
		t.Fatalf("decode web refresh: %v", err)
	}
	if webRefreshed.RefreshToken != "" {
		t.Fatal("web refresh leaked the refresh token into JSON")
	}
	if next := refreshCookie(t, webRefresh); next.Value == webCookie.Value {
		t.Fatal("web refresh did not rotate the cookie")
	} else {
		assertSecureRefreshCookie(t, next)
	}

	// Logout revokes the session and rejects its access token afterwards.
	freshLogin := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "ios", map[string]string{
		"identifier": verifiedEmail, "password": password,
	}, nil)
	if freshLogin.Code != http.StatusOK {
		t.Fatalf("fresh login status = %d (%s)", freshLogin.Code, freshLogin.Body.String())
	}
	var freshTokens loginResponse
	if err := json.Unmarshal(freshLogin.Body.Bytes(), &freshTokens); err != nil {
		t.Fatalf("decode fresh login: %v", err)
	}
	logout := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/logout", "ios", nil, freshTokens.AccessToken)
	if logout.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d (%s)", logout.Code, logout.Body.String())
	}
	afterLogout := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/logout", "ios", nil, freshTokens.AccessToken)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("post-logout call status = %d (%s)", afterLogout.Code, afterLogout.Body.String())
	}
}

// TestRefreshRotationKeepsDeviceTicketsValid proves a silent refresh carries
// device bindings to the rotated session. The old session is revoked while the
// device can still mint a realtime ticket with the replacement session
// (Sections 8.1 and 10.1).
func TestRefreshRotationKeepsDeviceTicketsValid(t *testing.T) {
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
	service := auth.NewService(database, rdb, cfg, logger)
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(service))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	email := "refresh-device-" + suffix + "@example.test"
	password := "CorrectHorse9!"
	userID := seedLoginUser(t, database, email, "rd_"+suffix[:12], password, true)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	login := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", map[string]string{
		"identifier": email, "password": password,
	}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", login.Code, login.Body.String())
	}
	var tokens loginResponse
	if err := json.Unmarshal(login.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	loginClaims, err := auth.ParseAccessToken(cfg.JWTSecret, tokens.AccessToken)
	if err != nil {
		t.Fatalf("parse login access token: %v", err)
	}
	oldSessionID, err := uuid.Parse(loginClaims.SID)
	if err != nil {
		t.Fatalf("login sid is not a UUID: %v", err)
	}

	deviceID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO devices (id, user_id, session_id, name, platform, registration_id,
			identity_key, signed_prekey_id, signed_prekey, signed_prekey_sig)
		VALUES ($1, $2, $3, 'Web', 'web', 1, $4, 1, $4, $4)`,
		deviceID, userID, oldSessionID, []byte{1, 2, 3}); err != nil {
		t.Fatalf("insert bound device: %v", err)
	}

	cookie := refreshCookie(t, login)
	rotated := doAuthRequest(t, router, http.MethodPost, "/v1/auth/refresh", "web", map[string]any{}, []*http.Cookie{cookie})
	if rotated.Code != http.StatusOK {
		t.Fatalf("refresh status = %d (%s)", rotated.Code, rotated.Body.String())
	}
	var rotatedTokens loginResponse
	if err := json.Unmarshal(rotated.Body.Bytes(), &rotatedTokens); err != nil {
		t.Fatalf("decode refresh: %v", err)
	}
	rotatedClaims, err := auth.ParseAccessToken(cfg.JWTSecret, rotatedTokens.AccessToken)
	if err != nil {
		t.Fatalf("parse rotated access token: %v", err)
	}
	newSessionID, err := uuid.Parse(rotatedClaims.SID)
	if err != nil {
		t.Fatalf("rotated sid is not a UUID: %v", err)
	}
	if newSessionID == oldSessionID {
		t.Fatal("refresh reused the same session id")
	}
	assertSessionState(t, database, oldSessionID, true)
	assertSessionState(t, database, newSessionID, false)

	var boundSession uuid.UUID
	if err := database.Pool.QueryRow(ctx, `SELECT session_id FROM devices WHERE id = $1`, deviceID).Scan(&boundSession); err != nil {
		t.Fatalf("query device session: %v", err)
	}
	if boundSession != newSessionID {
		t.Fatalf("device session = %s, want rotated session %s", boundSession, newSessionID)
	}

	tickets := realtime.NewServer(database, rdb, logger, nil)
	if _, _, err := tickets.CreateTicket(ctx, userID.String(), oldSessionID.String(), deviceID.String()); !errors.Is(err, realtime.ErrSessionMismatch) {
		t.Fatalf("old-session ticket error = %v, want ErrSessionMismatch", err)
	}
	ticket, ttl, err := tickets.CreateTicket(ctx, userID.String(), newSessionID.String(), deviceID.String())
	if err != nil || ticket == "" || ttl != int(realtime.TicketTTL/time.Second) {
		t.Fatalf("rotated-session ticket = %q, ttl = %d, err = %v", ticket, ttl, err)
	}
}

func seedLoginUser(t *testing.T, database *db.DB, email, username, password string, verified bool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	userID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at)
		VALUES ($1, $2, $3, CASE WHEN $4 THEN now() ELSE NULL END)`,
		userID, email, username, verified); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, $2)`, userID, "Login Test"); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, userID, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return userID
}

func doAuthRequest(t *testing.T, router http.Handler, method, path, client string, body any, cookies []*http.Cookie) *httptest.ResponseRecorder {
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
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func authenticatedRequest(t *testing.T, router http.Handler, method, path, client string, body any, accessToken string) *httptest.ResponseRecorder {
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
	req.Header.Set("Authorization", "Bearer "+accessToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func refreshCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "nova_rt" {
			if cookie.Value == "" {
				t.Fatal("nova_rt cookie has an empty value")
			}
			return cookie
		}
	}
	t.Fatal("response has no nova_rt cookie")
	return nil
}

func assertSecureRefreshCookie(t *testing.T, cookie *http.Cookie) {
	t.Helper()
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/v1/auth" {
		t.Fatalf("insecure refresh cookie attributes: %#v", cookie)
	}
}

func assertSessionState(t *testing.T, database *db.DB, sessionID uuid.UUID, revoked bool) {
	t.Helper()
	var isRevoked bool
	err := database.Pool.QueryRow(context.Background(), `SELECT revoked_at IS NOT NULL FROM sessions WHERE id = $1`, sessionID).Scan(&isRevoked)
	if err != nil {
		t.Fatalf("query session %s: %v", sessionID, err)
	}
	if isRevoked != revoked {
		t.Fatalf("session %s revoked = %t, want %t", sessionID, isRevoked, revoked)
	}
}
