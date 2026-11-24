//go:build integration

package users_test

import (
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

func TestProfileVisibilityAndAvatars(t *testing.T) {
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
	blob := newFakeAvatarBlob()
	profiles := users.NewService(database, identity, blob)
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/users", users.NewHandler(profiles, identity.RequireAuth))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	aliceEmail := "pa-" + suffix + "@example.test"
	bobEmail := "pb-" + suffix + "@example.test"
	aliceUsername := "pa_" + suffix[:12]
	bobUsername := "pb_" + suffix[:12]
	password := "CorrectHorse9!"
	aliceID := seedMeUser(t, database, aliceEmail, aliceUsername, password)
	bobID := seedMeUser(t, database, bobEmail, bobUsername, password)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM blocks WHERE blocker_id IN ($1,$2) OR blocked_id IN ($1,$2)`, aliceID, bobID)
		_, _ = database.Pool.Exec(ctx, `DELETE FROM follows WHERE follower_id IN ($1,$2) OR followee_id IN ($1,$2)`, aliceID, bobID)
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id IN ($1,$2)`, aliceID, bobID)
	})
	aliceToken := loginToken(t, router, aliceEmail, password)
	bobToken := loginToken(t, router, bobEmail, password)

	// A public profile exposes profile fields but never private account data.
	public := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/by-username/"+aliceUsername, nil, bobToken, "ios"))
	requireKeys(t, public, "id", "username", "display_name", "bio", "avatar_url",
		"visibility", "counts", "created_at", "follow_status")
	if public["follow_status"] != "none" || public["visibility"] != "public" || public["id"] != aliceID.String() {
		t.Fatalf("public profile = %#v", public)
	}
	byID := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/"+aliceID.String(), nil, bobToken, "ios"))
	if byID["id"] != aliceID.String() || byID["follow_status"] != "none" {
		t.Fatalf("profile by id = %#v", byID)
	}

	self := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/"+bobID.String(), nil, bobToken, "ios"))
	if self["follow_status"] != "self" {
		t.Fatalf("self follow_status = %#v", self["follow_status"])
	}
	aliceSelf := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/"+aliceID.String(), nil, aliceToken, "ios"))
	if aliceSelf["follow_status"] != "self" {
		t.Fatalf("alice self follow_status = %#v", aliceSelf["follow_status"])
	}

	// A private profile exposes only the exact minimal shape until accepted.
	if _, err := database.Pool.Exec(ctx, `UPDATE users SET visibility = 'private' WHERE id = $1`, aliceID); err != nil {
		t.Fatalf("make alice private: %v", err)
	}
	minimal := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/by-username/"+aliceUsername, nil, bobToken, "ios"))
	requireKeys(t, minimal, "id", "username", "display_name", "avatar_url", "visibility", "follow_status")
	if minimal["visibility"] != "private" || minimal["follow_status"] != "none" {
		t.Fatalf("minimal private profile = %#v", minimal)
	}

	insertFollow(t, database, bobID, aliceID, "pending")
	pending := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/"+aliceID.String(), nil, bobToken, "ios"))
	requireKeys(t, pending, "id", "username", "display_name", "avatar_url", "visibility", "follow_status")
	if pending["follow_status"] != "pending" {
		t.Fatalf("pending follow_status = %#v", pending["follow_status"])
	}

	updateFollow(t, database, bobID, aliceID, "accepted")
	accepted := decodeObject(t, usersRequest(t, router, http.MethodGet,
		"/v1/users/"+aliceID.String(), nil, bobToken, "ios"))
	requireKeys(t, accepted, "id", "username", "display_name", "bio", "avatar_url",
		"visibility", "counts", "created_at", "follow_status")
	if accepted["follow_status"] != "accepted" {
		t.Fatalf("accepted follow_status = %#v", accepted["follow_status"])
	}
	deleteFollow(t, database, bobID, aliceID)

	// Blocking hides the profile in either direction (Section 9.3).
	insertBlock(t, database, aliceID, bobID)
	if rec := usersRequest(t, router, http.MethodGet, "/v1/users/"+aliceID.String(), nil, bobToken, "ios"); rec.Code != http.StatusNotFound {
		t.Fatalf("blocked profile status = %d (%s)", rec.Code, rec.Body.String())
	}
	deleteBlock(t, database, aliceID, bobID)
	insertBlock(t, database, bobID, aliceID)
	if rec := usersRequest(t, router, http.MethodGet, "/v1/users/"+aliceID.String(), nil, bobToken, "ios"); rec.Code != http.StatusNotFound {
		t.Fatalf("blocking caller profile status = %d (%s)", rec.Code, rec.Body.String())
	}
	deleteBlock(t, database, bobID, aliceID)

	// Avatar upload is scoped to the caller and confirm validates the object.
	if rec := usersRequest(t, router, http.MethodPost, "/v1/users/me/avatar", nil, "", "ios"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated avatar status = %d", rec.Code)
	}
	uploadRec := usersRequest(t, router, http.MethodPost, "/v1/users/me/avatar", map[string]any{
		"content_type": "image/png", "size": 1024,
	}, bobToken, "ios")
	if uploadRec.Code != http.StatusOK {
		t.Fatalf("avatar upload status = %d (%s)", uploadRec.Code, uploadRec.Body.String())
	}
	var upload struct {
		UploadURL  string `json:"upload_url"`
		StorageKey string `json:"storage_key"`
	}
	if err := json.Unmarshal(uploadRec.Body.Bytes(), &upload); err != nil {
		t.Fatalf("decode avatar upload: %v", err)
	}
	if upload.UploadURL == "" || !strings.HasPrefix(upload.StorageKey, "avatars/"+bobID.String()+"/") {
		t.Fatalf("avatar upload = %#v", upload)
	}
	if _, err := database.Pool.Exec(ctx, `UPDATE user_profiles SET avatar_key = NULL WHERE user_id = $1`, bobID); err != nil {
		t.Fatalf("reset avatar: %v", err)
	}
	confirmRec := usersRequest(t, router, http.MethodPost, "/v1/users/me/avatar/confirm",
		map[string]string{"storage_key": upload.StorageKey}, bobToken, "ios")
	if confirmRec.Code != http.StatusOK {
		t.Fatalf("avatar confirm status = %d (%s)", confirmRec.Code, confirmRec.Body.String())
	}
	confirmed := decodeObject(t, confirmRec)
	if confirmed["avatar_key"] != upload.StorageKey || confirmed["avatar_url"] != blob.PublicURL(upload.StorageKey) {
		t.Fatalf("confirmed avatar = %#v", confirmed)
	}

	// BOLA: another user's key and missing/invalid objects are rejected.
	foreignKey := "avatars/" + aliceID.String() + "/" + uuid.NewString()
	if rec := usersRequest(t, router, http.MethodPost, "/v1/users/me/avatar/confirm",
		map[string]string{"storage_key": foreignKey}, bobToken, "ios"); rec.Code != http.StatusBadRequest {
		t.Fatalf("foreign avatar key status = %d (%s)", rec.Code, rec.Body.String())
	}
	missingKey := "avatars/" + bobID.String() + "/" + uuid.NewString()
	if rec := usersRequest(t, router, http.MethodPost, "/v1/users/me/avatar/confirm",
		map[string]string{"storage_key": missingKey}, bobToken, "ios"); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing avatar object status = %d (%s)", rec.Code, rec.Body.String())
	}
	invalid := []map[string]any{
		{"content_type": "text/plain", "size": 1024},
		{"content_type": "image/png", "size": (5 << 20) + 1},
	}
	for _, body := range invalid {
		if rec := usersRequest(t, router, http.MethodPost, "/v1/users/me/avatar", body, bobToken, "ios"); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid avatar %v status = %d (%s)", body, rec.Code, rec.Body.String())
		}
	}
}

