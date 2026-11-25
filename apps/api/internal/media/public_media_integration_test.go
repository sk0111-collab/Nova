//go:build integration

package media_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	"github.com/nova/nova/apps/api/internal/media"
)

// The public-media fake is deliberately separate from fakeBlob in
// attachments_integration_test.go: public objects carry a content type and
// plaintext-like bytes so complete can inspect their magic prefix.
type publicMediaObject struct {
	contentType string
	body        []byte
}

type publicPresignRecord struct {
	key         string
	contentType string
	ttl         time.Duration
}

type publicBlobStore struct {
	mu        sync.Mutex
	objects   map[string]publicMediaObject
	presigned []publicPresignRecord
	reads     []string
}

func newPublicBlobStore() *publicBlobStore {
	return &publicBlobStore{objects: make(map[string]publicMediaObject)}
}

func (s *publicBlobStore) put(key, contentType string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = publicMediaObject{contentType: contentType, body: append([]byte(nil), body...)}
}

func (s *publicBlobStore) presign(_ context.Context, key, contentType string, ttl time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presigned = append(s.presigned, publicPresignRecord{key: key, contentType: contentType, ttl: ttl})
	return "https://blob.test/public/" + url.PathEscape(key), nil
}

func (s *publicBlobStore) object(_ context.Context, key string) (string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	object, ok := s.objects[key]
	if !ok {
		return "", 0, fmt.Errorf("public object not found: %s", key)
	}
	return object.contentType, int64(len(object.body)), nil
}

func (s *publicBlobStore) prefix(_ context.Context, key string, limit int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	object, ok := s.objects[key]
	if !ok {
		return nil, fmt.Errorf("public object not found: %s", key)
	}
	s.reads = append(s.reads, key)
	if limit < 0 {
		limit = 0
	}
	if limit > int64(len(object.body)) {
		limit = int64(len(object.body))
	}
	return append([]byte(nil), object.body[:int(limit)]...), nil
}

func (s *publicBlobStore) presignContentType(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, record := range s.presigned {
		if record.key == key {
			return record.contentType, true
		}
	}
	return "", false
}

func (s *publicBlobStore) prefixRead(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, recorded := range s.reads {
		if recorded == key {
			return true
		}
	}
	return false
}

// The stated PublicBlob contract does not fix the integer width of the prefix
// limit. Both adapters share one store, so the fake records the same bytes
// whichever width the interface declares, and the service picks the match.
type publicBlobIntLimit struct{ store *publicBlobStore }

func (f *publicBlobIntLimit) PresignPublicPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, error) {
	return f.store.presign(ctx, key, contentType, ttl)
}

func (f *publicBlobIntLimit) PublicObject(ctx context.Context, key string) (string, int64, error) {
	return f.store.object(ctx, key)
}

func (f *publicBlobIntLimit) PublicReadPrefix(ctx context.Context, key string, limit int) ([]byte, error) {
	return f.store.prefix(ctx, key, int64(limit))
}

func (f *publicBlobIntLimit) PublicURL(key string) string {
	return "https://blob.test/public/" + key
}

type publicBlobInt64Limit struct{ store *publicBlobStore }

func (f *publicBlobInt64Limit) PresignPublicPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, error) {
	return f.store.presign(ctx, key, contentType, ttl)
}

func (f *publicBlobInt64Limit) PublicObject(ctx context.Context, key string) (string, int64, error) {
	return f.store.object(ctx, key)
}

func (f *publicBlobInt64Limit) PublicReadPrefix(ctx context.Context, key string, limit int64) ([]byte, error) {
	return f.store.prefix(ctx, key, limit)
}

func (f *publicBlobInt64Limit) PublicURL(key string) string {
	return "https://blob.test/public/" + key
}

func publicBlobForService(t *testing.T, store *publicBlobStore) media.PublicBlob {
	t.Helper()
	if blob, ok := any(&publicBlobIntLimit{store: store}).(media.PublicBlob); ok {
		return blob
	}
	if blob, ok := any(&publicBlobInt64Limit{store: store}).(media.PublicBlob); ok {
		return blob
	}
	t.Fatal("public blob fake does not implement media.PublicBlob")
	return nil
}

