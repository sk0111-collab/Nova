//go:build integration

package users_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/users"
)

// followsEnv wires the router and database shared by the follow, follow
// request, and block tests from Section 8.2.
type followsEnv struct {
	router   http.Handler
	database *db.DB
}

// newFollowsEnv builds the full /v1 router (auth, users, follow-requests, and
// blocks) against the real integration database and Redis.
func newFollowsEnv(t *testing.T) followsEnv {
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
	t.Cleanup(func() { database.Close() })

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Fatalf("parse Redis URL: %v", err)
	}
	rdb := redis.NewClient(redisOptions)
	t.Cleanup(func() { _ = rdb.Close() })

	identity := auth.NewService(database, rdb, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	profiles := users.NewService(database, identity, newFakeAvatarBlob())
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/users", users.NewHandler(profiles, identity.RequireAuth))
	router.Mount("/v1/follow-requests", users.NewFollowRequestsHandler(profiles, identity.RequireAuth))
	router.Mount("/v1/blocks", users.NewBlocksHandler(profiles, identity.RequireAuth))
	return followsEnv{router: router, database: database}
}

// followsActor is one seeded account carrying its access token.
type followsActor struct {
	id       uuid.UUID
	username string
	token    string
}

// seedFollowsActor creates a unique active user, registers cleanup for its
// follows/blocks/users rows, and logs in to obtain an access token.
func seedFollowsActor(t *testing.T, env followsEnv, tag string) followsActor {
	t.Helper()
	ctx := context.Background()
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	email := tag + "-" + suffix + "@example.test"
	username := tag + "_" + suffix[:12]
	password := "CorrectHorse9!"
	id := seedMeUser(t, env.database, email, username, password)
	t.Cleanup(func() {
		_, _ = env.database.Pool.Exec(ctx, `DELETE FROM blocks WHERE blocker_id = $1 OR blocked_id = $1`, id)
		_, _ = env.database.Pool.Exec(ctx, `DELETE FROM follows WHERE follower_id = $1 OR followee_id = $1`, id)
		_, _ = env.database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	})
	return followsActor{
		id:       id,
		username: username,
		token:    loginToken(t, env.router, email, password),
	}
}

// setUserVisibility flips a seeded account between public and private so the
// pending/accepted follow split can be exercised end to end.
func setUserVisibility(t *testing.T, env followsEnv, id uuid.UUID, visibility string) {
	t.Helper()
	if _, err := env.database.Pool.Exec(context.Background(), `
		UPDATE users SET visibility = $1 WHERE id = $2`, visibility, id); err != nil {
		t.Fatalf("set visibility: %v", err)
	}
}

func requireResponseStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, status, rec.Body.String())
	}
}

// requireErrorEnvelope asserts both the HTTP status and the Section 7.2
// error code of a non-2xx response.
func requireErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	requireResponseStatus(t, rec, status)
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error envelope: %v (%s)", err, rec.Body.String())
	}
	if payload.Error.Code != code {
		t.Fatalf("error code = %q, want %q (%s)", payload.Error.Code, code, rec.Body.String())
	}
}

// decodeFollowsItems decodes a 200 {"items":[...]} list response.
func decodeFollowsItems(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	requireResponseStatus(t, rec, http.StatusOK)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode list: %v (%s)", err, rec.Body.String())
	}
	itemsJSON, ok := raw["items"]
	if !ok {
		t.Fatalf("list response missing items: %s", rec.Body.String())
	}
	var items []map[string]any
	if err := json.Unmarshal(itemsJSON, &items); err != nil {
		t.Fatalf("decode items: %v (%s)", err, rec.Body.String())
	}
	if items == nil {
		items = []map[string]any{}
	}
	return items
}

// followStatusInDB reports the stored follow row (status, present).
func followStatusInDB(t *testing.T, database *db.DB, follower, followee uuid.UUID) (string, bool) {
	t.Helper()
	var status string
	err := database.Pool.QueryRow(context.Background(), `
		SELECT status FROM follows WHERE follower_id = $1 AND followee_id = $2`,
		follower, followee).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("query follow row: %v", err)
	}
	return status, true
}

