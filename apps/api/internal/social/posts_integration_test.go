//go:build integration

package social_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/social"
	"github.com/nova/nova/apps/api/internal/users"
)

// postsMemoryStore is the in-memory PublicObjectStore used by every post test.
// It also supplies the small avatar-blob surface users.NewService needs, so no
// second fake is necessary.
type postsMemoryObject struct {
	contentType string
	body        []byte
}

type postsMemoryStore struct {
	mu      sync.Mutex
	objects map[string]postsMemoryObject
}

func newPostsMemoryStore() *postsMemoryStore {
	return &postsMemoryStore{objects: make(map[string]postsMemoryObject)}
}

func (s *postsMemoryStore) put(key, contentType string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = postsMemoryObject{
		contentType: contentType,
		body:        append([]byte(nil), body...),
	}
}

func (s *postsMemoryStore) PublicObject(_ context.Context, key string) (string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	object, ok := s.objects[key]
	if !ok {
		return "", 0, fmt.Errorf("public object not found: %s", key)
	}
	return object.contentType, int64(len(object.body)), nil
}

func (s *postsMemoryStore) PresignPublicPut(_ context.Context, key, _ string, _ time.Duration) (string, error) {
	return "https://objects.test/" + key, nil
}

func (s *postsMemoryStore) PublicURL(key string) string {
	return "https://objects.test/" + key
}

type postsNoopNotifier struct{}

func (postsNoopNotifier) NotifyNotification(context.Context, string) error { return nil }

var (
	_ social.PublicObjectStore  = (*postsMemoryStore)(nil)
	_ users.AvatarBlob          = (*postsMemoryStore)(nil)
	_ social.NotificationSender = postsNoopNotifier{}
)

type postsEnv struct {
	router   http.Handler
	database *db.DB
	objects  *postsMemoryStore
}

func newPostsEnv(t *testing.T) *postsEnv {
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

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identity := auth.NewService(database, rdb, cfg, logger)
	objects := newPostsMemoryStore()
	profiles := users.NewService(database, identity, objects)
	service := social.NewService(database, objects, postsNoopNotifier{})
	postHandler := social.NewHandler(service, identity.RequireAuth)

	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/posts", postHandler)
	router.Mount("/v1/comments", social.NewCommentsHandler(service, identity.RequireAuth))
	router.Mount("/v1/users", users.NewHandler(profiles, identity.RequireAuth, postHandler.RegisterUserPosts))
	return &postsEnv{router: router, database: database, objects: objects}
}

const postsTestPassword = "CorrectHorse9!"

type postsActor struct {
	id       uuid.UUID
	username string
	email    string
	password string
	token    string
}

func seedPostsActor(t *testing.T, env *postsEnv, tag string) postsActor {
	t.Helper()
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	username := strings.ToLower(tag) + "_" + suffix[:10]
	if len(username) > 30 {
		username = username[:30]
	}
	email := username + "@example.test"
	id := insertPostsUser(t, env.database, email, username, postsTestPassword)
	t.Cleanup(func() {
		_, _ = env.database.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
	})
	return postsActor{
		id:       id,
		username: username,
		email:    email,
		password: postsTestPassword,
		token:    loginPostsUser(t, env.router, email, postsTestPassword),
	}
}

func insertPostsUser(t *testing.T, database *db.DB, email, username, password string) uuid.UUID {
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
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, $2)`,
		id, "Initial Name"); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`,
		id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}

func loginPostsUser(t *testing.T, router http.Handler, email, password string) string {
	t.Helper()
	rec := postsRequest(t, router, http.MethodPost, "/v1/auth/login", map[string]string{
		"identifier": email,
		"password":   password,
	}, "")
	requirePostsStatus(t, rec, http.StatusOK)
	var payload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode login: %v (%s)", err, rec.Body.String())
	}
	if payload.AccessToken == "" {
		t.Fatalf("login returned no access token: %s", rec.Body.String())
	}
	return payload.AccessToken
}

func postsRequest(t *testing.T, router http.Handler, method, path string, body any, token string) *httptest.ResponseRecorder {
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
	req.Header.Set("X-Nova-Client", "ios")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func requirePostsStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, status, rec.Body.String())
	}
}

type postsErrorPayload struct {
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func decodePostsError(t *testing.T, rec *httptest.ResponseRecorder) postsErrorPayload {
	t.Helper()
	var payload postsErrorPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error envelope (status %d): %v; body=%s", rec.Code, err, rec.Body.String())
	}
	if payload.Error.Code == "" {
		t.Fatalf("missing error envelope: status=%d body=%s", rec.Code, rec.Body.String())
	}
	return payload
}

func requirePostsError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) postsErrorPayload {
	t.Helper()
	requirePostsStatus(t, rec, status)
	payload := decodePostsError(t, rec)
	if payload.Error.Code != code {
		t.Fatalf("error code = %q, want %q (body=%s)", payload.Error.Code, code, rec.Body.String())
	}
	return payload
}

// Key-shape failures (foreign owner, wrong purpose, malformed key) may be
// reported as a hidden object (404) or as a validation failure (400); either is
// correct as long as the error envelope is structured.
func requirePostsMediaKeyError(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	switch rec.Code {
	case http.StatusBadRequest:
		requirePostsError(t, rec, http.StatusBadRequest, "validation_failed")
	case http.StatusNotFound:
		requirePostsError(t, rec, http.StatusNotFound, "not_found")
	default:
		t.Fatalf("media key status = %d, want 400 or 404 (%s)", rec.Code, rec.Body.String())
	}
}

