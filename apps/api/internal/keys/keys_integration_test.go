//go:build integration

package keys_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/keys"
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
	keyService := keys.NewService(database)
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/devices", devices.NewHandler(deviceService, identity.RequireAuth))
	router.Mount("/v1/keys", keys.NewHandler(keyService, identity.RequireAuth))
	return router, cfg, database
}

func TestKeysSignedPrekeyAndPrekeyLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	email := "keys-" + suffix + "@example.test"
	userID := seedKeyUser(t, database, email, "key_"+suffix, "CorrectHorse9!")
	t.Cleanup(func() { _, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID) })

	token := keyLogin(t, router, cfg, email, "CorrectHorse9!")
	deviceID := registerKeyDevice(t, router, token, "Key Device", "web", 7, 3)
	if deviceID == "" {
		t.Fatal("device registration failed")
	}

	count := keyPreKeyCount(t, router, token, deviceID)
	if count != 3 {
		t.Fatalf("initial prekey count = %d, want 3", count)
	}

	// Signed-prekey rotation is persisted.
	rotated := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 65))
	signature := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x43}, 64))
	rec := keyRequest(t, router, http.MethodPut, "/v1/keys/signed-prekey", token, map[string]any{
		"device_id":     deviceID,
		"signed_prekey": map[string]any{"id": 99, "public_key": rotated, "signature": signature},
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("signed prekey update status = %d (%s)", rec.Code, rec.Body.String())
	}
	var keyID int
	if err := database.Pool.QueryRow(ctx, `SELECT signed_prekey_id FROM devices WHERE id = $1`, deviceID).Scan(&keyID); err != nil {
		t.Fatalf("query signed prekey id: %v", err)
	}
	if keyID != 99 {
		t.Fatalf("signed prekey id = %d, want 99", keyID)
	}

	// Replenishment respects the 500-key cap atomically.
	for i := 0; i < 4; i++ {
		rec = keyRequest(t, router, http.MethodPost, "/v1/keys/prekeys", token,
			preKeysBody(deviceID, 100, 100+i*100))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("prekey batch %d status = %d (%s)", i+1, rec.Code, rec.Body.String())
		}
	}
	count = keyPreKeyCount(t, router, token, deviceID)
	if count != 403 {
		t.Fatalf("count after four batches = %d, want 403", count)
	}
	// The batch that would exceed 500 is rejected and leaves the count intact.
	over := keyRequest(t, router, http.MethodPost, "/v1/keys/prekeys", token, preKeysBody(deviceID, 100, 900))
	if over.Code != http.StatusConflict {
		t.Fatalf("over-cap status = %d (%s)", over.Code, over.Body.String())
	}
	if count = keyPreKeyCount(t, router, token, deviceID); count != 403 {
		t.Fatalf("count after rejected batch = %d, want 403", count)
	}
	// Top up to exactly the cap, then reject a single additional key.
	topUp := keyRequest(t, router, http.MethodPost, "/v1/keys/prekeys", token, preKeysBody(deviceID, 97, 1300))
	if topUp.Code != http.StatusNoContent {
		t.Fatalf("top-up status = %d (%s)", topUp.Code, topUp.Body.String())
	}
	if count = keyPreKeyCount(t, router, token, deviceID); count != keys.MaxStoredPreKeys {
		t.Fatalf("count at cap = %d, want %d", count, keys.MaxStoredPreKeys)
	}
	oneTooMany := keyRequest(t, router, http.MethodPost, "/v1/keys/prekeys", token, preKeysBody(deviceID, 1, 9999))
	if oneTooMany.Code != http.StatusConflict {
		t.Fatalf("one-too-many status = %d (%s)", oneTooMany.Code, oneTooMany.Body.String())
	}

	// Per-call maximum and foreign-device authorization.
	tooMany := keyRequest(t, router, http.MethodPost, "/v1/keys/prekeys", token, preKeysBody(deviceID, 101, 1))
	if tooMany.Code != http.StatusBadRequest {
		t.Fatalf("101-key batch status = %d (%s)", tooMany.Code, tooMany.Body.String())
	}
	foreign := keyRequest(t, router, http.MethodPost, "/v1/keys/prekeys", token, preKeysBody(uuid.NewString(), 1, 1))
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign device status = %d (%s)", foreign.Code, foreign.Body.String())
	}
}