// followCountInDB counts follow rows between the two accounts in either
// direction; blocking must remove both.
func followCountInDB(t *testing.T, database *db.DB, a, b uuid.UUID) int {
	t.Helper()
	var count int
	if err := database.Pool.QueryRow(context.Background(), `
		SELECT count(*) FROM follows
		WHERE (follower_id = $1 AND followee_id = $2) OR (follower_id = $2 AND followee_id = $1)`,
		a, b).Scan(&count); err != nil {
		t.Fatalf("count follows: %v", err)
	}
	return count
}

// blockCountInDB counts the block row where the first account blocked the
// second.
func blockCountInDB(t *testing.T, database *db.DB, blocker, blocked uuid.UUID) int {
	t.Helper()
	var count int
	if err := database.Pool.QueryRow(context.Background(), `
		SELECT count(*) FROM blocks WHERE blocker_id = $1 AND blocked_id = $2`,
		blocker, blocked).Scan(&count); err != nil {
		t.Fatalf("count blocks: %v", err)
	}
	return count
}

func followBody() map[string]any {
	return map[string]any{}
}

func TestFollowPublicUserAccepted(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	target := seedFollowsActor(t, env, "fol_pub_a")
	follower := seedFollowsActor(t, env, "fol_pub_b")

	// Following a public account is accepted immediately (Section 8.2).
	created := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), follower.token, "ios")
	requireResponseStatus(t, created, http.StatusOK)
	body := decodeObject(t, created)
	requireKeys(t, body, "follow_status")
	if body["follow_status"] != "accepted" {
		t.Fatalf("follow_status = %#v, want accepted", body["follow_status"])
	}

	// Repeating the follow is idempotent: same answer, still a single row.
	repeated := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), follower.token, "ios")
	requireResponseStatus(t, repeated, http.StatusOK)
	repeatBody := decodeObject(t, repeated)
	requireKeys(t, repeatBody, "follow_status")
	if repeatBody["follow_status"] != "accepted" {
		t.Fatalf("repeated follow_status = %#v, want accepted", repeatBody["follow_status"])
	}
	if count := followCountInDB(t, env.database, follower.id, target.id); count != 1 {
		t.Fatalf("follow rows = %d, want 1", count)
	}
	if status, ok := followStatusInDB(t, env.database, follower.id, target.id); !ok || status != "accepted" {
		t.Fatalf("follow row = (%q, %t), want accepted", status, ok)
	}

	// The follower's profile read reports the accepted relationship.
	profile := decodeObject(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+target.id.String(), nil, follower.token, "ios"))
	if profile["follow_status"] != "accepted" {
		t.Fatalf("profile follow_status = %#v, want accepted", profile["follow_status"])
	}
}