func loginToken(t *testing.T, router http.Handler, email, password string) string {
	t.Helper()
	rec := usersRequest(t, router, http.MethodPost, "/v1/auth/login", map[string]string{
		"identifier": email, "password": password,
	}, "", "ios")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", rec.Code, rec.Body.String())
	}
	var tokens struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if tokens.AccessToken == "" {
		t.Fatal("login returned no access token")
	}
	return tokens.AccessToken
}

func decodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &object); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	return object
}

func requireKeys(t *testing.T, object map[string]any, keys ...string) {
	t.Helper()
	if len(object) != len(keys) {
		t.Fatalf("response keys = %#v, want %#v", object, keys)
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			t.Fatalf("response missing %q: %#v", key, object)
		}
	}
}

func insertFollow(t *testing.T, database *db.DB, follower, followee uuid.UUID, status string) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		INSERT INTO follows (follower_id, followee_id, status) VALUES ($1, $2, $3)`, follower, followee, status); err != nil {
		t.Fatalf("insert follow: %v", err)
	}
}

func updateFollow(t *testing.T, database *db.DB, follower, followee uuid.UUID, status string) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		UPDATE follows SET status = $3 WHERE follower_id = $1 AND followee_id = $2`, follower, followee, status); err != nil {
		t.Fatalf("update follow: %v", err)
	}
}

func deleteFollow(t *testing.T, database *db.DB, follower, followee uuid.UUID) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		DELETE FROM follows WHERE follower_id = $1 AND followee_id = $2`, follower, followee); err != nil {
		t.Fatalf("delete follow: %v", err)
	}
}

func insertBlock(t *testing.T, database *db.DB, blocker, blocked uuid.UUID) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		INSERT INTO blocks (blocker_id, blocked_id) VALUES ($1, $2)`, blocker, blocked); err != nil {
		t.Fatalf("insert block: %v", err)
	}
}

func deleteBlock(t *testing.T, database *db.DB, blocker, blocked uuid.UUID) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		DELETE FROM blocks WHERE blocker_id = $1 AND blocked_id = $2`, blocker, blocked); err != nil {
		t.Fatalf("delete block: %v", err)
	}
}