func requirePostsJSONKeys(t *testing.T, raw map[string]json.RawMessage, want ...string) {
	t.Helper()
	for _, key := range want {
		if _, ok := raw[key]; !ok {
			t.Fatalf("JSON object missing key %q: %#v", key, raw)
		}
	}
}

func requirePostsExactJSONKeys(t *testing.T, rec *httptest.ResponseRecorder, want ...string) map[string]json.RawMessage {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode JSON object: %v (%s)", err, rec.Body.String())
	}
	requirePostsJSONKeys(t, raw, want...)
	if len(raw) != len(want) {
		t.Fatalf("JSON fields = %d, want %d (%s)", len(raw), len(want), rec.Body.String())
	}
	return raw
}

var postsJSONFields = []string{
	"id", "author_id", "body", "visibility", "media", "hashtags",
	"like_count", "comment_count", "created_at",
}

var postsCommentJSONFields = []string{"id", "post_id", "author_id", "body", "created_at"}

type postMediaJSON struct {
	StorageKey string `json:"storage_key"`
	Kind       string `json:"kind"`
	Width      *int   `json:"width"`
	Height     *int   `json:"height"`
	Position   int    `json:"position"`
}

type postJSON struct {
	ID           string          `json:"id"`
	AuthorID     string          `json:"author_id"`
	Body         string          `json:"body"`
	Visibility   string          `json:"visibility"`
	Media        []postMediaJSON `json:"media"`
	Hashtags     []string        `json:"hashtags"`
	LikeCount    int             `json:"like_count"`
	CommentCount int             `json:"comment_count"`
	CreatedAt    string          `json:"created_at"`
}