func TestFollowPrivateTargetPendingFlow(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	target := seedFollowsActor(t, env, "fol_pri_a")
	requester := seedFollowsActor(t, env, "fol_pri_b")
	bystander := seedFollowsActor(t, env, "fol_pri_c")
	setUserVisibility(t, env, target.id, "private")

	// A private target yields a pending request rather than an accepted follow.
	created := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), requester.token, "ios")
	requireResponseStatus(t, created, http.StatusOK)
	body := decodeObject(t, created)
	requireKeys(t, body, "follow_status")
	if body["follow_status"] != "pending" {
		t.Fatalf("follow_status = %#v, want pending", body["follow_status"])
	}
	if status, ok := followStatusInDB(t, env.database, requester.id, target.id); !ok || status != "pending" {
		t.Fatalf("follow row = (%q, %t), want pending", status, ok)
	}

	// Re-following while the request is pending keeps returning the current
	// status and never creates a second row.
	repeated := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), requester.token, "ios")
	requireResponseStatus(t, repeated, http.StatusOK)
	repeatBody := decodeObject(t, repeated)
	requireKeys(t, repeatBody, "follow_status")
	if repeatBody["follow_status"] != "pending" {
		t.Fatalf("repeated follow_status = %#v, want pending", repeatBody["follow_status"])
	}
	if count := followCountInDB(t, env.database, requester.id, target.id); count != 1 {
		t.Fatalf("follow rows = %d, want 1", count)
	}

	// The requester only sees the minimal private profile shape.
	minimal := decodeObject(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+target.id.String(), nil, requester.token, "ios"))
	requireKeys(t, minimal, "id", "username", "display_name", "avatar_url", "visibility", "follow_status")
	if minimal["follow_status"] != "pending" || minimal["visibility"] != "private" {
		t.Fatalf("minimal profile = %#v", minimal)
	}

	// The target sees exactly one incoming request with the documented shape.
	requests := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/follow-requests", nil, target.token, "ios"))
	if len(requests) != 1 {
		t.Fatalf("follow requests = %#v, want one", requests)
	}
	item := requests[0]
	requireKeys(t, item, "follower_id", "username", "display_name", "avatar_url", "created_at")
	if item["follower_id"] != requester.id.String() || item["username"] != requester.username {
		t.Fatalf("request item = %#v", item)
	}
	if item["display_name"] != "Initial Name" {
		t.Fatalf("request display_name = %#v", item["display_name"])
	}
	if item["created_at"] == "" {
		t.Fatalf("request created_at missing: %#v", item)
	}

	// Requests are scoped to the target: bystanders see an empty list.
	bystanderRequests := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/follow-requests", nil, bystander.token, "ios"))
	if len(bystanderRequests) != 0 {
		t.Fatalf("bystander follow requests = %#v, want none", bystanderRequests)
	}

	// Accepting promotes the relationship to accepted.
	accepted := usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/accept", followBody(), target.token, "ios")
	requireResponseStatus(t, accepted, http.StatusOK)
	acceptBody := decodeObject(t, accepted)
	requireKeys(t, acceptBody, "follow_status")
	if acceptBody["follow_status"] != "accepted" {
		t.Fatalf("accept follow_status = %#v, want accepted", acceptBody["follow_status"])
	}
	if status, ok := followStatusInDB(t, env.database, requester.id, target.id); !ok || status != "accepted" {
		t.Fatalf("follow row after accept = (%q, %t), want accepted", status, ok)
	}

	// The accepted request disappears from the incoming list.
	remaining := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/follow-requests", nil, target.token, "ios"))
	if len(remaining) != 0 {
		t.Fatalf("follow requests after accept = %#v, want none", remaining)
	}

	// A non-pending request can no longer be acted on (404, never 409).
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/accept", followBody(), target.token, "ios"),
		http.StatusNotFound, "not_found")
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/reject", followBody(), target.token, "ios"),
		http.StatusNotFound, "not_found")

	// The requester now reads the full private profile.
	full := decodeObject(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+target.id.String(), nil, requester.token, "ios"))
	requireKeys(t, full, "id", "username", "display_name", "bio", "avatar_url",
		"visibility", "counts", "created_at", "follow_status")
	if full["follow_status"] != "accepted" || full["visibility"] != "private" {
		t.Fatalf("accepted profile = %#v", full)
	}
}

func TestRejectFollowRequest(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	target := seedFollowsActor(t, env, "fol_rej_a")
	requester := seedFollowsActor(t, env, "fol_rej_b")
	setUserVisibility(t, env, target.id, "private")

	created := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), requester.token, "ios")
	requireResponseStatus(t, created, http.StatusOK)

	// Rejecting removes the request from the incoming list and the database.
	rejected := usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/reject", followBody(), target.token, "ios")
	requireResponseStatus(t, rejected, http.StatusNoContent)
	if count := followCountInDB(t, env.database, requester.id, target.id); count != 0 {
		t.Fatalf("follow rows after reject = %d, want 0", count)
	}
	if requests := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/follow-requests", nil, target.token, "ios")); len(requests) != 0 {
		t.Fatalf("follow requests after reject = %#v, want none", requests)
	}

	// The rejected request is gone: repeating accept or reject is a 404.
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/accept", followBody(), target.token, "ios"),
		http.StatusNotFound, "not_found")
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/reject", followBody(), target.token, "ios"),
		http.StatusNotFound, "not_found")

	// Following again creates a brand new pending request.
	again := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), requester.token, "ios")
	requireResponseStatus(t, again, http.StatusOK)
	againBody := decodeObject(t, again)
	requireKeys(t, againBody, "follow_status")
	if againBody["follow_status"] != "pending" {
		t.Fatalf("follow_status after reject = %#v, want pending", againBody["follow_status"])
	}
	if status, ok := followStatusInDB(t, env.database, requester.id, target.id); !ok || status != "pending" {
		t.Fatalf("follow row after re-follow = (%q, %t), want pending", status, ok)
	}
	requests := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/follow-requests", nil, target.token, "ios"))
	if len(requests) != 1 || requests[0]["follower_id"] != requester.id.String() {
		t.Fatalf("follow requests after re-follow = %#v", requests)
	}
}

func TestUnfollowClearsFollowStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)

	// Accepted relationship on a public target.
	publicTarget := seedFollowsActor(t, env, "fol_unf_a")
	acceptedFollower := seedFollowsActor(t, env, "fol_unf_b")
	created := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+publicTarget.id.String()+"/follow", followBody(), acceptedFollower.token, "ios")
	requireResponseStatus(t, created, http.StatusOK)

	unfollowed := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+publicTarget.id.String()+"/follow", nil, acceptedFollower.token, "ios")
	requireResponseStatus(t, unfollowed, http.StatusNoContent)
	if count := followCountInDB(t, env.database, acceptedFollower.id, publicTarget.id); count != 0 {
		t.Fatalf("follow rows after unfollow = %d, want 0", count)
	}
	profile := decodeObject(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+publicTarget.id.String(), nil, acceptedFollower.token, "ios"))
	if profile["follow_status"] != "none" {
		t.Fatalf("profile follow_status after unfollow = %#v, want none", profile["follow_status"])
	}
	// Unfollowing twice is idempotent.
	repeat := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+publicTarget.id.String()+"/follow", nil, acceptedFollower.token, "ios")
	requireResponseStatus(t, repeat, http.StatusNoContent)

	// Pending request on a private target is cancelled the same way.
	privateTarget := seedFollowsActor(t, env, "fol_unf_c")
	pendingFollower := seedFollowsActor(t, env, "fol_unf_d")
	setUserVisibility(t, env, privateTarget.id, "private")
	pending := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+privateTarget.id.String()+"/follow", followBody(), pendingFollower.token, "ios")
	requireResponseStatus(t, pending, http.StatusOK)
	pendingBody := decodeObject(t, pending)
	requireKeys(t, pendingBody, "follow_status")
	if pendingBody["follow_status"] != "pending" {
		t.Fatalf("follow_status = %#v, want pending", pendingBody["follow_status"])
	}

	cancelled := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+privateTarget.id.String()+"/follow", nil, pendingFollower.token, "ios")
	requireResponseStatus(t, cancelled, http.StatusNoContent)
	if count := followCountInDB(t, env.database, pendingFollower.id, privateTarget.id); count != 0 {
		t.Fatalf("follow rows after cancel = %d, want 0", count)
	}
	profile = decodeObject(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+privateTarget.id.String(), nil, pendingFollower.token, "ios"))
	if profile["follow_status"] != "none" {
		t.Fatalf("profile follow_status after cancel = %#v, want none", profile["follow_status"])
	}
	repeat = usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+privateTarget.id.String()+"/follow", nil, pendingFollower.token, "ios")
	requireResponseStatus(t, repeat, http.StatusNoContent)

	// Unfollowing a target the caller never followed is also a no-op.
	neverFollowed := seedFollowsActor(t, env, "fol_unf_e")
	noop := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+publicTarget.id.String()+"/follow", nil, neverFollowed.token, "ios")
	requireResponseStatus(t, noop, http.StatusNoContent)
}

func TestSelfFollowRejected(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	self := seedFollowsActor(t, env, "fol_slf_a")

	// Following yourself is a validation error, not a 404 or a silent no-op.
	selfFollow := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+self.id.String()+"/follow", followBody(), self.token, "ios")
	requireErrorEnvelope(t, selfFollow, http.StatusBadRequest, "validation_failed")

	// No row is created for the self relationship.
	if count := followCountInDB(t, env.database, self.id, self.id); count != 0 {
		t.Fatalf("self follow rows = %d, want 0", count)
	}
	profile := decodeObject(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+self.id.String(), nil, self.token, "ios"))
	if profile["follow_status"] != "self" {
		t.Fatalf("profile follow_status = %#v, want self", profile["follow_status"])
	}
}

