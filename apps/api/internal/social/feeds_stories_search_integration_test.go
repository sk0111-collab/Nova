//go:build integration

package social_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/jobs"
	"github.com/nova/nova/apps/api/internal/notifications"
	"github.com/nova/nova/apps/api/internal/platform"
	"github.com/nova/nova/apps/api/internal/search"
	"github.com/nova/nova/apps/api/internal/social"
	"github.com/nova/nova/apps/api/internal/users"
)

// fsEnv wires every P8-T5/T6/T7 route against the real integration database.
// It reuses the post test fakes and actors (same package, same build tag) so
// only the additional routers are mounted here.
type fsEnv struct {
	// postsEnv supplies the actors, post helpers and object store.
	*postsEnv
	// router shadows postsEnv.router with the extended P8 router. Helpers
	// from posts_integration_test.go keep using the base router, which is
	// fine for login/post fixtures; all requests below use this one.
	router http.Handler
}

func newFSEnv(t *testing.T) *fsEnv {
	t.Helper()
	base := newPostsEnv(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run tests via make test-integration)", err)
	}

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Fatalf("parse Redis URL: %v", err)
	}
	rdb := redis.NewClient(redisOptions)
	t.Cleanup(func() { _ = rdb.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identity := auth.NewService(base.database, rdb, cfg, logger)
	profiles := users.NewService(base.database, identity, base.objects)
	socialService := social.NewService(base.database, base.objects, postsNoopNotifier{})
	postsHandler := social.NewHandler(socialService, identity.RequireAuth)
	pushService := notifications.NewService(base.database, platform.LogPusher{Logger: logger})

	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/users", users.NewHandler(profiles, identity.RequireAuth, postsHandler.RegisterUserPosts))
	router.Mount("/v1/posts", postsHandler)
	router.Mount("/v1/comments", social.NewCommentsHandler(socialService, identity.RequireAuth))
	router.Mount("/v1/feed", social.NewFeedHandler(socialService, identity.RequireAuth))
	router.Mount("/v1/stories", social.NewStoriesHandler(socialService, identity.RequireAuth))
	router.Mount("/v1/search", search.NewHandler(search.NewService(base.database), identity.RequireAuth))
	router.Mount("/v1/notifications", notifications.NewInboxHandler(pushService, identity.RequireAuth))
	return &fsEnv{postsEnv: base, router: router}
}

// ---------------------------------------------------------------------------
// Wire shapes and decoding helpers.
// ---------------------------------------------------------------------------

type fsStory struct {
	ID         string `json:"id"`
	AuthorID   string `json:"author_id"`
	StorageKey string `json:"storage_key"`
	Kind       string `json:"kind"`
	Audience   string `json:"audience"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	Viewed     bool   `json:"viewed"`
	URL        string `json:"url"`
}

var fsStoryFields = []string{
	"id", "author_id", "storage_key", "kind", "audience", "created_at",
	"expires_at", "viewed", "url",
}

type fsStoryGroup struct {
	AuthorID string    `json:"author_id"`
	Stories  []fsStory `json:"stories"`
}

type fsStoryFeed struct {
	Items []fsStoryGroup `json:"items"`
}

type fsStoryView struct {
	ViewerID string `json:"viewer_id"`
	ViewedAt string `json:"viewed_at"`
}

type fsSearchUser struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
}

var fsSearchUserFields = []string{"id", "username", "display_name", "avatar_url"}

type fsNotification struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"`
	ActorID    *string `json:"actor_id"`
	EntityType *string `json:"entity_type"`
	EntityID   *string `json:"entity_id"`
	CreatedAt  string  `json:"created_at"`
	ReadAt     *string `json:"read_at"`
}

var fsNotificationFields = []string{
	"id", "type", "actor_id", "entity_type", "entity_id", "created_at", "read_at",
}

type fsNotificationList struct {
	Items      []fsNotification `json:"items"`
	NextCursor *string          `json:"next_cursor"`
	Meta       struct {
		UnreadCount int `json:"unread_count"`
	} `json:"meta"`
}

// fsRequireExactKeys checks the exact key set of an already-decoded object.
func fsRequireExactKeys(t *testing.T, raw map[string]json.RawMessage, want ...string) {
	t.Helper()
	requirePostsJSONKeys(t, raw, want...)
	if len(raw) != len(want) {
		t.Fatalf("JSON fields = %d, want %d: %#v", len(raw), len(want), raw)
	}
}

// fsDecodeObject decodes one JSON object and checks its exact top-level keys.
func fsDecodeObject(t *testing.T, rec *httptest.ResponseRecorder, want ...string) map[string]json.RawMessage {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode JSON object: %v (%s)", err, rec.Body.String())
	}
	fsRequireExactKeys(t, raw, want...)
	return raw
}