type commentJSON struct {
	ID        string `json:"id"`
	PostID    string `json:"post_id"`
	AuthorID  string `json:"author_id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type postsListJSON struct {
	Items      []postJSON `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

type commentsListJSON struct {
	Items      []commentJSON `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

func requirePostsTimestamp(t *testing.T, value string) {
	t.Helper()
	if _, err := time.Parse(time.RFC3339, value); err != nil {
		t.Fatalf("timestamp %q is not RFC3339: %v", value, err)
	}
}

func decodePostsPostResponse(t *testing.T, rec *httptest.ResponseRecorder, status int) postJSON {
	t.Helper()
	requirePostsStatus(t, rec, status)
	var post postJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &post); err != nil {
		t.Fatalf("decode post: %v (%s)", err, rec.Body.String())
	}
	if post.ID == "" {
		t.Fatalf("post response has no id: %s", rec.Body.String())
	}
	return post
}

func createPostsPost(t *testing.T, env *postsEnv, token string, body map[string]any) postJSON {
	t.Helper()
	rec := postsRequest(t, env.router, http.MethodPost, "/v1/posts", body, token)
	raw := requirePostsExactJSONKeys(t, rec, postsJSONFields...)
	var mediaItems []map[string]json.RawMessage
	if err := json.Unmarshal(raw["media"], &mediaItems); err != nil {
		t.Fatalf("decode media list: %v (%s)", err, rec.Body.String())
	}
	for _, item := range mediaItems {
		requirePostsJSONKeys(t, item, "storage_key", "kind", "position")
	}
	post := decodePostsPostResponse(t, rec, http.StatusCreated)
	requirePostsTimestamp(t, post.CreatedAt)
	return post
}

func decodePostsCommentResponse(t *testing.T, rec *httptest.ResponseRecorder) commentJSON {
	t.Helper()
	requirePostsExactJSONKeys(t, rec, postsCommentJSONFields...)
	var comment commentJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &comment); err != nil {
		t.Fatalf("decode comment: %v (%s)", err, rec.Body.String())
	}
	if comment.ID == "" {
		t.Fatalf("comment response has no id: %s", rec.Body.String())
	}
	requirePostsTimestamp(t, comment.CreatedAt)
	return comment
}

func createPostsComment(t *testing.T, env *postsEnv, postID, token, body string) commentJSON {
	t.Helper()
	rec := postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+postID+"/comments", map[string]string{"body": body}, token)
	requirePostsStatus(t, rec, http.StatusCreated)
	return decodePostsCommentResponse(t, rec)
}

func decodePostsList(t *testing.T, rec *httptest.ResponseRecorder) postsListJSON {
	t.Helper()
	requirePostsStatus(t, rec, http.StatusOK)
	requirePostsExactJSONKeys(t, rec, "items", "next_cursor")
	var list postsListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode post list: %v (%s)", err, rec.Body.String())
	}
	return list
}

func decodeCommentsList(t *testing.T, rec *httptest.ResponseRecorder) commentsListJSON {
	t.Helper()
	requirePostsStatus(t, rec, http.StatusOK)
	requirePostsExactJSONKeys(t, rec, "items", "next_cursor")
	var list commentsListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode comment list: %v (%s)", err, rec.Body.String())
	}
	return list
}

func requirePostsPostEquals(t *testing.T, got, want postJSON) {
	t.Helper()
	if got.ID != want.ID || got.AuthorID != want.AuthorID || got.Body != want.Body ||
		got.Visibility != want.Visibility || got.CreatedAt != want.CreatedAt ||
		got.LikeCount != want.LikeCount || got.CommentCount != want.CommentCount {
		t.Fatalf("post fields differ:\n got = %#v\nwant = %#v", got, want)
	}
	if !reflect.DeepEqual(got.Hashtags, want.Hashtags) {
		t.Fatalf("hashtags = %#v, want %#v", got.Hashtags, want.Hashtags)
	}
	if len(got.Media) != len(want.Media) {
		t.Fatalf("media length = %d, want %d (%#v)", len(got.Media), len(want.Media), got.Media)
	}
	for i := range want.Media {
		w, g := want.Media[i], got.Media[i]
		if g.StorageKey != w.StorageKey || g.Kind != w.Kind || g.Position != w.Position {
			t.Fatalf("media[%d] = %#v, want %#v", i, g, w)
		}
		if w.Width != nil && (g.Width == nil || *g.Width != *w.Width) {
			t.Fatalf("media[%d].width = %#v, want %d", i, g.Width, *w.Width)
		}
		if w.Height != nil && (g.Height == nil || *g.Height != *w.Height) {
			t.Fatalf("media[%d].height = %#v, want %d", i, g.Height, *w.Height)
		}
	}
}

// Fixture objects carry real magic prefixes so the tests also pass if post
// creation reuses the P8-T3 magic-byte check.
var postsMediaMagic = map[string][]byte{
	"image/jpeg": {0xff, 0xd8, 0xff, 0xe0},
	"image/png":  {0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a},
	"image/webp": {'R', 'I', 'F', 'F', 0x00, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'},
	"video/mp4":  {0x00, 0x00, 0x00, 0x00, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'},
}

var postsContentTypeByExt = map[string]string{
	"jpg":  "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
	"mp4":  "video/mp4",
}

func postsKindForExt(ext string) string {
	if ext == "mp4" {
		return "video"
	}
	return "image"
}

const postsObjectSize int64 = 64

func postsObjectKey(userID uuid.UUID, purpose, ext string) string {
	return fmt.Sprintf("media/%s/%s/%d/%s.%s", userID.String(), purpose, postsObjectSize, uuid.NewString(), ext)
}

func (env *postsEnv) putPostsObject(t *testing.T, key, contentType string, size int64) {
	t.Helper()
	magic, ok := postsMediaMagic[contentType]
	if !ok {
		t.Fatalf("no fixture bytes for %s", contentType)
	}
	if size < int64(len(magic)) {
		t.Fatalf("size %d is smaller than the %s magic prefix", size, contentType)
	}
	body := make([]byte, size)
	copy(body, magic)
	for i := len(magic); i < len(body); i++ {
		body[i] = byte(i)
	}
	env.objects.put(key, contentType, body)
}

func (env *postsEnv) putValidPostMediaObject(t *testing.T, userID uuid.UUID, ext string) string {
	t.Helper()
	key := postsObjectKey(userID, "post", ext)
	env.putPostsObject(t, key, postsContentTypeByExt[ext], postsObjectSize)
	return key
}

// Posts assign positions from media array order; callers must not send a
// position field because the request decoder rejects unknown JSON fields.
func postsMediaItem(key, kind string, width, height int) map[string]any {
	return map[string]any{
		"storage_key": key,
		"kind":        kind,
		"width":       width,
		"height":      height,
	}
}

func postsSQLCount(t *testing.T, database *db.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := database.Pool.QueryRow(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatalf("count query failed: %v (query: %s)", err, query)
	}
	return count
}

func postsHashtagsInDB(t *testing.T, env *postsEnv, postID uuid.UUID) []string {
	t.Helper()
	rows, err := env.database.Pool.Query(context.Background(), `
		SELECT tag FROM post_hashtags WHERE post_id = $1 ORDER BY tag`, postID)
	if err != nil {
		t.Fatalf("query post hashtags: %v", err)
	}
	defer rows.Close()
	var tags []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			t.Fatalf("scan hashtag: %v", err)
		}
		tags = append(tags, tag)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate hashtags: %v", err)
	}
	return tags
}

func postsCountersInDB(t *testing.T, env *postsEnv, postID uuid.UUID) (int, int) {
	t.Helper()
	var likes, comments int
	if err := env.database.Pool.QueryRow(context.Background(), `
		SELECT like_count, comment_count FROM posts WHERE id = $1`, postID).Scan(&likes, &comments); err != nil {
		t.Fatalf("load post counters: %v", err)
	}
	return likes, comments
}

func postsRequireCounters(t *testing.T, env *postsEnv, postID uuid.UUID, token string, likes, comments int) {
	t.Helper()
	rec := postsRequest(t, env.router, http.MethodGet, "/v1/posts/"+postID.String(), nil, token)
	post := decodePostsPostResponse(t, rec, http.StatusOK)
	if post.LikeCount != likes || post.CommentCount != comments {
		t.Fatalf("API counters = (%d, %d), want (%d, %d)", post.LikeCount, post.CommentCount, likes, comments)
	}
	dbLikes, dbComments := postsCountersInDB(t, env, postID)
	if dbLikes != likes || dbComments != comments {
		t.Fatalf("DB counters = (%d, %d), want (%d, %d)", dbLikes, dbComments, likes, comments)
	}
}

func postsLikeRows(t *testing.T, env *postsEnv, postID uuid.UUID) int {
	t.Helper()
	return postsSQLCount(t, env.database, `SELECT count(*) FROM likes WHERE post_id = $1`, postID)
}

func postsNotificationRows(t *testing.T, env *postsEnv, userID, actorID uuid.UUID, typ string) int {
	t.Helper()
	return postsSQLCount(t, env.database, `
		SELECT count(*) FROM notifications WHERE user_id = $1 AND actor_id = $2 AND type = $3`,
		userID, actorID, typ)
}

func postsSetVisibility(t *testing.T, database *db.DB, userID uuid.UUID, visibility string) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		UPDATE users SET visibility = $1 WHERE id = $2`, visibility, userID); err != nil {
		t.Fatalf("set visibility: %v", err)
	}
}