func TestKeyBundlesAtomicConsumptionAndBlockRules(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "bundle-a-" + suffix + "@example.test"
	emailB := "bundle-b-" + suffix + "@example.test"
	userA := seedKeyUser(t, database, emailA, "bun_a_"+suffix, "CorrectHorse9!")
	userB := seedKeyUser(t, database, emailB, "bun_b_"+suffix, "CorrectHorse9!")
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := keyLogin(t, router, cfg, emailA, "CorrectHorse9!")
	tokenB := keyLogin(t, router, cfg, emailB, "CorrectHorse9!")
	registerKeyDevice(t, router, tokenA, "A Laptop", "web", 11, 5)
	deviceB := registerKeyDevice(t, router, tokenB, "B Phone", "ios", 22, 100)

	// DoD: two simulated devices can fetch each other's bundles.
	bundleForB := keyBundle(t, router, tokenA, userB.String())
	if len(bundleForB.Devices) != 1 || bundleForB.Devices[0].DeviceID != deviceB ||
		bundleForB.Devices[0].RegistrationID != 22 || bundleForB.Devices[0].IdentityKey == "" ||
		bundleForB.Devices[0].SignedPreKey.PublicKey == "" || bundleForB.Devices[0].SignedPreKey.Signature == "" {
		t.Fatalf("B bundle = %#v", bundleForB)
	}
	if bundleForB.Devices[0].OneTimePreKey == nil {
		t.Fatal("bundle did not consume a one-time prekey")
	}
	bundleForA := keyBundle(t, router, tokenB, userA.String())
	if len(bundleForA.Devices) != 1 || bundleForA.Devices[0].DeviceID == "" {
		t.Fatalf("A bundle = %#v", bundleForA)
	}

	// 50 parallel claims never return the same one-time prekey.
	type claim struct {
		id  int64
		err error
	}
	claims := make(chan claim, 50)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := bundleRequest(router, tokenA, userB.String())
			if rec.Code != http.StatusOK {
				claims <- claim{err: fmt.Errorf("bundle status = %d (%s)", rec.Code, rec.Body.String())}
				return
			}
			var response bundleResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				claims <- claim{err: fmt.Errorf("decode bundle: %w", err)}
				return
			}
			if len(response.Devices) != 1 || response.Devices[0].OneTimePreKey == nil {
				claims <- claim{err: fmt.Errorf("missing one-time prekey in bundle: %#v", response.Devices)}
				return
			}
			claims <- claim{id: response.Devices[0].OneTimePreKey.ID}
		}()
	}
	wg.Wait()
	close(claims)

	seen := make(map[int64]bool, 50)
	for result := range claims {
		if result.err != nil {
			t.Fatalf("parallel bundle claim: %v", result.err)
		}
		if seen[result.id] {
			t.Fatalf("one-time prekey %d was returned twice", result.id)
		}
		seen[result.id] = true
	}
	if len(seen) != 50 {
		t.Fatalf("unique one-time prekeys = %d, want 50", len(seen))
	}
	remaining := keyPreKeyCount(t, router, tokenB, deviceB)
	if remaining != 100-1-50 {
		t.Fatalf("remaining prekeys = %d, want %d", remaining, 100-1-50)
	}

	// Bundles are refused when either user blocked the other.
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO blocks (blocker_id, blocked_id) VALUES ($1, $2)`, userB, userA); err != nil {
		t.Fatalf("insert block: %v", err)
	}
	blocked := keyRequest(t, router, http.MethodPost, "/v1/keys/bundles", tokenA,
		map[string]string{"user_id": userB.String()})
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("blocked B->A bundle status = %d (%s)", blocked.Code, blocked.Body.String())
	}
	if _, err := database.Pool.Exec(ctx, `
		DELETE FROM blocks WHERE blocker_id = $1 AND blocked_id = $2`, userB, userA); err != nil {
		t.Fatalf("delete block: %v", err)
	}

	// A device with no remaining one-time prekeys yields a null entry.
	drained := registerKeyDevice(t, router, tokenA, "A Drained", "android", 33, 1)
	_ = keyBundle(t, router, tokenA, userA.String()) // consume the single prekey
	bundle := keyBundle(t, router, tokenA, userA.String())
	var found bool
	for _, item := range bundle.Devices {
		if item.DeviceID == drained {
			found = true
			if item.OneTimePreKey != nil {
				t.Fatalf("drained device returned a one-time prekey: %#v", item.OneTimePreKey)
			}
		}
	}
	if !found {
		t.Fatalf("drained device missing from bundle: %#v", bundle.Devices)
	}
}

type bundleResponse struct {
	UserID  string `json:"user_id"`
	Devices []struct {
		DeviceID       string `json:"device_id"`
		RegistrationID int64  `json:"registration_id"`
		IdentityKey    string `json:"identity_key"`
		SignedPreKey   struct {
			ID        int64  `json:"id"`
			PublicKey string `json:"public_key"`
			Signature string `json:"signature"`
		} `json:"signed_prekey"`
		OneTimePreKey *struct {
			ID        int64  `json:"id"`
			PublicKey string `json:"public_key"`
		} `json:"one_time_prekey"`
	} `json:"devices"`
}

func bundleRequest(router http.Handler, token, userID string) *httptest.ResponseRecorder {
	payload := strings.NewReader(`{"user_id":"` + userID + `"}`)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/keys/bundles", payload)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nova-Client", "ios")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func keyBundle(t *testing.T, router http.Handler, token, userID string) bundleResponse {
	t.Helper()
	rec := bundleRequest(router, token, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("bundle status = %d (%s)", rec.Code, rec.Body.String())
	}
	var response bundleResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode bundle: %v", err)
	}
	return response
}

func preKeysBody(deviceID string, count, startID int) map[string]any {
	items := make([]map[string]any, 0, count)
	for i := 0; i < count; i++ {
		items = append(items, map[string]any{
			"id":         startID + i,
			"public_key": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(i + 1)}, 65)),
		})
	}
	return map[string]any{"device_id": deviceID, "one_time_prekeys": items}
}

func keyPreKeyCount(t *testing.T, router http.Handler, token, deviceID string) int {
	t.Helper()
	rec := keyRequest(t, router, http.MethodGet, "/v1/keys/prekey-count?device_id="+deviceID, token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("prekey-count status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode prekey-count: %v", err)
	}
	return body.Count
}

func registerKeyDevice(t *testing.T, router http.Handler, token, name, platform string, seed, oneTimeCount int) string {
	t.Helper()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 65))
	sig := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 64))
	prekeys := make([]map[string]any, 0, oneTimeCount)
	for i := 1; i <= oneTimeCount; i++ {
		prekeys = append(prekeys, map[string]any{
			"id": i, "public_key": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(i)}, 65)),
		})
	}
	rec := keyRequest(t, router, http.MethodPost, "/v1/devices", token, map[string]any{
		"name": name, "platform": platform, "registration_id": seed,
		"identity_key":     key,
		"signed_prekey":    map[string]any{"id": seed, "public_key": key, "signature": sig},
		"one_time_prekeys": prekeys,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register device status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode device id: %v", err)
	}
	return body.DeviceID
}

func keyLogin(t *testing.T, router http.Handler, cfg *config.Config, email, password string) string {
	t.Helper()
	rec := keyRequest(t, router, http.MethodPost, "/v1/auth/login", "",
		map[string]string{"identifier": email, "password": password})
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

func keyRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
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

func seedKeyUser(t *testing.T, database *db.DB, email, username, password string) uuid.UUID {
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
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Keys Test')`, id); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}