type publicMediaEnv struct {
	router   http.Handler
	cfg      *config.Config
	database *db.DB
	blob     *publicBlobStore
}

func newPublicMediaTestEnv(t *testing.T) *publicMediaEnv {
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
	store := newPublicBlobStore()
	service := media.NewPublicService(database, publicBlobForService(t, store))

	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/media", media.NewPublicHandler(service, identity.RequireAuth))
	return &publicMediaEnv{router: router, cfg: cfg, database: database, blob: store}
}

func seedPublicMediaUser(t *testing.T, env *publicMediaEnv, label string) (uuid.UUID, string) {
	t.Helper()
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	username := label + "_" + suffix
	if len(username) > 30 {
		username = username[:30]
	}
	email := username + "@example.test"
	userID := seedMediaUser(t, env.database, email, username)
	t.Cleanup(func() {
		_, _ = env.database.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
	})
	return userID, email
}

type publicMediaUploadResponse struct {
	UploadURL  string `json:"upload_url"`
	StorageKey string `json:"storage_key"`
}

func publicMediaUpload(t *testing.T, router http.Handler, token, contentType, purpose string, size int64) publicMediaUploadResponse {
	t.Helper()
	rec := mediaRequest(t, router, http.MethodPost, "/v1/media/upload", token, map[string]any{
		"content_type": contentType,
		"size":         size,
		"purpose":      purpose,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("public upload status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body publicMediaUploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode public upload: %v", err)
	}
	if body.UploadURL == "" || body.StorageKey == "" {
		t.Fatalf("public upload body = %#v", body)
	}
	return body
}

func publicMediaComplete(t *testing.T, router http.Handler, token, storageKey string) *httptest.ResponseRecorder {
	t.Helper()
	return mediaRequest(t, router, http.MethodPost, "/v1/media/complete", token,
		map[string]string{"storage_key": storageKey})
}

type publicMediaErrorResponse struct {
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func decodePublicMediaError(t *testing.T, rec *httptest.ResponseRecorder) publicMediaErrorResponse {
	t.Helper()
	var payload publicMediaErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error envelope (status %d): %v; body=%s", rec.Code, err, rec.Body.String())
	}
	if payload.Error.Code == "" {
		t.Fatalf("missing error envelope: status=%d body=%s", rec.Code, rec.Body.String())
	}
	return payload
}

func requirePublicMediaError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) publicMediaErrorResponse {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, status, rec.Body.String())
	}
	payload := decodePublicMediaError(t, rec)
	if payload.Error.Code != code {
		t.Fatalf("error code = %q, want %q (body=%s)", payload.Error.Code, code, rec.Body.String())
	}
	return payload
}