func postsSetStatus(t *testing.T, database *db.DB, userID uuid.UUID, status string) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		UPDATE users SET status = $1 WHERE id = $2`, status, userID); err != nil {
		t.Fatalf("set status: %v", err)
	}
}

func postsUnverify(t *testing.T, database *db.DB, userID uuid.UUID) {
	t.Helper()
	if _, err := database.Pool.Exec(context.Background(), `
		UPDATE users SET email_verified_at = NULL WHERE id = $1`, userID); err != nil {
		t.Fatalf("unverify user: %v", err)
	}
}

func postsRequireReadable(t *testing.T, env *postsEnv, postID, token string, want bool) {
	t.Helper()
	rec := postsRequest(t, env.router, http.MethodGet, "/v1/posts/"+postID, nil, token)
	if want {
		_ = decodePostsPostResponse(t, rec, http.StatusOK)
		return
	}
	requirePostsError(t, rec, http.StatusNotFound, "not_found")
}

func postsPostIDSet(items []postJSON) map[string]bool {
	ids := make(map[string]bool, len(items))
	for _, item := range items {
		ids[item.ID] = true
	}
	return ids
}

func requirePostsListContains(t *testing.T, items []postJSON, want ...string) {
	t.Helper()
	ids := postsPostIDSet(items)
	for _, id := range want {
		if !ids[id] {
			t.Fatalf("post list missing %s: %#v", id, items)
		}
	}
}

func requirePostsListExcludes(t *testing.T, items []postJSON, unwanted ...string) {
	t.Helper()
	ids := postsPostIDSet(items)
	for _, id := range unwanted {
		if ids[id] {
			t.Fatalf("post list leaked unreadable post %s: %#v", id, items)
		}
	}
}

func postsMakeAcceptedFollower(t *testing.T, env *postsEnv, target, follower postsActor) {
	t.Helper()
	// A public target accepts immediately; switching back to private afterwards
	// exercises the private-profile visibility rules without a second router.
	postsSetVisibility(t, env.database, target.id, "public")
	rec := postsRequest(t, env.router, http.MethodPost,
		"/v1/users/"+target.id.String()+"/follow", map[string]any{}, follower.token)
	requirePostsStatus(t, rec, http.StatusOK)
	postsSetVisibility(t, env.database, target.id, "private")
	var status string
	if err := env.database.Pool.QueryRow(context.Background(), `
		SELECT status FROM follows WHERE follower_id = $1 AND followee_id = $2`,
		follower.id, target.id).Scan(&status); err != nil {
		t.Fatalf("load accepted follow: %v", err)
	}
	if status != "accepted" {
		t.Fatalf("follow status = %q, want accepted", status)
	}
}

func postsBlockUser(t *testing.T, env *postsEnv, blocker, blocked postsActor) {
	t.Helper()
	rec := postsRequest(t, env.router, http.MethodPost,
		"/v1/users/"+blocked.id.String()+"/block", map[string]any{}, blocker.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
}

func postsUnblockUser(t *testing.T, env *postsEnv, blocker, blocked postsActor) {
	t.Helper()
	rec := postsRequest(t, env.router, http.MethodDelete,
		"/v1/users/"+blocked.id.String()+"/block", nil, blocker.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
}

func TestPostCreateGetDeleteAndHashtags(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPostsEnv(t)
	author := seedPostsActor(t, env, "pst_crd_a")
	other := seedPostsActor(t, env, "pst_crd_b")

	firstKey := env.putValidPostMediaObject(t, author.id, "jpg")
	secondKey := env.putValidPostMediaObject(t, author.id, "png")
	firstMedia := postsMediaItem(firstKey, "image", 1080, 720)
	secondMedia := postsMediaItem(secondKey, "image", 600, 800)
	body := "Late #zeta update #alpha and #nova again #alpha"

	created := createPostsPost(t, env, author.token, map[string]any{
		"body":       body,
		"visibility": "public",
		"media":      []any{firstMedia, secondMedia},
	})
	postID := uuid.MustParse(created.ID)
	if created.AuthorID != author.id.String() || created.Body != body || created.Visibility != "public" {
		t.Fatalf("created post = %#v", created)
	}
	if created.LikeCount != 0 || created.CommentCount != 0 {
		t.Fatalf("initial counters = (%d, %d), want (0, 0)", created.LikeCount, created.CommentCount)
	}
	wantTags := []string{"alpha", "nova", "zeta"}
	if !reflect.DeepEqual(created.Hashtags, wantTags) {
		t.Fatalf("hashtags = %#v, want %#v", created.Hashtags, wantTags)
	}
	if len(created.Media) != 2 {
		t.Fatalf("media = %#v, want two items", created.Media)
	}
	for i, want := range []map[string]any{firstMedia, secondMedia} {
		got := created.Media[i]
		if got.StorageKey != want["storage_key"] || got.Kind != want["kind"] || got.Position != i {
			t.Fatalf("media[%d] = %#v, want %#v at position %d", i, got, want, i)
		}
		if got.Width == nil || *got.Width != want["width"] || got.Height == nil || *got.Height != want["height"] {
			t.Fatalf("media[%d] dimensions = %#v/%#v", i, got.Width, got.Height)
		}
	}
	if tags := postsHashtagsInDB(t, env, postID); !reflect.DeepEqual(tags, wantTags) {
		t.Fatalf("post_hashtags = %#v, want %#v", tags, wantTags)
	}

	rows, err := env.database.Pool.Query(context.Background(), `
		SELECT storage_key, kind, COALESCE(width, 0), COALESCE(height, 0), position
		FROM post_media WHERE post_id = $1 ORDER BY position`, postID)
	if err != nil {
		t.Fatalf("query post media: %v", err)
	}
	defer rows.Close()
	var stored int
	for rows.Next() {
		var key, kind string
		var width, height int
		var position int16
		if err := rows.Scan(&key, &kind, &width, &height, &position); err != nil {
			t.Fatalf("scan post media: %v", err)
		}
		want := []map[string]any{firstMedia, secondMedia}[stored]
		if key != want["storage_key"] || kind != want["kind"] ||
			width != want["width"] || height != want["height"] || int(position) != stored {
			t.Fatalf("post_media[%d] = (%s, %s, %d, %d, %d), want %#v",
				stored, key, kind, width, height, position, want)
		}
		stored++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate post media: %v", err)
	}
	if stored != 2 {
		t.Fatalf("post_media rows = %d, want 2", stored)
	}

	rec := postsRequest(t, env.router, http.MethodGet, "/v1/posts/"+created.ID, nil, other.token)
	fetched := decodePostsPostResponse(t, rec, http.StatusOK)
	requirePostsJSONKeys(t, requirePostsExactJSONKeys(t, rec, postsJSONFields...), postsJSONFields...)
	requirePostsPostEquals(t, fetched, created)

	bad := postsRequest(t, env.router, http.MethodPost, "/v1/posts", map[string]any{
		"body": "", "visibility": "public",
	}, author.token)
	requirePostsError(t, bad, http.StatusBadRequest, "validation_failed")

	bad = postsRequest(t, env.router, http.MethodPost, "/v1/posts", map[string]any{
		"body": strings.Repeat("x", 2001), "visibility": "public",
	}, author.token)
	requirePostsError(t, bad, http.StatusBadRequest, "validation_failed")

	rec = postsRequest(t, env.router, http.MethodDelete, "/v1/posts/"+created.ID, nil, other.token)
	requirePostsError(t, rec, http.StatusNotFound, "not_found")
	postsRequireReadable(t, env, created.ID, other.token, true)

	rec = postsRequest(t, env.router, http.MethodDelete, "/v1/posts/"+created.ID, nil, author.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	requirePostsError(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/posts/"+created.ID, nil, other.token), http.StatusNotFound, "not_found")

	var deletedAt *time.Time
	if err := env.database.Pool.QueryRow(context.Background(), `
		SELECT deleted_at FROM posts WHERE id = $1`, postID).Scan(&deletedAt); err != nil {
		t.Fatalf("load deleted_at: %v", err)
	}
	if deletedAt == nil {
		t.Fatal("delete did not soft-delete the post")
	}
}

func TestPostVisibilityAndBOLA(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPostsEnv(t)
	alice := seedPostsActor(t, env, "pst_vis_a")
	bob := seedPostsActor(t, env, "pst_vis_b")
	carol := seedPostsActor(t, env, "pst_vis_c")
	dave := seedPostsActor(t, env, "pst_vis_d")
	eve := seedPostsActor(t, env, "pst_vis_e")

	publicPost := createPostsPost(t, env, alice.token, map[string]any{
		"body": "alice public", "visibility": "public",
	})
	aliceFollowers := createPostsPost(t, env, alice.token, map[string]any{
		"body": "alice followers", "visibility": "followers",
	})
	postsRequireReadable(t, env, publicPost.ID, bob.token, true)
	postsRequireReadable(t, env, aliceFollowers.ID, bob.token, false)

	// Alice's profile is readable, but the list still filters her followers post.
	list := decodePostsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/users/"+alice.id.String()+"/posts", nil, bob.token))
	requirePostsListContains(t, list.Items, publicPost.ID)
	requirePostsListExcludes(t, list.Items, aliceFollowers.ID)

	postsSetVisibility(t, env.database, carol.id, "private")
	carolPublic := createPostsPost(t, env, carol.token, map[string]any{
		"body": "carol public", "visibility": "public",
	})
	carolFollowers := createPostsPost(t, env, carol.token, map[string]any{
		"body": "carol followers", "visibility": "followers",
	})
	postsRequireReadable(t, env, carolPublic.ID, eve.token, false)
	postsRequireReadable(t, env, carolFollowers.ID, eve.token, false)
	postsRequireReadable(t, env, carolPublic.ID, carol.token, true)
	postsRequireReadable(t, env, carolFollowers.ID, carol.token, true)

	postsMakeAcceptedFollower(t, env, carol, dave)
	postsRequireReadable(t, env, carolPublic.ID, dave.token, true)
	postsRequireReadable(t, env, carolFollowers.ID, dave.token, true)
	postsRequireReadable(t, env, carolFollowers.ID, eve.token, false)

	requirePostsError(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/users/"+carol.id.String()+"/posts", nil, eve.token),
		http.StatusNotFound, "not_found")
	visibleList := decodePostsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/users/"+carol.id.String()+"/posts", nil, dave.token))
	requirePostsListContains(t, visibleList.Items, carolPublic.ID, carolFollowers.ID)

	requirePostsError(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/posts/"+uuid.NewString(), nil, bob.token), http.StatusNotFound, "not_found")
	requirePostsError(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/users/"+uuid.NewString()+"/posts", nil, bob.token), http.StatusNotFound, "not_found")
	requirePostsError(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+carolFollowers.ID+"/like", map[string]any{}, eve.token),
		http.StatusNotFound, "not_found")
	requirePostsError(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+carolFollowers.ID+"/comments", map[string]string{"body": "snooping"}, eve.token),
		http.StatusNotFound, "not_found")

	bobPost := createPostsPost(t, env, bob.token, map[string]any{
		"body": "bob public", "visibility": "public",
	})
	postsBlockUser(t, env, alice, bob)
	postsRequireReadable(t, env, publicPost.ID, bob.token, false)
	postsRequireReadable(t, env, bobPost.ID, alice.token, false)
	postsUnblockUser(t, env, alice, bob)
	postsRequireReadable(t, env, publicPost.ID, bob.token, true)

	postsBlockUser(t, env, bob, alice)
	postsRequireReadable(t, env, bobPost.ID, alice.token, false)
	postsUnblockUser(t, env, bob, alice)
	postsRequireReadable(t, env, bobPost.ID, alice.token, true)
}

func TestPostMediaValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPostsEnv(t)
	owner := seedPostsActor(t, env, "pst_med_a")
	foreign := seedPostsActor(t, env, "pst_med_b")

	before := postsSQLCount(t, env.database, `
		SELECT count(*) FROM posts WHERE author_id = $1 AND deleted_at IS NULL`, owner.id)

	foreignKey := env.putValidPostMediaObject(t, foreign.id, "png")
	storyKey := postsObjectKey(owner.id, "story", "png")
	env.putPostsObject(t, storyKey, "image/png", postsObjectSize)
	avatarKey := postsObjectKey(owner.id, "avatar", "png")
	env.putPostsObject(t, avatarKey, "image/png", postsObjectSize)
	missingKey := postsObjectKey(owner.id, "post", "png")
	wrongTypeKey := postsObjectKey(owner.id, "post", "png")
	env.putPostsObject(t, wrongTypeKey, "image/jpeg", postsObjectSize)
	wrongSizeKey := postsObjectKey(owner.id, "post", "png")
	env.putPostsObject(t, wrongSizeKey, "image/png", postsObjectSize+1)

	invalid := []struct {
		name string
		body map[string]any
		soft bool // key/ownership mismatch may be 400 validation_failed or 404 not_found
	}{
		{
			name: "foreign_owner",
			soft: true,
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem(foreignKey, "image", 1, 1)}},
		},
		{
			name: "story_purpose",
			soft: true,
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem(storyKey, "image", 1, 1)}},
		},
		{
			name: "avatar_purpose",
			soft: true,
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem(avatarKey, "image", 1, 1)}},
		},
		{
			name: "malformed_key",
			soft: true,
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem("not-a-storage-key", "image", 1, 1)}},
		},
		{
			name: "missing_object",
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem(missingKey, "image", 1, 1)}},
		},
		{
			name: "wrong_content_type",
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem(wrongTypeKey, "image", 1, 1)}},
		},
		{
			name: "wrong_size",
			body: map[string]any{"body": "media test", "visibility": "public",
				"media": []any{postsMediaItem(wrongSizeKey, "image", 1, 1)}},
		},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			rec := postsRequest(t, env.router, http.MethodPost, "/v1/posts", tc.body, owner.token)
			if tc.soft {
				requirePostsMediaKeyError(t, rec)
				return
			}
			switch tc.name {
			case "wrong_content_type", "wrong_size":
				requirePostsError(t, rec, http.StatusBadRequest, "validation_failed")
			default:
				requirePostsError(t, rec, http.StatusNotFound, "not_found")
			}
		})
	}

	// Eleven items exceed the documented inclusive limit of ten.
	tooMany := make([]any, 0, 11)
	for i := 0; i < 11; i++ {
		key := env.putValidPostMediaObject(t, owner.id, "jpg")
		tooMany = append(tooMany, postsMediaItem(key, "image", 10, 10))
	}
	rec := postsRequest(t, env.router, http.MethodPost, "/v1/posts", map[string]any{
		"body": "too many", "visibility": "public", "media": tooMany,
	}, owner.token)
	requirePostsError(t, rec, http.StatusBadRequest, "validation_failed")

	if after := postsSQLCount(t, env.database, `
		SELECT count(*) FROM posts WHERE author_id = $1 AND deleted_at IS NULL`, owner.id); after != before {
		t.Fatalf("rejected posts created rows: %d, want %d", after, before)
	}

	// Ten items are the valid boundary.
	boundary := make([]any, 0, 10)
	for i := 0; i < 10; i++ {
		key := env.putValidPostMediaObject(t, owner.id, "webp")
		boundary = append(boundary, postsMediaItem(key, "image", 640+i, 480+i))
	}
	created := createPostsPost(t, env, owner.token, map[string]any{
		"body": "boundary", "visibility": "public", "media": boundary,
	})
	if len(created.Media) != 10 {
		t.Fatalf("boundary media count = %d, want 10", len(created.Media))
	}
	for i, item := range created.Media {
		if item.Position != i || item.Kind != "image" || item.StorageKey == "" {
			t.Fatalf("boundary media[%d] = %#v", i, item)
		}
	}
	if after := postsSQLCount(t, env.database, `
		SELECT count(*) FROM posts WHERE author_id = $1 AND deleted_at IS NULL`, owner.id); after != before+1 {
		t.Fatalf("posts after boundary create = %d, want %d", after, before+1)
	}
}

func TestLikesCountersAndNotifications(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPostsEnv(t)
	author := seedPostsActor(t, env, "pst_lik_a")
	liker := seedPostsActor(t, env, "pst_lik_b")
	suspended := seedPostsActor(t, env, "pst_lik_c")
	unverified := seedPostsActor(t, env, "pst_lik_d")

	post := createPostsPost(t, env, author.token, map[string]any{
		"body": "like target", "visibility": "public",
	})
	postID := uuid.MustParse(post.ID)

	for i := 0; i < 2; i++ {
		rec := postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, liker.token)
		requirePostsStatus(t, rec, http.StatusNoContent)
	}
	postsRequireCounters(t, env, postID, author.token, 1, 0)
	if rows := postsLikeRows(t, env, postID); rows != 1 {
		t.Fatalf("like rows after two likes = %d, want 1", rows)
	}
	if rows := postsNotificationRows(t, env, author.id, liker.id, "like"); rows != 1 {
		t.Fatalf("like notifications = %d, want 1", rows)
	}

	for i := 0; i < 2; i++ {
		rec := postsRequest(t, env.router, http.MethodDelete, "/v1/posts/"+post.ID+"/like", nil, liker.token)
		requirePostsStatus(t, rec, http.StatusNoContent)
	}
	postsRequireCounters(t, env, postID, author.token, 0, 0)
	if rows := postsLikeRows(t, env, postID); rows != 0 {
		t.Fatalf("like rows after unlike = %d, want 0", rows)
	}

	rec := postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, author.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	if rows := postsNotificationRows(t, env, author.id, author.id, "like"); rows != 0 {
		t.Fatalf("self-like notifications = %d, want 0", rows)
	}
	rec = postsRequest(t, env.router, http.MethodDelete, "/v1/posts/"+post.ID+"/like", nil, author.token)
	requirePostsStatus(t, rec, http.StatusNoContent)

	postsSetStatus(t, env.database, suspended.id, "suspended")
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, suspended.token)
	requirePostsError(t, rec, http.StatusForbidden, "forbidden")
	if rows := postsLikeRows(t, env, postID); rows != 0 {
		t.Fatalf("like rows after suspended like = %d, want 0", rows)
	}

	postsUnverify(t, env.database, unverified.id)
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, unverified.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	postsRequireCounters(t, env, postID, author.token, 1, 0)
	if rows := postsNotificationRows(t, env, author.id, unverified.id, "like"); rows != 1 {
		t.Fatalf("unverified like notifications = %d, want 1", rows)
	}

	unknown := uuid.NewString()
	requirePostsError(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+unknown+"/like", nil, liker.token), http.StatusNotFound, "not_found")
	requirePostsError(t, postsRequest(t, env.router, http.MethodDelete,
		"/v1/posts/"+unknown+"/like", nil, liker.token), http.StatusNotFound, "not_found")

	privateAuthor := seedPostsActor(t, env, "pst_lik_e")
	postsSetVisibility(t, env.database, privateAuthor.id, "private")
	hidden := createPostsPost(t, env, privateAuthor.token, map[string]any{
		"body": "hidden", "visibility": "followers",
	})
	requirePostsError(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+hidden.ID+"/like", nil, liker.token), http.StatusNotFound, "not_found")
	requirePostsError(t, postsRequest(t, env.router, http.MethodDelete,
		"/v1/posts/"+hidden.ID+"/like", nil, liker.token), http.StatusNotFound, "not_found")

	rec = postsRequest(t, env.router, http.MethodDelete, "/v1/posts/"+post.ID, nil, author.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	requirePostsError(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+post.ID+"/like", nil, liker.token), http.StatusNotFound, "not_found")
}

func TestCommentsCountersNotificationsAndBOLA(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPostsEnv(t)
	author := seedPostsActor(t, env, "pst_cmt_a")
	commenter := seedPostsActor(t, env, "pst_cmt_b")
	bystander := seedPostsActor(t, env, "pst_cmt_c")

	post := createPostsPost(t, env, author.token, map[string]any{
		"body": "comment target", "visibility": "public",
	})
	postID := uuid.MustParse(post.ID)
	first := createPostsComment(t, env, post.ID, commenter.token, "first comment")
	if first.PostID != post.ID || first.AuthorID != commenter.id.String() || first.Body != "first comment" {
		t.Fatalf("comment = %#v", first)
	}
	postsRequireCounters(t, env, postID, author.token, 0, 1)
	rows := postsSQLCount(t, env.database, `
		SELECT count(*) FROM notifications
		WHERE user_id = $1 AND actor_id = $2 AND type = $3 AND entity_type = $4 AND entity_id = $5`,
		author.id, commenter.id, "comment", "comment", uuid.MustParse(first.ID))
	if rows != 1 {
		t.Fatalf("comment notifications = %d, want 1", rows)
	}

	for _, body := range []string{"", strings.Repeat("x", 1001)} {
		rec := postsRequest(t, env.router, http.MethodPost,
			"/v1/posts/"+post.ID+"/comments", map[string]string{"body": body}, commenter.token)
		requirePostsError(t, rec, http.StatusBadRequest, "validation_failed")
	}
	postsRequireCounters(t, env, postID, author.token, 0, 1)

	// The contract does not define comment deduplication; either an explicit
	// validation failure or a second distinct comment is acceptable, but a
	// duplicate must not reuse the existing comment ID or corrupt counters.
	dup := postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+post.ID+"/comments", map[string]string{"body": "first comment"}, commenter.token)
	switch dup.Code {
	case http.StatusCreated:
		second := decodePostsCommentResponse(t, dup)
		if second.ID == first.ID {
			t.Fatal("duplicate comment reused the original id")
		}
		rec := postsRequest(t, env.router, http.MethodDelete,
			"/v1/comments/"+second.ID, nil, commenter.token)
		requirePostsStatus(t, rec, http.StatusNoContent)
	case http.StatusBadRequest:
		requirePostsError(t, dup, http.StatusBadRequest, "validation_failed")
	case http.StatusConflict:
		requirePostsError(t, dup, http.StatusConflict, "conflict")
	default:
		t.Fatalf("duplicate comment status = %d (%s)", dup.Code, dup.Body.String())
	}
	postsRequireCounters(t, env, postID, author.token, 0, 1)

	second := createPostsComment(t, env, post.ID, bystander.token, "second comment")
	postsRequireCounters(t, env, postID, author.token, 0, 2)

	firstPage := decodeCommentsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/posts/"+post.ID+"/comments?limit=1", nil, author.token))
	if len(firstPage.Items) != 1 {
		t.Fatalf("first comment page = %#v, want one item", firstPage.Items)
	}
	if firstPage.NextCursor == nil || *firstPage.NextCursor == "" {
		t.Fatalf("first comment page has no next_cursor: %#v", firstPage)
	}
	secondPage := decodeCommentsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/posts/"+post.ID+"/comments?limit=1&cursor="+url.QueryEscape(*firstPage.NextCursor), nil, author.token))
	if len(secondPage.Items) != 1 {
		t.Fatalf("second comment page = %#v, want one item", secondPage.Items)
	}
	if secondPage.Items[0].ID == firstPage.Items[0].ID {
		t.Fatal("cursor pagination repeated a comment")
	}
	if secondPage.NextCursor != nil && *secondPage.NextCursor != "" {
		t.Fatalf("last comment page next_cursor = %#v, want empty/null", secondPage.NextCursor)
	}
	seen := map[string]bool{firstPage.Items[0].ID: true, secondPage.Items[0].ID: true}
	if !seen[first.ID] || !seen[second.ID] {
		t.Fatalf("paged comment ids = %#v, want %s and %s", seen, first.ID, second.ID)
	}

	rec := postsRequest(t, env.router, http.MethodDelete,
		"/v1/comments/"+second.ID, nil, commenter.token)
	requirePostsError(t, rec, http.StatusNotFound, "not_found")
	rec = postsRequest(t, env.router, http.MethodDelete,
		"/v1/comments/"+first.ID, nil, commenter.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	postsRequireCounters(t, env, postID, author.token, 0, 1)

	// The post author may delete somebody else's comment.
	rec = postsRequest(t, env.router, http.MethodDelete,
		"/v1/comments/"+second.ID, nil, author.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	postsRequireCounters(t, env, postID, author.token, 0, 0)
	if rows := postsSQLCount(t, env.database, `
		SELECT count(*) FROM comments WHERE post_id = $1 AND deleted_at IS NULL`, postID); rows != 0 {
		t.Fatalf("live comment rows = %d, want 0", rows)
	}

	privateAuthor := seedPostsActor(t, env, "pst_cmt_d")
	postsSetVisibility(t, env.database, privateAuthor.id, "private")
	hidden := createPostsPost(t, env, privateAuthor.token, map[string]any{
		"body": "hidden", "visibility": "followers",
	})
	rec = postsRequest(t, env.router, http.MethodGet,
		"/v1/posts/"+hidden.ID+"/comments", nil, commenter.token)
	requirePostsError(t, rec, http.StatusNotFound, "not_found")
	rec = postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+hidden.ID+"/comments", map[string]string{"body": "snooping"}, commenter.token)
	requirePostsError(t, rec, http.StatusNotFound, "not_found")
	rec = postsRequest(t, env.router, http.MethodGet,
		"/v1/posts/"+uuid.NewString()+"/comments", nil, commenter.token)
	requirePostsError(t, rec, http.StatusNotFound, "not_found")
}

func TestPostAuthVerificationAndSuspension(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPostsEnv(t)
	normal := seedPostsActor(t, env, "pst_aut_a")
	unverified := seedPostsActor(t, env, "pst_aut_b")
	suspended := seedPostsActor(t, env, "pst_aut_c")

	post := createPostsPost(t, env, normal.token, map[string]any{
		"body": "auth target", "visibility": "public",
	})

	body := map[string]any{"body": "no token", "visibility": "public"}
	rec := postsRequest(t, env.router, http.MethodPost, "/v1/posts", body, "")
	requirePostsError(t, rec, http.StatusUnauthorized, "unauthorized")
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, "")
	requirePostsError(t, rec, http.StatusUnauthorized, "unauthorized")
	rec = postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+post.ID+"/comments", map[string]string{"body": "no token"}, "")
	requirePostsError(t, rec, http.StatusUnauthorized, "unauthorized")

	postsUnverify(t, env.database, unverified.id)
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts", body, unverified.token)
	payload := requirePostsError(t, rec, http.StatusForbidden, "forbidden")
	if reason, _ := payload.Error.Details["reason"].(string); reason != "email_unverified" {
		t.Fatalf("unverified reason = %q, want email_unverified", reason)
	}

	// Likes and comments are A (likes additionally S), so an unverified but
	// active account may use both.
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, unverified.token)
	requirePostsStatus(t, rec, http.StatusNoContent)
	_ = createPostsComment(t, env, post.ID, unverified.token, "unverified comment")

	postsSetStatus(t, env.database, suspended.id, "suspended")
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts", body, suspended.token)
	requirePostsError(t, rec, http.StatusForbidden, "forbidden")
	rec = postsRequest(t, env.router, http.MethodPost, "/v1/posts/"+post.ID+"/like", nil, suspended.token)
	requirePostsError(t, rec, http.StatusForbidden, "forbidden")
	_ = createPostsComment(t, env, post.ID, suspended.token, "suspended comment")

	for _, id := range []uuid.UUID{unverified.id, suspended.id} {
		if count := postsSQLCount(t, env.database, `
			SELECT count(*) FROM posts WHERE author_id = $1 AND deleted_at IS NULL`, id); count != 0 {
			t.Fatalf("rejected post create left %d posts for %s", count, id)
		}
	}
}