func TestFollowAndRequestBOLA(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	target := seedFollowsActor(t, env, "fol_bol_a")
	requester := seedFollowsActor(t, env, "fol_bol_b")
	stranger := seedFollowsActor(t, env, "fol_bol_c")
	missing := uuid.NewString()

	// Missing objects are 404 whether they are read, followed, or blocked.
	missingProfile := usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+missing, nil, requester.token, "ios")
	requireResponseStatus(t, missingProfile, http.StatusNotFound)

	// Creating a relationship with a target the caller cannot see is BOLA:
	// follow and block must fail exactly like reading a missing profile.
	missingCreates := []string{"/follow", "/block"}
	for _, suffix := range missingCreates {
		rec := usersRequest(t, env.router, http.MethodPost,
			"/v1/users/"+missing+suffix, followBody(), requester.token, "ios")
		requireResponseStatus(t, rec, http.StatusNotFound)
	}

	// Missing targets are hidden for teardown endpoints too, matching the
	// 404 rule for every endpoint taking a user ID.
	missingDeletes := []string{"/follow", "/block"}
	for _, suffix := range missingDeletes {
		rec := usersRequest(t, env.router, http.MethodDelete,
			"/v1/users/"+missing+suffix, nil, requester.token, "ios")
		requireResponseStatus(t, rec, http.StatusNotFound)
	}

	// A pending request exists, but only its target may act on it.
	setUserVisibility(t, env, target.id, "private")
	created := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), requester.token, "ios")
	requireResponseStatus(t, created, http.StatusOK)

	foreignCalls := []struct {
		name   string
		token  string
		action string
	}{
		{"stranger accept", stranger.token, "accept"},
		{"stranger reject", stranger.token, "reject"},
		{"requester accept own request", requester.token, "accept"},
		{"requester reject own request", requester.token, "reject"},
	}
	for _, call := range foreignCalls {
		rec := usersRequest(t, env.router, http.MethodPost,
			"/v1/follow-requests/"+requester.id.String()+"/"+call.action, followBody(), call.token, "ios")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d (%s)", call.name, rec.Code, rec.Body.String())
		}
	}

	// Unknown follower ids are indistinguishable from foreign ones.
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+missing+"/accept", followBody(), target.token, "ios"),
		http.StatusNotFound, "not_found")
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+missing+"/reject", followBody(), target.token, "ios"),
		http.StatusNotFound, "not_found")

	// The real target can still accept after every rejected attempt.
	accepted := usersRequest(t, env.router, http.MethodPost,
		"/v1/follow-requests/"+requester.id.String()+"/accept", followBody(), target.token, "ios")
	requireResponseStatus(t, accepted, http.StatusOK)
	if status, ok := followStatusInDB(t, env.database, requester.id, target.id); !ok || status != "accepted" {
		t.Fatalf("follow row = (%q, %t), want accepted", status, ok)
	}
}