var publicMediaMagic = map[string][]byte{
	"image/jpeg": {0xff, 0xd8, 0xff, 0xe0},
	"image/png":  {0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a},
	"image/webp": {'R', 'I', 'F', 'F', 0x00, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P'},
	"video/mp4":  {0x00, 0x00, 0x00, 0x00, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'},
}

func publicMediaBytes(t *testing.T, contentType string, size int64) []byte {
	t.Helper()
	magic, ok := publicMediaMagic[contentType]
	if !ok {
		t.Fatalf("no magic-byte fixture for %s", contentType)
	}
	if size < int64(len(magic)) {
		t.Fatalf("size %d is smaller than the %s magic prefix", size, contentType)
	}
	body := make([]byte, size)
	copy(body, magic)
	for i := len(magic); i < len(body); i++ {
		body[i] = byte(i)
	}
	return body
}

var publicMediaExtension = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
	"video/mp4":  "mp4",
}

func requirePublicStorageKey(t *testing.T, key string, userID uuid.UUID, purpose string, size int64, ext string) {
	t.Helper()
	prefix := fmt.Sprintf("media/%s/%s/%d/", userID.String(), purpose, size)
	if !strings.HasPrefix(key, prefix) {
		t.Fatalf("storage key %q does not start with %q", key, prefix)
	}
	rest := strings.TrimPrefix(key, prefix)
	if !strings.HasSuffix(rest, "."+ext) {
		t.Fatalf("storage key %q does not end with .%s", key, ext)
	}
	idPart := strings.TrimSuffix(rest, "."+ext)
	if strings.Contains(idPart, "/") {
		t.Fatalf("storage key %q has extra path segments", key)
	}
	if _, err := uuid.Parse(idPart); err != nil {
		t.Fatalf("storage key %q has invalid UUID segment %q: %v", key, idPart, err)
	}
}

func TestPublicMediaUploadCompleteHappyPath(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	userID, email := seedPublicMediaUser(t, env, "pm_happy")
	token := mediaLogin(t, env.router, env.cfg, email)

	cases := []struct {
		name        string
		contentType string
		purpose     string
		size        int64
	}{
		{name: "jpeg", contentType: "image/jpeg", purpose: "post", size: 64},
		{name: "png", contentType: "image/png", purpose: "story", size: 96},
		{name: "webp", contentType: "image/webp", purpose: "post", size: 128},
		{name: "mp4", contentType: "video/mp4", purpose: "story", size: 160},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upload := publicMediaUpload(t, env.router, token, tc.contentType, tc.purpose, tc.size)
			requirePublicStorageKey(t, upload.StorageKey, userID, tc.purpose, tc.size, publicMediaExtension[tc.contentType])
			if signedType, ok := env.blob.presignContentType(upload.StorageKey); !ok || signedType != tc.contentType {
				t.Fatalf("presigned content type for %s = %q (recorded=%v), want %q",
					upload.StorageKey, signedType, ok, tc.contentType)
			}

			env.blob.put(upload.StorageKey, tc.contentType, publicMediaBytes(t, tc.contentType, tc.size))
			rec := publicMediaComplete(t, env.router, token, upload.StorageKey)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("complete status = %d (%s)", rec.Code, rec.Body.String())
			}
			if !env.blob.prefixRead(upload.StorageKey) {
				t.Fatalf("complete did not inspect magic bytes for %s", upload.StorageKey)
			}
		})
	}
}

func TestPublicMediaCompleteRejectsSpoofedContentType(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	_, email := seedPublicMediaUser(t, env, "pm_spoof")
	token := mediaLogin(t, env.router, env.cfg, email)

	cases := []struct {
		name     string
		declared string
		actual   string
	}{
		{name: "png_declared_jpeg_bytes", declared: "image/png", actual: "image/jpeg"},
		{name: "mp4_declared_png_bytes", declared: "video/mp4", actual: "image/png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const size = int64(64)
			upload := publicMediaUpload(t, env.router, token, tc.declared, "post", size)
			// The object metadata agrees with the declaration, but the bytes do not.
			env.blob.put(upload.StorageKey, tc.declared, publicMediaBytes(t, tc.actual, size))
			rec := publicMediaComplete(t, env.router, token, upload.StorageKey)
			requirePublicMediaError(t, rec, http.StatusBadRequest, "validation_failed")
		})
	}
}

func TestPublicMediaCompleteRejectsSizeMismatch(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	_, email := seedPublicMediaUser(t, env, "pm_size")
	token := mediaLogin(t, env.router, env.cfg, email)

	const declared = int64(64)
	upload := publicMediaUpload(t, env.router, token, "image/png", "post", declared)
	env.blob.put(upload.StorageKey, "image/png", publicMediaBytes(t, "image/png", declared+1))

	rec := publicMediaComplete(t, env.router, token, upload.StorageKey)
	if rec.Code != http.StatusBadRequest && rec.Code != http.StatusConflict {
		t.Fatalf("size mismatch status = %d, want 400 or 409 (%s)", rec.Code, rec.Body.String())
	}
	decodePublicMediaError(t, rec) // a structured error envelope is required either way
}

