//go:build integration

package media_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/jobs"
	"github.com/nova/nova/apps/api/internal/media"
	"github.com/nova/nova/apps/api/internal/messaging"
)

// fakeBlob records presigning and stores ciphertext bytes in memory. It never
// sees media keys or plaintext, mirroring the platform.Blob contract.
type fakeBlob struct {
	mu      sync.Mutex
	objects map[string][]byte
	puts    []string
	gets    []string
	deletes []string
}

func newFakeBlob() *fakeBlob {
	return &fakeBlob{objects: make(map[string][]byte)}
}

func (f *fakeBlob) PresignPut(_ context.Context, key string, ttl time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts = append(f.puts, key)
	return "https://blob.test/put/" + url.PathEscape(key) + "?expires=" + ttl.String(), nil
}

func (f *fakeBlob) PresignGet(_ context.Context, key string, ttl time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets = append(f.gets, key)
	return "https://blob.test/get/" + url.PathEscape(key) + "?expires=" + ttl.String(), nil
}

func (f *fakeBlob) Size(_ context.Context, key string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	object, ok := f.objects[key]
	if !ok {
		return 0, http.ErrMissingFile
	}
	return int64(len(object)), nil
}

func (f *fakeBlob) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	f.deletes = append(f.deletes, key)
	return nil
}

func (f *fakeBlob) upload(key string, size int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = bytes.Repeat([]byte{0x7f}, size)
}

func (f *fakeBlob) wasPut(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, recorded := range f.puts {
		if recorded == key {
			return true
		}
	}
	return false
}

func (f *fakeBlob) wasGot(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, recorded := range f.gets {
		if recorded == key {
			return true
		}
	}
	return false
}

func (f *fakeBlob) wasDeleted(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, recorded := range f.deletes {
		if recorded == key {
			return true
		}
	}
	return false
}

func newMediaTestRouter(t *testing.T) (http.Handler, *config.Config, *db.DB, *fakeBlob) {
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
	messagingService := messaging.NewService(database)
	blob := newFakeBlob()
	mediaService := media.NewService(database, blob)

	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/devices", devices.NewHandler(deviceService, identity.RequireAuth))
	router.Mount("/v1/conversations", messaging.NewHandler(messagingService, identity.RequireAuth))
	router.Mount("/v1/attachments", media.NewHandler(mediaService, identity.RequireAuth))
	return router, cfg, database, blob
}

func mediaRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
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

