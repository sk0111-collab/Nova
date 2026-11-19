//go:build integration

package messaging_test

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
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/messaging"
)

func newTestRouter(t *testing.T) (http.Handler, *config.Config, *db.DB) {
	t.Helper()
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run tests via make test-integration)", err)
	}
	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		t.Fatalf("connect database: %v", err)
	}
	t.Cleanup(database.Close)

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Fatalf("parse Redis URL: %v", err)
	}
	rdb := redis.NewClient(redisOptions)
	t.Cleanup(func() { _ = rdb.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identity := auth.NewService(database, rdb, cfg, logger)
	deviceService := devices.NewService(database, devices.NoopHook{}, identity)
	service := messaging.NewService(database)
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/devices", devices.NewHandler(deviceService, identity.RequireAuth))
	router.Mount("/v1/conversations", messaging.NewHandler(service, identity.RequireAuth))
	router.Mount("/v1/messages", messaging.NewMessagesHandler(service, identity.RequireAuth))
	return router, cfg, database
}

func TestDirectConversationLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "conv-a-" + suffix + "@example.test"
	emailB := "conv-b-" + suffix + "@example.test"
	emailC := "conv-c-" + suffix + "@example.test"
	userA := seedConvUser(t, database, emailA, "conv_a_"+suffix)
	userB := seedConvUser(t, database, emailB, "conv_b_"+suffix)
	userC := seedConvUser(t, database, emailC, "conv_c_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB, userC})
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB, userC})
	})

	tokenA := convLogin(t, router, cfg, emailA)
	tokenB := convLogin(t, router, cfg, emailB)
	tokenC := convLogin(t, router, cfg, emailC)

	// Self-DM is rejected.
	self := convRequest(t, router, http.MethodPost, "/v1/conversations", tokenA,
		map[string]string{"type": "direct", "user_id": userA.String()})
	if self.Code != http.StatusBadRequest {
		t.Fatalf("self-DM status = %d (%s)", self.Code, self.Body.String())
	}

	// Creation is idempotent: the same conversation is returned both times.
	first := createDirect(t, router, tokenA, userB.String())
	second := createDirect(t, router, tokenB, userA.String())
	if first.ID != second.ID {
		t.Fatalf("direct conversation not idempotent: %s != %s", first.ID, second.ID)
	}
	if first.Type != "direct" || len(first.Members) != 2 {
		t.Fatalf("conversation shape = %#v", first)
	}
	members := map[string]bool{}
	for _, member := range first.Members {
		members[member.UserID] = true
		if member.Username == "" {
			t.Fatalf("member missing username: %#v", member)
		}
	}
	if !members[userA.String()] || !members[userB.String()] {
		t.Fatalf("unexpected members: %#v", first.Members)
	}
	var count int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(DISTINCT c.id) FROM conversations c
		JOIN conversation_members cm ON cm.conversation_id = c.id
		WHERE c.type = 'direct' AND cm.user_id = ANY($1::uuid[])`,
		[]uuid.UUID{userA, userB}).Scan(&count); err != nil {
		t.Fatalf("count conversations: %v", err)
	}
	if count != 1 {
		t.Fatalf("direct conversations = %d, want 1", count)
	}

	// Members can read it; a non-member gets 404 (BOLA).
	got := convRequest(t, router, http.MethodGet, "/v1/conversations/"+first.ID, tokenB, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("member GET status = %d (%s)", got.Code, got.Body.String())
	}
	foreignGet := convRequest(t, router, http.MethodGet, "/v1/conversations/"+first.ID, tokenC, nil)
	if foreignGet.Code != http.StatusNotFound {
		t.Fatalf("non-member GET status = %d (%s)", foreignGet.Code, foreignGet.Body.String())
	}
	malformed := convRequest(t, router, http.MethodGet, "/v1/conversations/not-a-uuid", tokenA, nil)
	if malformed.Code != http.StatusNotFound {
		t.Fatalf("malformed GET status = %d (%s)", malformed.Code, malformed.Body.String())
	}

	// List contains only the caller's conversations.
	list := convRequest(t, router, http.MethodGet, "/v1/conversations", tokenA, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d (%s)", list.Code, list.Body.String())
	}
	var page struct {
		Items      []messaging.Conversation `json:"items"`
		NextCursor *string                  `json:"next_cursor"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != first.ID || page.NextCursor != nil {
		t.Fatalf("list body = %#v", page)
	}
	otherList := convRequest(t, router, http.MethodGet, "/v1/conversations", tokenC, nil)
	var otherPage struct {
		Items []messaging.Conversation `json:"items"`
	}
	if err := json.Unmarshal(otherList.Body.Bytes(), &otherPage); err != nil {
		t.Fatalf("decode other list: %v", err)
	}
	if len(otherPage.Items) != 0 {
		t.Fatalf("non-member list = %#v", otherPage.Items)
	}

	// A blocked relationship prevents creation and does not leak existence.
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO blocks (blocker_id, blocked_id) VALUES ($1, $2)`, userB, userA); err != nil {
		t.Fatalf("insert block: %v", err)
	}
	blocked := convRequest(t, router, http.MethodPost, "/v1/conversations", tokenA,
		map[string]string{"type": "direct", "user_id": userB.String()})
	if blocked.Code != http.StatusNotFound {
		t.Fatalf("blocked DM status = %d (%s)", blocked.Code, blocked.Body.String())
	}
	if _, err := database.Pool.Exec(ctx, `
		DELETE FROM blocks WHERE blocker_id = $1 AND blocked_id = $2`, userB, userA); err != nil {
		t.Fatalf("delete block: %v", err)
	}

	// Suspended and deleted targets are unavailable.
	if _, err := database.Pool.Exec(ctx, `UPDATE users SET status = 'suspended' WHERE id = $1`, userB); err != nil {
		t.Fatalf("suspend user: %v", err)
	}
	suspended := convRequest(t, router, http.MethodPost, "/v1/conversations", tokenA,
		map[string]string{"type": "direct", "user_id": userB.String()})
	if suspended.Code != http.StatusNotFound {
		t.Fatalf("suspended target status = %d (%s)", suspended.Code, suspended.Body.String())
	}
	if _, err := database.Pool.Exec(ctx, `UPDATE users SET status = 'active' WHERE id = $1`, userB); err != nil {
		t.Fatalf("unsuspend user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `UPDATE users SET status = 'deleted' WHERE id = $1`, userB); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	deleted := convRequest(t, router, http.MethodPost, "/v1/conversations", tokenA,
		map[string]string{"type": "direct", "user_id": userB.String()})
	if deleted.Code != http.StatusNotFound {
		t.Fatalf("deleted target status = %d (%s)", deleted.Code, deleted.Body.String())
	}
}

func createDirect(t *testing.T, router http.Handler, token, targetID string) messaging.Conversation {
	t.Helper()
	rec := convRequest(t, router, http.MethodPost, "/v1/conversations", token,
		map[string]string{"type": "direct", "user_id": targetID})
	if rec.Code != http.StatusOK {
		t.Fatalf("create direct status = %d (%s)", rec.Code, rec.Body.String())
	}
	var conversation messaging.Conversation
	if err := json.Unmarshal(rec.Body.Bytes(), &conversation); err != nil {
		t.Fatalf("decode conversation: %v", err)
	}
	return conversation
}

func convLogin(t *testing.T, router http.Handler, cfg *config.Config, email string) string {
	t.Helper()
	rec := convRequest(t, router, http.MethodPost, "/v1/auth/login", "",
		map[string]string{"identifier": email, "password": "CorrectHorse9!"})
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

func convRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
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

func seedConvUser(t *testing.T, database *db.DB, email, username string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword("CorrectHorse9!")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	id := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at)
		VALUES ($1, $2, $3, now())`, id, email, username); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Conversation Test')`, id); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}