func TestPublicMediaCompleteRejectsForeignMalformedAndMissingKeys(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	_, ownerEmail := seedPublicMediaUser(t, env, "pm_owner")
	foreignID, foreignEmail := seedPublicMediaUser(t, env, "pm_foreign")
	ownerToken := mediaLogin(t, env.router, env.cfg, ownerEmail)
	foreignToken := mediaLogin(t, env.router, env.cfg, foreignEmail)

	const size = int64(64)
	upload := publicMediaUpload(t, env.router, ownerToken, "image/png", "post", size)
	env.blob.put(upload.StorageKey, "image/png", publicMediaBytes(t, "image/png", size))

	// A valid key owned by another user must not be completable by this caller.
	rec := publicMediaComplete(t, env.router, foreignToken, upload.StorageKey)
	requirePublicMediaError(t, rec, http.StatusNotFound, "not_found")

	// A well-formed key under somebody else's prefix is equally foreign.
	forgedKey := fmt.Sprintf("media/%s/post/%d/%s.png", foreignID.String(), size, uuid.NewString())
	rec = publicMediaComplete(t, env.router, ownerToken, forgedKey)
	requirePublicMediaError(t, rec, http.StatusNotFound, "not_found")

	rec = publicMediaComplete(t, env.router, ownerToken, "not-a-storage-key")
	requirePublicMediaError(t, rec, http.StatusNotFound, "not_found")

	// A presigned key whose object was never uploaded is not found either.
	missing := publicMediaUpload(t, env.router, ownerToken, "image/png", "post", size)
	if missing.StorageKey == upload.StorageKey {
		t.Fatal("two uploads returned the same storage key")
	}
	rec = publicMediaComplete(t, env.router, ownerToken, missing.StorageKey)
	requirePublicMediaError(t, rec, http.StatusNotFound, "not_found")

	// Sanity-check that the owner can still complete the real object.
	rec = publicMediaComplete(t, env.router, ownerToken, upload.StorageKey)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("owner complete status = %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestPublicMediaUploadValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	userID, email := seedPublicMediaUser(t, env, "pm_valid")
	token := mediaLogin(t, env.router, env.cfg, email)

	const (
		imageMax = int64(10 << 20)
		videoMax = int64(100 << 20)
	)
	invalid := []struct {
		name string
		body map[string]any
	}{
		{name: "invalid_purpose", body: map[string]any{"content_type": "image/png", "size": 64, "purpose": "profile"}},
		{name: "missing_purpose", body: map[string]any{"content_type": "image/png", "size": 64}},
		{name: "unsupported_content_type", body: map[string]any{"content_type": "text/plain", "size": 64, "purpose": "post"}},
		{name: "zero_size", body: map[string]any{"content_type": "image/png", "size": 0, "purpose": "post"}},
		{name: "negative_size", body: map[string]any{"content_type": "image/png", "size": -1, "purpose": "post"}},
		{name: "image_over_10mib", body: map[string]any{"content_type": "image/png", "size": imageMax + 1, "purpose": "post"}},
		{name: "video_over_100mib", body: map[string]any{"content_type": "video/mp4", "size": videoMax + 1, "purpose": "post"}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			rec := mediaRequest(t, env.router, http.MethodPost, "/v1/media/upload", token, tc.body)
			requirePublicMediaError(t, rec, http.StatusBadRequest, "validation_failed")
		})
	}

	// The documented inclusive upper bounds remain uploadable; no object is
	// stored because this test only exercises request validation.
	for _, tc := range []struct {
		contentType string
		size        int64
		ext         string
	}{
		{contentType: "image/webp", size: imageMax, ext: "webp"},
		{contentType: "video/mp4", size: videoMax, ext: "mp4"},
	} {
		upload := publicMediaUpload(t, env.router, token, tc.contentType, "post", tc.size)
		requirePublicStorageKey(t, upload.StorageKey, userID, "post", tc.size, tc.ext)
	}
}