func seedMediaUser(t *testing.T, database *db.DB, email, username string) uuid.UUID {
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
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Attachment Test')`, id); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}

func mediaLogin(t *testing.T, router http.Handler, cfg *config.Config, email string) string {
	t.Helper()
	rec := mediaRequest(t, router, http.MethodPost, "/v1/auth/login", "",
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

type createAttachmentResponse struct {
	AttachmentID string `json:"attachment_id"`
	UploadURL    string `json:"upload_url"`
	ExpiresIn    int    `json:"expires_in"`
}

func createAttachment(t *testing.T, router http.Handler, token, conversationID string, size int) createAttachmentResponse {
	t.Helper()
	rec := mediaRequest(t, router, http.MethodPost, "/v1/attachments", token,
		map[string]any{"conversation_id": conversationID, "size": size})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create attachment status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body createAttachmentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode create attachment: %v", err)
	}
	if body.AttachmentID == "" || body.UploadURL == "" || body.ExpiresIn != 900 {
		t.Fatalf("create attachment body = %#v", body)
	}
	return body
}

func TestAttachmentLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database, blob := newMediaTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "att-a-" + suffix + "@example.test"
	emailB := "att-b-" + suffix + "@example.test"
	emailC := "att-c-" + suffix + "@example.test"
	userA := seedMediaUser(t, database, emailA, "att_a_"+suffix)
	userB := seedMediaUser(t, database, emailB, "att_b_"+suffix)
	userC := seedMediaUser(t, database, emailC, "att_c_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM attachments WHERE uploader_user_id = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB, userC})
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB, userC})
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB, userC})
	})

	tokenA := mediaLogin(t, router, cfg, emailA)
	tokenB := mediaLogin(t, router, cfg, emailB)
	tokenC := mediaLogin(t, router, cfg, emailC)

	rec := mediaRequest(t, router, http.MethodPost, "/v1/conversations", tokenA,
		map[string]string{"type": "direct", "user_id": userB.String()})
	if rec.Code != http.StatusOK {
		t.Fatalf("create direct status = %d (%s)", rec.Code, rec.Body.String())
	}
	var conversation messaging.Conversation
	if err := json.Unmarshal(rec.Body.Bytes(), &conversation); err != nil {
		t.Fatalf("decode conversation: %v", err)
	}

	// Non-members cannot create attachments, and oversize declarations are rejected.
	foreignCreate := mediaRequest(t, router, http.MethodPost, "/v1/attachments", tokenC,
		map[string]any{"conversation_id": conversation.ID, "size": 64})
	if foreignCreate.Code != http.StatusNotFound {
		t.Fatalf("non-member create status = %d (%s)", foreignCreate.Code, foreignCreate.Body.String())
	}
	oversize := mediaRequest(t, router, http.MethodPost, "/v1/attachments", tokenA,
		map[string]any{"conversation_id": conversation.ID, "size": media.MaxAttachmentBytes + 1})
	if oversize.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize create status = %d (%s)", oversize.Code, oversize.Body.String())
	}

	// Happy path: presign PUT, upload ciphertext, verify size, then complete.
	first := createAttachment(t, router, tokenA, conversation.ID, 64)
	key := "att/" + first.AttachmentID
	if !blob.wasPut(key) {
		t.Fatalf("blob was not asked to presign PUT for %s", key)
	}
	blob.upload(key, 64)

	wrongUploader := mediaRequest(t, router, http.MethodPost,
		"/v1/attachments/"+first.AttachmentID+"/complete", tokenB, nil)
	if wrongUploader.Code != http.StatusNotFound {
		t.Fatalf("non-uploader complete status = %d (%s)", wrongUploader.Code, wrongUploader.Body.String())
	}
	complete := mediaRequest(t, router, http.MethodPost,
		"/v1/attachments/"+first.AttachmentID+"/complete", tokenA, nil)
	if complete.Code != http.StatusNoContent {
		t.Fatalf("complete status = %d (%s)", complete.Code, complete.Body.String())
	}

	// Any active member can fetch a short-lived download URL; non-members get 404.
	get := mediaRequest(t, router, http.MethodGet, "/v1/attachments/"+first.AttachmentID, tokenB, nil)
	if get.Code != http.StatusOK {
		t.Fatalf("member GET status = %d (%s)", get.Code, get.Body.String())
	}
	var download struct {
		DownloadURL string `json:"download_url"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(get.Body.Bytes(), &download); err != nil {
		t.Fatalf("decode download: %v", err)
	}
	if download.DownloadURL == "" || download.ExpiresIn != 300 || !blob.wasGot(key) {
		t.Fatalf("download body = %#v, presigned = %v", download, blob.wasGot(key))
	}
	foreignGet := mediaRequest(t, router, http.MethodGet, "/v1/attachments/"+first.AttachmentID, tokenC, nil)
	if foreignGet.Code != http.StatusNotFound {
		t.Fatalf("non-member GET status = %d (%s)", foreignGet.Code, foreignGet.Body.String())
	}
	malformed := mediaRequest(t, router, http.MethodGet, "/v1/attachments/not-a-uuid", tokenA, nil)
	if malformed.Code != http.StatusNotFound {
		t.Fatalf("malformed GET status = %d (%s)", malformed.Code, malformed.Body.String())
	}

	// Size mismatch is rejected without marking the row uploaded.
	second := createAttachment(t, router, tokenA, conversation.ID, 64)
	secondKey := "att/" + second.AttachmentID
	blob.upload(secondKey, 65)
	mismatch := mediaRequest(t, router, http.MethodPost,
		"/v1/attachments/"+second.AttachmentID+"/complete", tokenA, nil)
	if mismatch.Code != http.StatusConflict {
		t.Fatalf("size mismatch status = %d (%s)", mismatch.Code, mismatch.Body.String())
	}
	var status string
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM attachments WHERE id = $1`, second.AttachmentID).Scan(&status); err != nil {
		t.Fatalf("load attachment status: %v", err)
	}
	if status != "pending" {
		t.Fatalf("attachment status after mismatch = %s, want pending", status)
	}

	// Expired rows are removed together with their private-bucket objects.
	if _, err := database.Pool.Exec(ctx, `
		UPDATE attachments SET expires_at = now() - interval '1 hour' WHERE id = $1`, second.AttachmentID); err != nil {
		t.Fatalf("expire attachment: %v", err)
	}
	deleted, err := jobs.ExpireAttachments(ctx, database, blob)
	if err != nil {
		t.Fatalf("expire attachments: %v", err)
	}
	if deleted != 1 || !blob.wasDeleted(secondKey) {
		t.Fatalf("expired deleted = %d, object deleted = %v", deleted, blob.wasDeleted(secondKey))
	}
	var remaining int
	if err := database.Pool.QueryRow(ctx, `SELECT count(*) FROM attachments WHERE id = $1`, second.AttachmentID).Scan(&remaining); err != nil {
		t.Fatalf("count expired attachment: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expired attachment still present: %d", remaining)
	}

	// The completed attachment is untouched by the expiry job.
	var firstStatus string
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM attachments WHERE id = $1`, first.AttachmentID).Scan(&firstStatus); err != nil {
		t.Fatalf("load completed attachment: %v", err)
	}
	if firstStatus != "uploaded" || blob.wasDeleted(key) {
		t.Fatalf("completed attachment affected by expiry: status=%s deleted=%v", firstStatus, blob.wasDeleted(key))
	}
}
