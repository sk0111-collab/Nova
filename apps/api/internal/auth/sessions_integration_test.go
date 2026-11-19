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
)

type sessionItem struct {
	ID         string    `json:"id"`
	Client     string    `json:"client"`
	UserAgent  string    `json:"user_agent"`
	IPMasked   string    `json:"ip_masked"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	Current    bool      `json:"current"`
}

func TestSessionsListAndRevoke(t *testing.T) {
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
	email := "sessions-" + suffix + "@example.test"
	otherEmail := "sessions-other-" + suffix + "@example.test"
	password := "CorrectHorse9!"
	userID := seedLoginUser(t, database, email, "ls_"+suffix[:12], password, true)
	otherID := seedLoginUser(t, database, otherEmail, "lo_"+suffix[:12], password, true)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userID, otherID})
	})

	mobileLogin := sessionsRequest(t, router, http.MethodPost, "/v1/auth/login", "ios", "", "Nova iOS Test", map[string]string{
		"identifier": email, "password": password,
	})
	if mobileLogin.Code != http.StatusOK {
		t.Fatalf("mobile login status = %d (%s)", mobileLogin.Code, mobileLogin.Body.String())
	}
	webLogin := sessionsRequest(t, router, http.MethodPost, "/v1/auth/login", "web", "", "Nova Web Test", map[string]string{
		"identifier": email, "password": password,
	})
	if webLogin.Code != http.StatusOK {
		t.Fatalf("web login status = %d (%s)", webLogin.Code, webLogin.Body.String())
	}
	otherLogin := sessionsRequest(t, router, http.MethodPost, "/v1/auth/login", "ios", "", "Other Device", map[string]string{
		"identifier": otherEmail, "password": password,
	})
	if otherLogin.Code != http.StatusOK {
		t.Fatalf("other login status = %d (%s)", otherLogin.Code, otherLogin.Body.String())
	}

	mobileTokens := decodeSessionLogin(t, mobileLogin)
	webTokens := decodeSessionLogin(t, webLogin)
	otherTokens := decodeSessionLogin(t, otherLogin)
	currentSID := sessionIDFromToken(t, cfg, mobileTokens.AccessToken)
	webSID := sessionIDFromToken(t, cfg, webTokens.AccessToken)
	otherSID := sessionIDFromToken(t, cfg, otherTokens.AccessToken)

	// The caller sees only its own sessions, with masked IPs and a current flag.
	list := sessionsRequest(t, router, http.MethodGet, "/v1/auth/sessions", "ios", mobileTokens.AccessToken, "", nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list sessions status = %d (%s)", list.Code, list.Body.String())
	}
	var listed struct {
		Items []sessionItem `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode session list: %v", err)
	}
	if len(listed.Items) != 2 {
		t.Fatalf("session list length = %d, want 2: %#v", len(listed.Items), listed.Items)
	}
	byID := make(map[string]sessionItem, len(listed.Items))
	for _, item := range listed.Items {
		byID[item.ID] = item
	}
	currentItem, ok := byID[currentSID.String()]
	if !ok || !currentItem.Current {
		t.Fatalf("current session missing or not flagged: %#v", listed.Items)
	}
	if currentItem.Client != "ios" || currentItem.UserAgent != "Nova iOS Test" {
		t.Fatalf("current session details = %#v", currentItem)
	}
	if currentItem.IPMasked != "192.0.2.0/24" {
		t.Fatalf("masked IP = %q, want 192.0.2.0/24", currentItem.IPMasked)
	}
	if currentItem.CreatedAt.IsZero() || currentItem.LastUsedAt.IsZero() {
		t.Fatalf("session timestamps missing: %#v", currentItem)
	}
	webItem, ok := byID[webSID.String()]
	if !ok || webItem.Current || webItem.Client != "web" || webItem.UserAgent != "Nova Web Test" {
		t.Fatalf("web session missing or mismatched: %#v", listed.Items)
	}
	if _, leaked := byID[otherSID.String()]; leaked {
		t.Fatal("session list leaked another user's session")
	}

	// Subscribe before revoking so the published notification is observable.
	pubsub := rdb.Subscribe(ctx, "session_revoked")
	defer func() { _ = pubsub.Close() }()
	if _, err := pubsub.Receive(ctx); err != nil {
		t.Fatalf("subscribe to session_revoked: %v", err)
	}

	// A session belonging to another user is indistinguishable from a missing
	// one (Section 9.3).
	foreign := sessionsRequest(t, router, http.MethodDelete, "/v1/auth/sessions/"+otherSID.String(), "ios", mobileTokens.AccessToken, "", nil)
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign session delete status = %d (%s)", foreign.Code, foreign.Body.String())
	}
	assertSessionState(t, database, otherSID, false)

	malformed := sessionsRequest(t, router, http.MethodDelete, "/v1/auth/sessions/not-a-uuid", "ios", mobileTokens.AccessToken, "", nil)
	if malformed.Code != http.StatusNotFound {
		t.Fatalf("malformed session id status = %d (%s)", malformed.Code, malformed.Body.String())
	}

	// Revoking another of the caller's sessions evicts its cache entry and
	// publishes session_revoked.
	revoked := sessionsRequest(t, router, http.MethodDelete, "/v1/auth/sessions/"+webSID.String(), "ios", mobileTokens.AccessToken, "", nil)
	if revoked.Code != http.StatusNoContent {
		t.Fatalf("revoke session status = %d (%s)", revoked.Code, revoked.Body.String())
	}
	assertSessionState(t, database, webSID, true)
	if _, err := rdb.Get(ctx, "sess:"+webSID.String()).Result(); !errors.Is(err, redis.Nil) {
		t.Fatalf("revoked session cache entry still present: %v", err)
	}
	msgCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	msg, err := pubsub.ReceiveMessage(msgCtx)
	if err != nil {
		t.Fatalf("receive session_revoked: %v", err)
	}
	if msg.Payload != webSID.String() {
		t.Fatalf("session_revoked payload = %q, want %q", msg.Payload, webSID)
	}
	denied := sessionsRequest(t, router, http.MethodGet, "/v1/auth/sessions", "ios", webTokens.AccessToken, "", nil)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session access status = %d (%s)", denied.Code, denied.Body.String())
	}

	// Revoking the current session immediately invalidates its access token.
	revokeCurrent := sessionsRequest(t, router, http.MethodDelete, "/v1/auth/sessions/"+currentSID.String(), "ios", mobileTokens.AccessToken, "", nil)
	if revokeCurrent.Code != http.StatusNoContent {
		t.Fatalf("revoke current session status = %d (%s)", revokeCurrent.Code, revokeCurrent.Body.String())
	}
	afterCurrent := sessionsRequest(t, router, http.MethodGet, "/v1/auth/sessions", "ios", mobileTokens.AccessToken, "", nil)
	if afterCurrent.Code != http.StatusUnauthorized {
		t.Fatalf("post-revoke access status = %d (%s)", afterCurrent.Code, afterCurrent.Body.String())
	}
}

func decodeSessionLogin(t *testing.T, rec *httptest.ResponseRecorder) loginResponse {
	t.Helper()
	var tokens loginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if tokens.AccessToken == "" {
		t.Fatal("login returned no access token")
	}
	return tokens
}

func sessionIDFromToken(t *testing.T, cfg *config.Config, accessToken string) uuid.UUID {
	t.Helper()
	claims, err := auth.ParseAccessToken(cfg.JWTSecret, accessToken)
	if err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	id, err := uuid.Parse(claims.SID)
	if err != nil {
		t.Fatalf("access token sid is not a UUID: %v", err)
	}
	return id
}

func sessionsRequest(t *testing.T, router http.Handler, method, path, client, token, userAgent string, body any) *httptest.ResponseRecorder {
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
	req.Header.Set("X-Nova-Client", client)
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