func TestPublicMediaAuthVerificationAndSuspension(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	unverifiedID, unverifiedEmail := seedPublicMediaUser(t, env, "pm_unverified")
	suspendedID, suspendedEmail := seedPublicMediaUser(t, env, "pm_suspended")
	unverifiedToken := mediaLogin(t, env.router, env.cfg, unverifiedEmail)
	suspendedToken := mediaLogin(t, env.router, env.cfg, suspendedEmail)
	ctx := context.Background()

	uploadBody := map[string]any{"content_type": "image/png", "size": 64, "purpose": "post"}

	// A is required even to ask for an upload URL or complete an upload.
	rec := mediaRequest(t, env.router, http.MethodPost, "/v1/media/upload", "", uploadBody)
	requirePublicMediaError(t, rec, http.StatusUnauthorized, "unauthorized")
	rec = mediaRequest(t, env.router, http.MethodPost, "/v1/media/complete", "",
		map[string]string{"storage_key": "media/" + unverifiedID.String() + "/post/64/missing.png"})
	requirePublicMediaError(t, rec, http.StatusUnauthorized, "unauthorized")

	// V: the account was verified at login, then verification is revoked in DB.
	unverifiedUpload := publicMediaUpload(t, env.router, unverifiedToken, "image/png", "post", 64)
	env.blob.put(unverifiedUpload.StorageKey, "image/png", publicMediaBytes(t, "image/png", 64))
	if _, err := env.database.Pool.Exec(ctx,
		`UPDATE users SET email_verified_at = NULL WHERE id = $1`, unverifiedID); err != nil {
		t.Fatalf("unverify user: %v", err)
	}
	rec = mediaRequest(t, env.router, http.MethodPost, "/v1/media/upload", unverifiedToken, uploadBody)
	payload := requirePublicMediaError(t, rec, http.StatusForbidden, "forbidden")
	if reason, _ := payload.Error.Details["reason"].(string); reason != "email_unverified" {
		t.Fatalf("unverified upload reason = %q, want email_unverified", reason)
	}
	rec = publicMediaComplete(t, env.router, unverifiedToken, unverifiedUpload.StorageKey)
	payload = requirePublicMediaError(t, rec, http.StatusForbidden, "forbidden")
	if reason, _ := payload.Error.Details["reason"].(string); reason != "email_unverified" {
		t.Fatalf("unverified complete reason = %q, want email_unverified", reason)
	}

	// S: suspend an otherwise verified, active-session caller after login.
	suspendedUpload := publicMediaUpload(t, env.router, suspendedToken, "image/png", "post", 64)
	env.blob.put(suspendedUpload.StorageKey, "image/png", publicMediaBytes(t, "image/png", 64))
	if _, err := env.database.Pool.Exec(ctx,
		`UPDATE users SET status = $2 WHERE id = $1`, suspendedID, "suspended"); err != nil {
		t.Fatalf("suspend user: %v", err)
	}
	rec = mediaRequest(t, env.router, http.MethodPost, "/v1/media/upload", suspendedToken, uploadBody)
	requirePublicMediaError(t, rec, http.StatusForbidden, "forbidden")
	rec = publicMediaComplete(t, env.router, suspendedToken, suspendedUpload.StorageKey)
	requirePublicMediaError(t, rec, http.StatusForbidden, "forbidden")
}

func TestPublicMediaAvatarPurposeDoesNotSetProfileAvatar(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newPublicMediaTestEnv(t)
	userID, email := seedPublicMediaUser(t, env, "pm_avatar")
	token := mediaLogin(t, env.router, env.cfg, email)

	const size = int64(64)
	upload := publicMediaUpload(t, env.router, token, "image/png", "avatar", size)
	requirePublicStorageKey(t, upload.StorageKey, userID, "avatar", size, "png")
	env.blob.put(upload.StorageKey, "image/png", publicMediaBytes(t, "image/png", size))

	rec := publicMediaComplete(t, env.router, token, upload.StorageKey)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("avatar-purpose complete status = %d (%s)", rec.Code, rec.Body.String())
	}

	var avatarKey *string
	if err := env.database.Pool.QueryRow(context.Background(),
		`SELECT avatar_key FROM user_profiles WHERE user_id = $1`, userID).Scan(&avatarKey); err != nil {
		t.Fatalf("load avatar_key: %v", err)
	}
	if avatarKey != nil {
		t.Fatalf("generic avatar upload set user_profiles.avatar_key = %q", *avatarKey)
	}
}