func TestBlockRemovesFollowsAndHidesProfiles(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	alice := seedFollowsActor(t, env, "fol_blk_a")
	bob := seedFollowsActor(t, env, "fol_blk_b")

	// Both accounts follow each other before the block.
	aliceFollows := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+bob.id.String()+"/follow", followBody(), alice.token, "ios")
	requireResponseStatus(t, aliceFollows, http.StatusOK)
	bobFollows := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/follow", followBody(), bob.token, "ios")
	requireResponseStatus(t, bobFollows, http.StatusOK)
	if count := followCountInDB(t, env.database, alice.id, bob.id); count != 2 {
		t.Fatalf("follow rows before block = %d, want 2", count)
	}

	// Alice blocks Bob: follows disappear in both directions (Section 8.2).
	block := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+bob.id.String()+"/block", followBody(), alice.token, "ios")
	requireResponseStatus(t, block, http.StatusNoContent)
	if count := followCountInDB(t, env.database, alice.id, bob.id); count != 0 {
		t.Fatalf("follow rows after block = %d, want 0", count)
	}
	if count := blockCountInDB(t, env.database, alice.id, bob.id); count != 1 {
		t.Fatalf("block rows = %d, want 1", count)
	}

	// Neither direction can read or follow the other while blocked.
	blockedRead := usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+alice.id.String(), nil, bob.token, "ios")
	requireResponseStatus(t, blockedRead, http.StatusNotFound)
	blockerRead := usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+bob.id.String(), nil, alice.token, "ios")
	requireResponseStatus(t, blockerRead, http.StatusNotFound)
	blockedFollow := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/follow", followBody(), bob.token, "ios")
	requireResponseStatus(t, blockedFollow, http.StatusNotFound)
	blockerFollow := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+bob.id.String()+"/follow", followBody(), alice.token, "ios")
	requireResponseStatus(t, blockerFollow, http.StatusNotFound)
	if count := followCountInDB(t, env.database, alice.id, bob.id); count != 0 {
		t.Fatalf("follow rows after blocked follow attempts = %d, want 0", count)
	}

	// Unblocking restores visibility, and following works again.
	unblock := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+bob.id.String()+"/block", nil, alice.token, "ios")
	requireResponseStatus(t, unblock, http.StatusNoContent)
	if count := blockCountInDB(t, env.database, alice.id, bob.id); count != 0 {
		t.Fatalf("block rows after unblock = %d, want 0", count)
	}
	// Repeating the unblock is idempotent.
	repeatUnblock := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+bob.id.String()+"/block", nil, alice.token, "ios")
	requireResponseStatus(t, repeatUnblock, http.StatusNoContent)

	restoredForBob := usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+alice.id.String(), nil, bob.token, "ios")
	requireResponseStatus(t, restoredForBob, http.StatusOK)
	restoredForAlice := usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+bob.id.String(), nil, alice.token, "ios")
	requireResponseStatus(t, restoredForAlice, http.StatusOK)
	refollow := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/follow", followBody(), bob.token, "ios")
	requireResponseStatus(t, refollow, http.StatusOK)
	refollowBody := decodeObject(t, refollow)
	requireKeys(t, refollowBody, "follow_status")
	if refollowBody["follow_status"] != "accepted" {
		t.Fatalf("follow_status after unblock = %#v, want accepted", refollowBody["follow_status"])
	}

	// The same cycle holds when the roles are reversed: Bob blocks Alice.
	aliceRefollows := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+bob.id.String()+"/follow", followBody(), alice.token, "ios")
	requireResponseStatus(t, aliceRefollows, http.StatusOK)
	if count := followCountInDB(t, env.database, alice.id, bob.id); count != 2 {
		t.Fatalf("follow rows before reverse block = %d, want 2", count)
	}

	reverseBlock := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/block", followBody(), bob.token, "ios")
	requireResponseStatus(t, reverseBlock, http.StatusNoContent)
	if count := followCountInDB(t, env.database, alice.id, bob.id); count != 0 {
		t.Fatalf("follow rows after reverse block = %d, want 0", count)
	}
	if count := blockCountInDB(t, env.database, bob.id, alice.id); count != 1 {
		t.Fatalf("reverse block rows = %d, want 1", count)
	}
	requireResponseStatus(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+bob.id.String(), nil, alice.token, "ios"), http.StatusNotFound)
	requireResponseStatus(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+alice.id.String(), nil, bob.token, "ios"), http.StatusNotFound)
	requireResponseStatus(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+bob.id.String()+"/follow", followBody(), alice.token, "ios"), http.StatusNotFound)
	requireResponseStatus(t, usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/follow", followBody(), bob.token, "ios"), http.StatusNotFound)

	reverseUnblock := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+alice.id.String()+"/block", nil, bob.token, "ios")
	requireResponseStatus(t, reverseUnblock, http.StatusNoContent)
	if count := blockCountInDB(t, env.database, bob.id, alice.id); count != 0 {
		t.Fatalf("reverse block rows after unblock = %d, want 0", count)
	}
	requireResponseStatus(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+bob.id.String(), nil, alice.token, "ios"), http.StatusOK)
	requireResponseStatus(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+alice.id.String(), nil, bob.token, "ios"), http.StatusOK)
	restoredFollow := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/follow", followBody(), bob.token, "ios")
	requireResponseStatus(t, restoredFollow, http.StatusOK)
	if status, ok := followStatusInDB(t, env.database, bob.id, alice.id); !ok || status != "accepted" {
		t.Fatalf("follow row after reverse unblock = (%q, %t), want accepted", status, ok)
	}
}

