//go:build integration

package devices_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
)

type recordingHook struct {
	mu     sync.Mutex
	events []devices.Event
}

func (h *recordingHook) DeviceAdded(_ context.Context, userID, deviceID, excludeSessionID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, devices.Event{
		Type: "device_added", UserID: userID, DeviceID: deviceID, ExcludeSessionID: excludeSessionID,
	})
	return nil
}

func (h *recordingHook) DeviceRevoked(_ context.Context, userID, deviceID, excludeSessionID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, devices.Event{
		Type: "device_revoked", UserID: userID, DeviceID: deviceID, ExcludeSessionID: excludeSessionID,
	})
	return nil
}

func (h *recordingHook) snapshot() []devices.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]devices.Event(nil), h.events...)
}

func TestDevicesRegisterListAndRevoke(t *testing.T) {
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
	hook := &recordingHook{}
	deviceService := devices.NewService(database, hook, identity)
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/devices", devices.NewHandler(deviceService, identity.RequireAuth))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	email := "devices-" + suffix + "@example.test"
	username := "dev_" + suffix
	password := "CorrectHorse9!"
	userID := seedDeviceUser(t, database, email, username, password)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	// A first session registers a device and binds it to that session.
	access, sessionID := deviceLogin(t, router, cfg, email, password)
	created := deviceRequest(t, router, http.MethodPost, "/v1/devices", access, deviceBody("Laptop", "web", 1))
	if created.Code != http.StatusCreated {
		t.Fatalf("register device status = %d (%s)", created.Code, created.Body.String())
	}
	var createdBody struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &createdBody); err != nil {
		t.Fatalf("decode device id: %v", err)
	}
	deviceID, err := uuid.Parse(createdBody.DeviceID)
	if err != nil {
		t.Fatalf("device id is not a UUID: %v", err)
	}

	var storedSession, storedUser uuid.UUID
	var storedStatus string
	if err := database.Pool.QueryRow(ctx, `
		SELECT session_id, user_id, status FROM devices WHERE id = $1`, deviceID).
		Scan(&storedSession, &storedUser, &storedStatus); err != nil {
		t.Fatalf("query stored device: %v", err)
	}
	if storedSession.String() != sessionID {
		t.Fatalf("device session = %s, want login session %s", storedSession, sessionID)
	}
	if storedUser != userID || storedStatus != "active" {
		t.Fatalf("device owner/status = %s/%s", storedUser, storedStatus)
	}

	// New-device notification + email and the WS event hook are recorded.
	var notifications int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM notifications
		WHERE user_id = $1 AND type = 'new_device' AND entity_id = $2`, userID, deviceID).Scan(&notifications); err != nil {
		t.Fatalf("count new-device notifications: %v", err)
	}
	if notifications != 1 {
		t.Fatalf("new-device notifications = %d, want 1", notifications)
	}
	var emails int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM email_outbox
		WHERE to_email = $1 AND template = 'new_device'`, email).Scan(&emails); err != nil {
		t.Fatalf("count new-device emails: %v", err)
	}
	if emails != 1 {
		t.Fatalf("new-device emails = %d, want 1", emails)
	}
	events := hook.snapshot()
	if len(events) != 1 || events[0].Type != "device_added" || events[0].DeviceID != deviceID.String() ||
		events[0].UserID != userID.String() || events[0].ExcludeSessionID != sessionID {
		t.Fatalf("device_added event = %#v", events)
	}

	// A service-level mismatch (another user's session) is refused.
	_, err = deviceService.Register(ctx, uuid.NewString(), sessionID, sampleRegister())
	if !errors.Is(err, devices.ErrSessionMismatch) {
		t.Fatalf("cross-user session register error = %v, want ErrSessionMismatch", err)
	}

	// Listing shows the device and marks the current session's device.
	list := deviceRequest(t, router, http.MethodGet, "/v1/devices", access, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d (%s)", list.Code, list.Body.String())
	}
	var listBody struct {
		Items []devices.View `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("decode device list: %v", err)
	}
	if len(listBody.Items) != 1 || !listBody.Items[0].Current || listBody.Items[0].ID != deviceID.String() ||
		listBody.Items[0].Platform != "web" || listBody.Items[0].Status != "active" {
		t.Fatalf("device list = %#v", listBody.Items)
	}

	// The 10-device cap is enforced per user, regardless of session count.
	for i := 2; i <= devices.MaxActiveDevices; i++ {
		token, _ := deviceLogin(t, router, cfg, email, password)
		rec := deviceRequest(t, router, http.MethodPost, "/v1/devices", token,
			deviceBody(fmt.Sprintf("Device %d", i), "ios", i))
		if rec.Code != http.StatusCreated {
			t.Fatalf("device %d register status = %d (%s)", i, rec.Code, rec.Body.String())
		}
	}
	overToken, _ := deviceLogin(t, router, cfg, email, password)
	over := deviceRequest(t, router, http.MethodPost, "/v1/devices", overToken, deviceBody("Too many", "android", 99))
	if over.Code != http.StatusConflict {
		t.Fatalf("11th device status = %d (%s)", over.Code, over.Body.String())
	}
	// The rejected device did not consume a slot.
	var active int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM devices WHERE user_id = $1 AND status = 'active'`, userID).Scan(&active); err != nil {
		t.Fatalf("count active devices: %v", err)
	}
	if active != devices.MaxActiveDevices {
		t.Fatalf("active devices = %d, want %d", active, devices.MaxActiveDevices)
	}

	// A pending envelope for the first device is deleted on revocation.
	envelopeID := seedPendingEnvelope(t, ctx, database, userID, deviceID)
	revoke := deviceRequest(t, router, http.MethodDelete, "/v1/devices/"+deviceID.String(), access, nil)
	if revoke.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d (%s)", revoke.Code, revoke.Body.String())
	}
	var exists bool
	if err := database.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM message_envelopes WHERE id = $1)`, envelopeID).Scan(&exists); err != nil {
		t.Fatalf("query envelope: %v", err)
	}
	if exists {
		t.Fatal("pending envelope was not deleted on device revoke")
	}
	// Its bound session was revoked too.
	activeSession, err := identity.SessionActive(ctx, sessionID)
	if err != nil {
		t.Fatalf("check session active: %v", err)
	}
	if activeSession {
		t.Fatal("device session is still active after revoke")
	}
	denied := deviceRequest(t, router, http.MethodGet, "/v1/devices", access, nil)
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session access status = %d (%s)", denied.Code, denied.Body.String())
	}

	// Foreign and malformed device IDs are indistinguishable 404s.
	otherID := seedDeviceUser(t, database, "other-"+suffix+"@example.test", "oth_"+suffix, password)
	t.Cleanup(func() { _, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, otherID) })
	otherToken, _ := deviceLogin(t, router, cfg, "other-"+suffix+"@example.test", password)
	foreign := deviceRequest(t, router, http.MethodDelete, "/v1/devices/"+uuid.NewString(), otherToken, nil)
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign revoke status = %d (%s)", foreign.Code, foreign.Body.String())
	}
	malformed := deviceRequest(t, router, http.MethodDelete, "/v1/devices/not-a-uuid", otherToken, nil)
	if malformed.Code != http.StatusNotFound {
		t.Fatalf("malformed revoke status = %d (%s)", malformed.Code, malformed.Body.String())
	}
}

func deviceBody(name, platform string, seed int) map[string]any {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 65))
	sig := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 64))
	return map[string]any{
		"name": name, "platform": platform, "registration_id": 1000 + seed,
		"identity_key": key,
		"signed_prekey": map[string]any{
			"id": seed, "public_key": key, "signature": sig,
		},
		"one_time_prekeys": []map[string]any{{"id": seed, "public_key": key}},
	}
}

func sampleRegister() devices.RegisterRequest {
	return devices.RegisterRequest{
		Name: "Sample", Platform: "web", RegistrationID: 1,
		IdentityKey:    bytes.Repeat([]byte{1}, 65),
		SignedPreKeyID: 1, SignedPreKey: bytes.Repeat([]byte{1}, 65),
		SignedPreKeySig: bytes.Repeat([]byte{1}, 64),
		OneTimePreKeys:  []devices.PreKeyInput{{ID: 1, PublicKey: bytes.Repeat([]byte{1}, 65)}},
	}
}

func deviceLogin(t *testing.T, router http.Handler, cfg *config.Config, email, password string) (string, string) {
	t.Helper()
	rec := deviceRequest(t, router, http.MethodPost, "/v1/auth/login", "",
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
	claims, err := auth.ParseAccessToken(cfg.JWTSecret, body.AccessToken)
	if err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	return body.AccessToken, claims.SID
}

func deviceRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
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

func seedDeviceUser(t *testing.T, database *db.DB, email, username, password string) uuid.UUID {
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
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Device Test')`, id); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}

func seedPendingEnvelope(t *testing.T, ctx context.Context, database *db.DB, userID, deviceID uuid.UUID) uuid.UUID {
	t.Helper()
	conversationID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO conversations (id, type, direct_key, created_by)
		VALUES ($1, 'direct', $2, $3)`, conversationID, "dk-"+conversationID.String(), userID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	messageID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, sender_user_id, sender_device_id, client_message_id)
		VALUES ($1, $2, $3, $4, $5)`, messageID, conversationID, userID, deviceID, uuid.NewString()); err != nil {
		t.Fatalf("insert message: %v", err)
	}
	envelopeID := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO message_envelopes (id, message_id, conversation_id, recipient_user_id,
		                               recipient_device_id, envelope_type, ciphertext)
		VALUES ($1, $2, $3, $4, $5, 3, $6)`,
		envelopeID, messageID, conversationID, userID, deviceID, []byte{1, 2, 3}); err != nil {
		t.Fatalf("insert envelope: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(context.Background(), `DELETE FROM conversations WHERE id = $1`, conversationID)
	})
	return envelopeID
}