// fsDecodeList decodes a list envelope and verifies every item's exact keys.
func fsDecodeList(t *testing.T, rec *httptest.ResponseRecorder, topKeys, itemKeys []string) []json.RawMessage {
	t.Helper()
	requirePostsStatus(t, rec, http.StatusOK)
	raw := fsDecodeObject(t, rec, topKeys...)
	var items []json.RawMessage
	if err := json.Unmarshal(raw["items"], &items); err != nil {
		t.Fatalf("decode items: %v (%s)", err, rec.Body.String())
	}
	for _, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil {
			t.Fatalf("decode list item: %v (%s)", err, item)
		}
		fsRequireExactKeys(t, fields, itemKeys...)
	}
	return items
}

func fsDecodePostsList(t *testing.T, rec *httptest.ResponseRecorder) postsListJSON {
	t.Helper()
	fsDecodeList(t, rec, []string{"items", "next_cursor"}, postsJSONFields)
	var list postsListJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode post list: %v (%s)", err, rec.Body.String())
	}
	return list
}

func fsDecodeStory(t *testing.T, rec *httptest.ResponseRecorder, status int) fsStory {
	t.Helper()
	requirePostsStatus(t, rec, status)
	fsDecodeObject(t, rec, fsStoryFields...)
	var story fsStory
	if err := json.Unmarshal(rec.Body.Bytes(), &story); err != nil {
		t.Fatalf("decode story: %v (%s)", err, rec.Body.String())
	}
	if story.ID == "" || story.AuthorID == "" {
		t.Fatalf("story missing ids: %s", rec.Body.String())
	}
	requirePostsTimestamp(t, story.CreatedAt)
	requirePostsTimestamp(t, story.ExpiresAt)
	return story
}

func fsDecodeStoryFeed(t *testing.T, rec *httptest.ResponseRecorder) fsStoryFeed {
	t.Helper()
	fsDecodeList(t, rec, []string{"items"}, []string{"author_id", "stories"})
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode story envelope: %v (%s)", err, rec.Body.String())
	}
	var rawGroups []map[string]json.RawMessage
	if err := json.Unmarshal(envelope["items"], &rawGroups); err != nil {
		t.Fatalf("decode story groups: %v (%s)", err, rec.Body.String())
	}
	for _, group := range rawGroups {
		var rawStories []map[string]json.RawMessage
		if err := json.Unmarshal(group["stories"], &rawStories); err != nil {
			t.Fatalf("decode grouped stories: %v (%s)", err, group["stories"])
		}
		for _, story := range rawStories {
			fsRequireExactKeys(t, story, fsStoryFields...)
		}
	}
	var feed fsStoryFeed
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode story feed: %v (%s)", err, rec.Body.String())
	}
	seen := make(map[string]bool)
	for _, group := range feed.Items {
		if seen[group.AuthorID] {
			t.Fatalf("story feed repeated author %s", group.AuthorID)
		}
		seen[group.AuthorID] = true
		for _, story := range group.Stories {
			if story.AuthorID != group.AuthorID {
				t.Fatalf("story %s grouped under %s but authored by %s", story.ID, group.AuthorID, story.AuthorID)
			}
			fsStoryFieldsAudit(t, story)
		}
	}
	return feed
}

func fsStoryFieldsAudit(t *testing.T, story fsStory) {
	t.Helper()
	requirePostsTimestamp(t, story.CreatedAt)
	requirePostsTimestamp(t, story.ExpiresAt)
	if story.StorageKey == "" || story.URL == "" {
		t.Fatalf("story has incomplete media fields: %#v", story)
	}
	if story.Kind != "image" && story.Kind != "video" {
		t.Fatalf("story kind = %q", story.Kind)
	}
	if story.Audience != "public" && story.Audience != "followers" {
		t.Fatalf("story audience = %q", story.Audience)
	}
}

func fsDecodeStoryViews(t *testing.T, rec *httptest.ResponseRecorder) []fsStoryView {
	t.Helper()
	fsDecodeList(t, rec, []string{"items"}, []string{"viewer_id", "viewed_at"})
	var list struct {
		Items []fsStoryView `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode story views: %v (%s)", err, rec.Body.String())
	}
	for _, view := range list.Items {
		requirePostsTimestamp(t, view.ViewedAt)
	}
	return list.Items
}

func fsDecodeSearchUsers(t *testing.T, rec *httptest.ResponseRecorder) []fsSearchUser {
	t.Helper()
	fsDecodeList(t, rec, []string{"items"}, fsSearchUserFields)
	var list struct {
		Items []fsSearchUser `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode user search: %v (%s)", err, rec.Body.String())
	}
	return list.Items
}

func fsDecodeNotifications(t *testing.T, rec *httptest.ResponseRecorder) fsNotificationList {
	t.Helper()
	requirePostsStatus(t, rec, http.StatusOK)
	raw := fsDecodeObject(t, rec, "items", "next_cursor", "meta")
	meta, ok := raw["meta"]
	if !ok {
		t.Fatal("notification list missing meta")
	}
	var metaFields map[string]json.RawMessage
	if err := json.Unmarshal(meta, &metaFields); err != nil {
		t.Fatalf("decode meta: %v (%s)", err, meta)
	}
	fsRequireExactKeys(t, metaFields, "unread_count")
	var items []json.RawMessage
	if err := json.Unmarshal(raw["items"], &items); err != nil {
		t.Fatalf("decode notification items: %v (%s)", err, rec.Body.String())
	}
	for _, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil {
			t.Fatalf("decode notification item: %v (%s)", err, item)
		}
		fsRequireExactKeys(t, fields, fsNotificationFields...)
	}
	var list fsNotificationList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode notification list: %v (%s)", err, rec.Body.String())
	}
	for _, item := range list.Items {
		requirePostsTimestamp(t, item.CreatedAt)
		if item.ReadAt != nil {
			requirePostsTimestamp(t, *item.ReadAt)
		}
	}
	return list
}