func TestSuspendedCallerFollowRules(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	target := seedFollowsActor(t, env, "fol_sus_a")
	suspended := seedFollowsActor(t, env, "fol_sus_b")

	created := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), suspended.token, "ios")
	requireResponseStatus(t, created, http.StatusOK)

	if _, err := env.database.Pool.Exec(context.Background(), `
		UPDATE users SET status = 'suspended' WHERE id = $1`, suspended.id); err != nil {
		t.Fatalf("suspend user: %v", err)
	}

	// The access token still authenticates: suspension only affects "S".
	read := usersRequest(t, env.router, http.MethodGet,
		"/v1/users/"+target.id.String(), nil, suspended.token, "ios")
	requireResponseStatus(t, read, http.StatusOK)

	// POST /users/{id}/follow is marked "A S" and rejects the account.
	followWhileSuspended := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", followBody(), suspended.token, "ios")
	requireErrorEnvelope(t, followWhileSuspended, http.StatusForbidden, "forbidden")
	if count := followCountInDB(t, env.database, suspended.id, target.id); count != 1 {
		t.Fatalf("follow rows after rejected suspended follow = %d, want 1", count)
	}

	// DELETE /users/{id}/follow is marked "A" only and still works.
	unfollowed := usersRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+target.id.String()+"/follow", nil, suspended.token, "ios")
	requireResponseStatus(t, unfollowed, http.StatusNoContent)
	if count := followCountInDB(t, env.database, suspended.id, target.id); count != 0 {
		t.Fatalf("follow rows after suspended unfollow = %d, want 0", count)
	}
}

func TestBlocksListIsScopedToCaller(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFollowsEnv(t)
	alice := seedFollowsActor(t, env, "fol_lis_a")
	bob := seedFollowsActor(t, env, "fol_lis_b")
	carol := seedFollowsActor(t, env, "fol_lis_c")

	// Alice blocks Bob; Carol blocks Alice, so Alice is blocked too.
	aliceBlock := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+bob.id.String()+"/block", followBody(), alice.token, "ios")
	requireResponseStatus(t, aliceBlock, http.StatusNoContent)
	carolBlock := usersRequest(t, env.router, http.MethodPost,
		"/v1/users/"+alice.id.String()+"/block", followBody(), carol.token, "ios")
	requireResponseStatus(t, carolBlock, http.StatusNoContent)

	// Alice lists only the block she created, with the documented shape.
	aliceBlocks := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/blocks", nil, alice.token, "ios"))
	if len(aliceBlocks) != 1 {
		t.Fatalf("alice blocks = %#v, want one", aliceBlocks)
	}
	requireKeys(t, aliceBlocks[0], "blocked_id", "created_at")
	if aliceBlocks[0]["blocked_id"] != bob.id.String() {
		t.Fatalf("alice block item = %#v, want %s", aliceBlocks[0], bob.id.String())
	}
	if aliceBlocks[0]["created_at"] == "" {
		t.Fatalf("block created_at missing: %#v", aliceBlocks[0])
	}

	// Bob is blocked but blocked nobody: his list stays empty.
	bobBlocks := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/blocks", nil, bob.token, "ios"))
	if len(bobBlocks) != 0 {
		t.Fatalf("bob blocks = %#v, want none", bobBlocks)
	}

	// Carol sees her own block of Alice and nothing else.
	carolBlocks := decodeFollowsItems(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/blocks", nil, carol.token, "ios"))
	if len(carolBlocks) != 1 || carolBlocks[0]["blocked_id"] != alice.id.String() {
		t.Fatalf("carol blocks = %#v, want only %s", carolBlocks, alice.id.String())
	}

	// Listing blocks requires an access token.
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/blocks", nil, "", "ios"), http.StatusUnauthorized, "unauthorized")
	requireErrorEnvelope(t, usersRequest(t, env.router, http.MethodGet,
		"/v1/follow-requests", nil, "", "ios"), http.StatusUnauthorized, "unauthorized")
}