// ---------------------------------------------------------------------------
// Local fixture helpers.
// ---------------------------------------------------------------------------

func fsSetDisplayName(t *testing.T, env *fsEnv, id uuid.UUID, name string) {
	t.Helper()
	if _, err := env.database.Pool.Exec(context.Background(), `
		UPDATE user_profiles SET display_name = $1 WHERE user_id = $2`, name, id); err != nil {
		t.Fatalf("set display name: %v", err)
	}
}

// fsPutStoryObject mints a strict caller-owned public-bucket key with purpose
// "story" (purpose "post" is deliberately rejected by story creation).
func fsPutStoryObject(t *testing.T, env *fsEnv, owner uuid.UUID, ext string) string {
	t.Helper()
	key := postsObjectKey(owner, "story", ext)
	env.putPostsObject(t, key, postsContentTypeByExt[ext], postsObjectSize)
	return key
}

func fsCreateStory(t *testing.T, env *fsEnv, token string, owner uuid.UUID, kind, audience string) fsStory {
	t.Helper()
	ext := "png"
	if kind == "video" {
		ext = "mp4"
	}
	key := fsPutStoryObject(t, env, owner, ext)
	rec := postsRequest(t, env.router, http.MethodPost, "/v1/stories", map[string]any{
		"storage_key": key,
		"kind":        kind,
		"audience":    audience,
	}, token)
	return fsDecodeStory(t, rec, http.StatusCreated)
}

func fsStoryFeedIDs(feed fsStoryFeed) map[string]bool {
	ids := make(map[string]bool)
	for _, group := range feed.Items {
		for _, story := range group.Stories {
			ids[story.ID] = true
		}
	}
	return ids
}

func fsRequireStoryPresent(t *testing.T, ids map[string]bool, story fsStory) {
	t.Helper()
	if !ids[story.ID] {
		t.Fatalf("story feed missing %s (%#v)", story.ID, ids)
	}
}

func fsRequireStoryAbsent(t *testing.T, ids map[string]bool, story fsStory) {
	t.Helper()
	if ids[story.ID] {
		t.Fatalf("story feed leaked %s (%#v)", story.ID, ids)
	}
}

func fsStoryByID(feed fsStoryFeed, id string) (fsStory, bool) {
	for _, group := range feed.Items {
		for _, story := range group.Stories {
			if story.ID == id {
				return story, true
			}
		}
	}
	return fsStory{}, false
}

// fsExpireStories invokes the maintenance job reflectively so the assertion
// does not depend on its exact (int64, error) vs error return signature.
func fsExpireStories(t *testing.T, database *db.DB) {
	t.Helper()
	fn := reflect.ValueOf(jobs.ExpireStories)
	if fn.Kind() != reflect.Func || fn.Type().NumIn() != 2 {
		t.Fatalf("jobs.ExpireStories has unexpected signature: %s", fn.Type())
	}
	results := fn.Call([]reflect.Value{
		reflect.ValueOf(context.Background()), reflect.ValueOf(database),
	})
	errType := reflect.TypeOf((*error)(nil)).Elem()
	for _, result := range results {
		if result.Type().Implements(errType) && !result.IsNil() {
			t.Fatalf("jobs.ExpireStories: %v", result.Interface())
		}
	}
}

func fsNotificationIDs(t *testing.T, env *fsEnv, userID uuid.UUID, typ string) []uuid.UUID {
	t.Helper()
	rows, err := env.database.Pool.Query(context.Background(), `
		SELECT id FROM notifications WHERE user_id = $1 AND type = $2 ORDER BY created_at, id`,
		userID, typ)
	if err != nil {
		t.Fatalf("query notification ids: %v", err)
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan notification id: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate notification ids: %v", err)
	}
	return ids
}

func fsRequireReadState(t *testing.T, env *fsEnv, id uuid.UUID, wantRead bool) {
	t.Helper()
	var readAt *time.Time
	if err := env.database.Pool.QueryRow(context.Background(), `
		SELECT read_at FROM notifications WHERE id = $1`, id).Scan(&readAt); err != nil {
		t.Fatalf("load notification read_at: %v", err)
	}
	if (readAt != nil) != wantRead {
		t.Fatalf("notification %s read = %v, want %v", id, readAt != nil, wantRead)
	}
}

func fsSearchQuery(t *testing.T, env *fsEnv, path, query, token string) *httptest.ResponseRecorder {
	t.Helper()
	return postsRequest(t, env.router, http.MethodGet, path+"?q="+url.QueryEscape(query), nil, token)
}

// ---------------------------------------------------------------------------
// P8-T5: home and explore feeds.
// ---------------------------------------------------------------------------

func TestHomeAndExploreFeeds(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFSEnv(t)
	author := seedPostsActor(t, env.postsEnv, "fs_feed_a")
	viewer := seedPostsActor(t, env.postsEnv, "fs_feed_b")
	stranger := seedPostsActor(t, env.postsEnv, "fs_feed_c")
	blocked := seedPostsActor(t, env.postsEnv, "fs_feed_d")
	privateAuthor := seedPostsActor(t, env.postsEnv, "fs_feed_e")

	postsMakeAcceptedFollower(t, env.postsEnv, author, viewer)
	postsSetVisibility(t, env.database, author.id, "public")
	// The viewer follows (then blocks) the same account; block filtering must
	// win over the accepted-follow row.
	postsMakeAcceptedFollower(t, env.postsEnv, blocked, viewer)
	postsSetVisibility(t, env.database, blocked.id, "public")
	postsBlockUser(t, env.postsEnv, viewer, blocked)
	postsSetVisibility(t, env.database, privateAuthor.id, "private")

	authorPublic := createPostsPost(t, env.postsEnv, author.token, map[string]any{
		"body": "home and explore author public #feednova", "visibility": "public",
	})
	authorFollowers := createPostsPost(t, env.postsEnv, author.token, map[string]any{
		"body": "home only followers", "visibility": "followers",
	})
	selfPost := createPostsPost(t, env.postsEnv, viewer.token, map[string]any{
		"body": "home self #feednova", "visibility": "public",
	})
	strangerPublic := createPostsPost(t, env.postsEnv, stranger.token, map[string]any{
		"body": "explore stranger public #feednova", "visibility": "public",
	})
	strangerFollowers := createPostsPost(t, env.postsEnv, stranger.token, map[string]any{
		"body": "stranger followers #feednova", "visibility": "followers",
	})
	blockedPost := createPostsPost(t, env.postsEnv, blocked.token, map[string]any{
		"body": "blocked author public #feednova", "visibility": "public",
	})
	privatePost := createPostsPost(t, env.postsEnv, privateAuthor.token, map[string]any{
		"body": "private profile public post #feednova", "visibility": "public",
	})

	home := fsDecodePostsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/feed/home", nil, viewer.token))
	requirePostsListContains(t, home.Items, authorPublic.ID, authorFollowers.ID, selfPost.ID)
	requirePostsListExcludes(t, home.Items, strangerPublic.ID, strangerFollowers.ID,
		blockedPost.ID, privatePost.ID)

	// Self posts are always visible, including a caller's own followers post.
	authorHome := fsDecodePostsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/feed/home", nil, author.token))
	requirePostsListContains(t, authorHome.Items, authorPublic.ID, authorFollowers.ID)
	requirePostsListExcludes(t, authorHome.Items, selfPost.ID, strangerPublic.ID, privatePost.ID)

	explore := fsDecodePostsList(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/feed/explore", nil, viewer.token))
	requirePostsListContains(t, explore.Items, authorPublic.ID, selfPost.ID, strangerPublic.ID)
	requirePostsListExcludes(t, explore.Items, authorFollowers.ID, strangerFollowers.ID,
		blockedPost.ID, privatePost.ID)

	for _, kind := range []string{"home", "explore"} {
		t.Run(kind+"_cursor", func(t *testing.T) {
			path := "/v1/feed/" + kind
			first := fsDecodePostsList(t, postsRequest(t, env.router, http.MethodGet,
				path+"?limit=1", nil, viewer.token))
			if len(first.Items) != 1 {
				t.Fatalf("first page = %#v, want one item", first.Items)
			}
			if first.NextCursor == nil || *first.NextCursor == "" {
				t.Fatalf("first page has no next_cursor: %#v", first)
			}
			second := fsDecodePostsList(t, postsRequest(t, env.router, http.MethodGet,
				path+"?limit=1&cursor="+url.QueryEscape(*first.NextCursor), nil, viewer.token))
			if len(second.Items) != 1 {
				t.Fatalf("second page = %#v, want one item", second.Items)
			}
			if second.Items[0].ID == first.Items[0].ID {
				t.Fatal("cursor pagination repeated a post")
			}
			if second.NextCursor != nil && *second.NextCursor == *first.NextCursor {
				t.Fatal("cursor pagination repeated next_cursor")
			}
		})
	}

	// The planner checks run after a larger seed so the index choice is not
	// an artefact of a handful of rows. The queries are the representative
	// keyset shapes behind the feed handlers: per-author lookup for home and
	// public partial-index ordering for explore.
	fsSeedPlanPosts(t, env, author.id, 5000)
	homePlan := fsExplainPlan(t, env, `
		SELECT p.id FROM posts p
		WHERE p.author_id = ANY($1::uuid[]) AND p.deleted_at IS NULL
		ORDER BY p.created_at DESC, p.id DESC LIMIT 11`,
		[]uuid.UUID{author.id, viewer.id, blocked.id})
	if strings.Contains(homePlan, "Seq Scan on posts") {
		t.Fatalf("home feed plan contains a Seq Scan on posts:\n%s", homePlan)
	}
	explorePlan := fsExplainPlan(t, env, `
		SELECT p.id FROM posts p JOIN users u ON u.id = p.author_id
		WHERE p.deleted_at IS NULL AND p.visibility = 'public'
		  AND u.visibility = 'public' AND u.status <> 'deleted'
		ORDER BY p.created_at DESC, p.id DESC LIMIT 11`)
	if strings.Contains(explorePlan, "Seq Scan on posts") {
		t.Fatalf("explore feed plan contains a Seq Scan on posts:\n%s", explorePlan)
	}
}

func fsSeedPlanPosts(t *testing.T, env *fsEnv, authorID uuid.UUID, count int) {
	t.Helper()
	if _, err := env.database.Pool.Exec(context.Background(), `
		INSERT INTO posts (author_id, body, visibility, created_at)
		SELECT $1, 'plan filler ' || g, 'public', now() - (g || ' minutes')::interval
		FROM generate_series(1, $2) g`, authorID, count); err != nil {
		t.Fatalf("seed plan rows: %v", err)
	}
	// VACUUM ANALYZE refreshes planner stats and the visibility map so the
	// covering partial indexes can be used as an index-only scan, as they are
	// on an autovacuumed production table rather than a freshly seeded one.
	if _, err := env.database.Pool.Exec(context.Background(), `VACUUM ANALYZE posts`); err != nil {
		t.Fatalf("vacuum analyze posts: %v", err)
	}
}

func fsExplainPlan(t *testing.T, env *fsEnv, query string, args ...any) string {
	t.Helper()
	rows, err := env.database.Pool.Query(context.Background(),
		"EXPLAIN (ANALYZE, BUFFERS) "+query, args...)
	if err != nil {
		t.Fatalf("explain query: %v (query: %s)", err, query)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("scan explain row: %v", err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate explain rows: %v", err)
	}
	return plan.String()
}

// ---------------------------------------------------------------------------
// P8-T6: stories, views, BOLA and expiry.
// ---------------------------------------------------------------------------

func TestStoriesFeedViewsExpiryAndBOLA(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFSEnv(t)
	viewer := seedPostsActor(t, env.postsEnv, "fs_story_a")
	friend := seedPostsActor(t, env.postsEnv, "fs_story_b")
	stranger := seedPostsActor(t, env.postsEnv, "fs_story_c")
	blocked := seedPostsActor(t, env.postsEnv, "fs_story_d")
	foreign := seedPostsActor(t, env.postsEnv, "fs_story_e")
	unverified := seedPostsActor(t, env.postsEnv, "fs_story_f")
	suspended := seedPostsActor(t, env.postsEnv, "fs_story_g")

	postsMakeAcceptedFollower(t, env.postsEnv, friend, viewer)
	postsSetVisibility(t, env.database, friend.id, "public")
	postsBlockUser(t, env.postsEnv, viewer, blocked)

	selfStory := fsCreateStory(t, env, viewer.token, viewer.id, "image", "public")
	friendFollowers := fsCreateStory(t, env, friend.token, friend.id, "image", "followers")
	friendPublic := fsCreateStory(t, env, friend.token, friend.id, "image", "public")
	strangerPublic := fsCreateStory(t, env, stranger.token, stranger.id, "image", "public")
	strangerFollowers := fsCreateStory(t, env, stranger.token, stranger.id, "image", "followers")
	blockedPublic := fsCreateStory(t, env, blocked.token, blocked.id, "image", "public")

	feed := fsDecodeStoryFeed(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/stories/feed", nil, viewer.token))
	ids := fsStoryFeedIDs(feed)
	fsRequireStoryPresent(t, ids, selfStory)
	fsRequireStoryPresent(t, ids, friendFollowers)
	fsRequireStoryPresent(t, ids, friendPublic)
	fsRequireStoryPresent(t, ids, strangerPublic)
	fsRequireStoryAbsent(t, ids, strangerFollowers)
	fsRequireStoryAbsent(t, ids, blockedPublic)
	for _, group := range feed.Items {
		if group.AuthorID == blocked.id.String() {
			t.Fatal("story feed leaked a blocked author group")
		}
		for _, story := range group.Stories {
			if story.Viewed {
				t.Fatalf("story %s viewed before any view", story.ID)
			}
		}
	}

	// Viewing twice is idempotent and flips only that story's viewed flag.
	for i := 0; i < 2; i++ {
		rec := postsRequest(t, env.router, http.MethodPost,
			"/v1/stories/"+friendPublic.ID+"/view", nil, viewer.token)
		if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
			t.Fatalf("view status = %d, want 204 or 200 (%s)", rec.Code, rec.Body.String())
		}
	}
	views := fsDecodeStoryViews(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/stories/"+friendPublic.ID+"/views", nil, friend.token))
	if len(views) != 1 || views[0].ViewerID != viewer.id.String() {
		t.Fatalf("story views = %#v, want one view by %s", views, viewer.id)
	}
	requirePostsError(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/stories/"+friendPublic.ID+"/views", nil, viewer.token),
		http.StatusNotFound, "not_found")

	feed = fsDecodeStoryFeed(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/stories/feed", nil, viewer.token))
	viewed, ok := fsStoryByID(feed, friendPublic.ID)
	if !ok || !viewed.Viewed {
		t.Fatalf("viewed story missing or flag not set: %#v", viewed)
	}
	for _, story := range []fsStory{selfStory, friendFollowers, strangerPublic} {
		current, ok := fsStoryByID(feed, story.ID)
		if !ok || current.Viewed {
			t.Fatalf("story %s viewed flag = %v, want false", story.ID, current.Viewed)
		}
	}

	t.Run("media_key_validation", func(t *testing.T) {
		foreignKey := fsPutStoryObject(t, env, foreign.id, "png")
		cases := []struct {
			name   string
			key    string
			status int
		}{
			{name: "malformed", key: "not-a-storage-key", status: http.StatusBadRequest},
			{name: "foreign_owner", key: foreignKey, status: http.StatusBadRequest},
			{name: "missing_object", key: postsObjectKey(viewer.id, "story", "png"), status: http.StatusNotFound},
		}
		for _, tc := range cases {
			rec := postsRequest(t, env.router, http.MethodPost, "/v1/stories", map[string]any{
				"storage_key": tc.key, "kind": "image", "audience": "public",
			}, viewer.token)
			wantCode := "validation_failed"
			if tc.status == http.StatusNotFound {
				wantCode = "not_found"
			}
			requirePostsError(t, rec, tc.status, wantCode)
		}
	})

	t.Run("create_requires_verified_active", func(t *testing.T) {
		postsUnverify(t, env.database, unverified.id)
		postsSetStatus(t, env.database, suspended.id, "suspended")
		for _, actor := range []postsActor{unverified, suspended} {
			key := fsPutStoryObject(t, env, actor.id, "png")
			rec := postsRequest(t, env.router, http.MethodPost, "/v1/stories", map[string]any{
				"storage_key": key, "kind": "image", "audience": "public",
			}, actor.token)
			requirePostsError(t, rec, http.StatusForbidden, "forbidden")
		}
	})

	requirePostsError(t, postsRequest(t, env.router, http.MethodDelete,
		"/v1/stories/"+friendPublic.ID, nil, viewer.token), http.StatusNotFound, "not_found")
	deleted := postsRequest(t, env.router, http.MethodDelete,
		"/v1/stories/"+friendPublic.ID, nil, friend.token)
	if deleted.Code != http.StatusNoContent && deleted.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 204 or 200 (%s)", deleted.Code, deleted.Body.String())
	}
	feed = fsDecodeStoryFeed(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/stories/feed", nil, viewer.token))
	fsRequireStoryAbsent(t, fsStoryFeedIDs(feed), friendPublic)

	if _, err := env.database.Pool.Exec(context.Background(), `
		UPDATE stories SET expires_at = now() - interval '1 minute' WHERE id = $1`,
		uuid.MustParse(strangerPublic.ID)); err != nil {
		t.Fatalf("backdate story expiry: %v", err)
	}
	fsExpireStories(t, env.database)
	feed = fsDecodeStoryFeed(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/stories/feed", nil, viewer.token))
	fsRequireStoryAbsent(t, fsStoryFeedIDs(feed), strangerPublic)
	fsRequireStoryPresent(t, fsStoryFeedIDs(feed), selfStory)
	if rows := postsSQLCount(t, env.database,
		`SELECT count(*) FROM stories WHERE id = $1`, uuid.MustParse(strangerPublic.ID)); rows != 0 {
		t.Fatalf("expired story rows = %d, want 0 (hard delete)", rows)
	}
}

// ---------------------------------------------------------------------------
// P8-T7: user, post and hashtag search.
// ---------------------------------------------------------------------------

func TestSearchUsersPostsHashtags(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFSEnv(t)
	caller := seedPostsActor(t, env.postsEnv, "fs_srch_usr_a")
	byUsername := seedPostsActor(t, env.postsEnv, "fs_srch_pfx")
	byDisplay := seedPostsActor(t, env.postsEnv, "fs_srch_sub")
	blocked := seedPostsActor(t, env.postsEnv, "fs_srch_blk")
	suspended := seedPostsActor(t, env.postsEnv, "fs_srch_sus")
	deleted := seedPostsActor(t, env.postsEnv, "fs_srch_del")
	postAuthor := seedPostsActor(t, env.postsEnv, "fs_srch_post")
	privateAuthor := seedPostsActor(t, env.postsEnv, "fs_srch_priv")
	blockedAuthor := seedPostsActor(t, env.postsEnv, "fs_srch_bau")

	fsSetDisplayName(t, env, byUsername.id, "prefixmeteor")
	fsSetDisplayName(t, env, byDisplay.id, "zephyrunique")
	fsSetDisplayName(t, env, blocked.id, "blockedmeteor")
	fsSetDisplayName(t, env, suspended.id, "suspendedmeteor")
	fsSetDisplayName(t, env, deleted.id, "deletedmeteor")
	postsSetVisibility(t, env.database, privateAuthor.id, "private")

	userIDSet := func(items []fsSearchUser) map[string]bool {
		ids := make(map[string]bool, len(items))
		for _, item := range items {
			ids[item.ID] = true
		}
		return ids
	}
	fsRequireUser := func(items []fsSearchUser, id string) {
		t.Helper()
		if !userIDSet(items)[id] {
			t.Fatalf("user search missing %s: %#v", id, items)
		}
	}
	fsRequireNoUser := func(items []fsSearchUser, id string) {
		t.Helper()
		if userIDSet(items)[id] {
			t.Fatalf("user search leaked %s: %#v", id, items)
		}
	}

	for _, tc := range []struct {
		name string
		q    string
		id   string
	}{
		{name: "username_prefix", q: "fs_srch_pfx", id: byUsername.id.String()},
		{name: "display_name_prefix", q: "prefixm", id: byUsername.id.String()},
		{name: "username_trigram", q: "srch_sub", id: byDisplay.id.String()},
		{name: "display_name_trigram", q: "zephyru", id: byDisplay.id.String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsRequireUser(fsDecodeSearchUsers(t,
				fsSearchQuery(t, env, "/v1/search/users", tc.q, caller.token)), tc.id)
		})
	}

	postsBlockUser(t, env.postsEnv, caller, blocked)
	postsSetStatus(t, env.database, suspended.id, "suspended")
	postsSetStatus(t, env.database, deleted.id, "deleted")
	for _, tc := range []struct {
		name string
		q    string
		id   string
	}{
		{name: "blocked", q: "blockedmeteor", id: blocked.id.String()},
		{name: "suspended", q: "suspendedmeteor", id: suspended.id.String()},
		{name: "deleted", q: "deletedmeteor", id: deleted.id.String()},
	} {
		t.Run("exclude_"+tc.name, func(t *testing.T) {
			fsRequireNoUser(fsDecodeSearchUsers(t,
				fsSearchQuery(t, env, "/v1/search/users", tc.q, caller.token)), tc.id)
		})
	}

	needle := "QuasarLactose"
	publicPost := createPostsPost(t, env.postsEnv, postAuthor.token, map[string]any{
		"body": needle + " #searchnova", "visibility": "public",
	})
	privatePost := createPostsPost(t, env.postsEnv, privateAuthor.token, map[string]any{
		"body": needle + " private profile", "visibility": "public",
	})
	followersPost := createPostsPost(t, env.postsEnv, postAuthor.token, map[string]any{
		"body": needle + " followers only", "visibility": "followers",
	})
	blockedPost := createPostsPost(t, env.postsEnv, blockedAuthor.token, map[string]any{
		"body": needle + " blocked author", "visibility": "public",
	})
	postsBlockUser(t, env.postsEnv, caller, blockedAuthor)

	postResults := fsDecodePostsList(t, fsSearchQuery(t, env, "/v1/search/posts", needle, caller.token))
	requirePostsListContains(t, postResults.Items, publicPost.ID)
	requirePostsListExcludes(t, postResults.Items, privatePost.ID, followersPost.ID, blockedPost.ID)

	// Hashtag routes return the same Page<Post> shape as post search and
	// accept both a bare tag and a leading '#'.
	for _, tag := range []string{"searchnova", "#searchnova"} {
		t.Run("hashtag_"+tag, func(t *testing.T) {
			results := fsDecodePostsList(t, fsSearchQuery(t, env,
				"/v1/search/hashtags/"+url.PathEscape(tag), "", caller.token))
			requirePostsListContains(t, results.Items, publicPost.ID)
			requirePostsListExcludes(t, results.Items, privatePost.ID, followersPost.ID, blockedPost.ID)
		})
	}
}

// ---------------------------------------------------------------------------
// Notification inbox (Section 8.8).
// ---------------------------------------------------------------------------

func TestNotificationInbox(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newFSEnv(t)
	author := seedPostsActor(t, env.postsEnv, "fs_ntf_a")
	liker := seedPostsActor(t, env.postsEnv, "fs_ntf_b")
	commenter := seedPostsActor(t, env.postsEnv, "fs_ntf_c")
	other := seedPostsActor(t, env.postsEnv, "fs_ntf_d")
	otherActor := seedPostsActor(t, env.postsEnv, "fs_ntf_e")

	post := createPostsPost(t, env.postsEnv, author.token, map[string]any{
		"body": "notification target", "visibility": "public",
	})
	requirePostsStatus(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+post.ID+"/like", nil, liker.token), http.StatusNoContent)
	comment := createPostsComment(t, env.postsEnv, post.ID, commenter.token, "first notification comment")

	inbox := fsDecodeNotifications(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/notifications", nil, author.token))
	wantUnread := postsSQLCount(t, env.database, `SELECT count(*) FROM notifications WHERE user_id = $1`, author.id)
	if inbox.Meta.UnreadCount != wantUnread || wantUnread < 2 {
		t.Fatalf("unread_count = %d, want %d (at least 2)", inbox.Meta.UnreadCount, wantUnread)
	}
	if len(inbox.Items) != wantUnread {
		t.Fatalf("notification items = %d, want %d", len(inbox.Items), wantUnread)
	}
	byType := make(map[string]fsNotification)
	for _, item := range inbox.Items {
		if item.ActorID == nil || item.Type == "" || item.EntityType == nil || item.EntityID == nil {
			t.Fatalf("incomplete notification: %#v", item)
		}
		if item.ReadAt != nil {
			t.Fatalf("new notification already read: %#v", item)
		}
		byType[item.Type] = item
	}
	likeRow, ok := byType["like"]
	if !ok || likeRow.ActorID == nil || *likeRow.ActorID != liker.id.String() ||
		*likeRow.EntityType != "post" || *likeRow.EntityID != post.ID {
		t.Fatalf("like notification = %#v", likeRow)
	}
	commentRow, ok := byType["comment"]
	if !ok || commentRow.ActorID == nil || *commentRow.ActorID != commenter.id.String() ||
		*commentRow.EntityType != "comment" || *commentRow.EntityID != comment.ID {
		t.Fatalf("comment notification = %#v", commentRow)
	}

	// Mark every row read.
	readAll := postsRequest(t, env.router, http.MethodPost, "/v1/notifications/read", map[string]any{}, author.token)
	if readAll.Code != http.StatusNoContent && readAll.Code != http.StatusOK {
		t.Fatalf("read-all status = %d (%s)", readAll.Code, readAll.Body.String())
	}
	inbox = fsDecodeNotifications(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/notifications", nil, author.token))
	if inbox.Meta.UnreadCount != 0 {
		t.Fatalf("unread_count after read-all = %d, want 0", inbox.Meta.UnreadCount)
	}
	for _, item := range inbox.Items {
		if item.ReadAt == nil {
			t.Fatalf("notification %s still unread after read-all", item.ID)
		}
	}

	// Two fresh notifications with distinct timestamps; up_to_id marks the
	// older one (and anything below it) read but leaves the newer one unread.
	// Unlike first: a repeated like is intentionally idempotent and would not
	// create a second notification.
	requirePostsStatus(t, postsRequest(t, env.router, http.MethodDelete,
		"/v1/posts/"+post.ID+"/like", nil, liker.token), http.StatusNoContent)
	requirePostsStatus(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+post.ID+"/like", nil, liker.token), http.StatusNoContent)
	_ = createPostsComment(t, env.postsEnv, post.ID, commenter.token, "second notification comment")
	likeIDs := fsNotificationIDs(t, env, author.id, "like")
	commentIDs := fsNotificationIDs(t, env, author.id, "comment")
	if len(likeIDs) < 2 || len(commentIDs) < 2 {
		t.Fatalf("second-round notifications: likes=%d comments=%d", len(likeIDs), len(commentIDs))
	}
	older := likeIDs[len(likeIDs)-1]
	newer := commentIDs[len(commentIDs)-1]
	if _, err := env.database.Pool.Exec(context.Background(), `
		UPDATE notifications SET created_at = now() - interval '1 hour' WHERE id = $1`, older); err != nil {
		t.Fatalf("backdate notification: %v", err)
	}

	scoped := postsRequest(t, env.router, http.MethodPost, "/v1/notifications/read",
		map[string]any{"up_to_id": older.String()}, author.token)
	if scoped.Code != http.StatusNoContent && scoped.Code != http.StatusOK {
		t.Fatalf("scoped read status = %d (%s)", scoped.Code, scoped.Body.String())
	}
	inbox = fsDecodeNotifications(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/notifications", nil, author.token))
	if inbox.Meta.UnreadCount != 1 {
		t.Fatalf("unread_count after up_to_id = %d, want 1", inbox.Meta.UnreadCount)
	}
	fsRequireReadState(t, env, older, true)
	fsRequireReadState(t, env, newer, false)

	// Another user's notification id must not advance this caller's cursor.
	otherPost := createPostsPost(t, env.postsEnv, other.token, map[string]any{
		"body": "other user post", "visibility": "public",
	})
	requirePostsStatus(t, postsRequest(t, env.router, http.MethodPost,
		"/v1/posts/"+otherPost.ID+"/like", nil, otherActor.token), http.StatusNoContent)
	foreignIDs := fsNotificationIDs(t, env, other.id, "like")
	if len(foreignIDs) != 1 {
		t.Fatalf("other user notification ids = %#v, want one", foreignIDs)
	}
	cross := postsRequest(t, env.router, http.MethodPost, "/v1/notifications/read",
		map[string]any{"up_to_id": foreignIDs[0].String()}, author.token)
	if cross.Code != http.StatusNoContent && cross.Code != http.StatusOK {
		t.Fatalf("cross-user read status = %d (%s)", cross.Code, cross.Body.String())
	}
	inbox = fsDecodeNotifications(t, postsRequest(t, env.router, http.MethodGet,
		"/v1/notifications", nil, author.token))
	if inbox.Meta.UnreadCount != 1 {
		t.Fatalf("unread_count after foreign up_to_id = %d, want 1", inbox.Meta.UnreadCount)
	}
	fsRequireReadState(t, env, newer, false)
	fsRequireReadState(t, env, foreignIDs[0], false)
}
