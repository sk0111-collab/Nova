//go:build integration

package realtime_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/jobs"
	"github.com/nova/nova/apps/api/internal/messaging"
	"github.com/nova/nova/apps/api/internal/realtime"
)

type testEnv struct {
	router           http.Handler
	server           *realtime.Server
	database         *db.DB
	rdb              *redis.Client
	messagingService *messaging.Service
	cfg              *config.Config
	wsURL            string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run via make test-integration)", err)
	}
	database, err := db.New(context.Background(), cfg.DBURL)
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
	server := realtime.NewServer(database, rdb, logger, nil)
	// Subscribe this node to dev:* so Redis fan-out reaches locally held
	// sockets, matching the production API process (Section 10.4).
	if err := server.Start(context.Background()); err != nil {
		t.Fatalf("start realtime pub/sub: %v", err)
	}
	t.Cleanup(server.Stop)
	messagingService := messaging.NewService(database, server)

	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(identity))
	router.Mount("/v1/devices", devices.NewHandler(deviceService, identity.RequireAuth))
	router.Mount("/v1/conversations", messaging.NewHandler(messagingService, identity.RequireAuth))
	router.Mount("/v1/messages", messaging.NewMessagesHandler(messagingService, identity.RequireAuth))
	router.Mount("/v1/realtime", server.NewHandler(identity.RequireAuth))
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)
	return &testEnv{
		router: router, server: server, database: database, rdb: rdb,
		messagingService: messagingService, cfg: cfg,
		wsURL: "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/v1/realtime",
	}
}

func TestRealtimeTicketConnectDrainAckAndFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "rt-a-" + suffix + "@example.test"
	emailB := "rt-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "rt_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "rt_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceA := rtRegisterDevice(t, env.router, tokenA, 1)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 2)
	conversation := rtCreateDirect(t, env.router, tokenA, userB.String())

	// A connects first so it can observe the delivery receipt.
	connA := rtDial(t, env, tokenA, deviceA)
	defer connA.CloseNow()
	rtExpectHello(t, ctx, connA, deviceA)

	// Send while B is offline: the envelope persists for later drain.
	ciphertext := base64.StdEncoding.EncodeToString([]byte("offline-ciphertext"))
	clientMessageID := uuid.NewString()
	send := rtRequest(t, env.router, http.MethodPost, "/v1/messages", tokenA, map[string]any{
		"conversation_id": conversation.ID, "sender_device_id": deviceA,
		"client_message_id": clientMessageID,
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB, "envelope_type": 3, "ciphertext": ciphertext,
		}},
	})
	if send.Code != http.StatusCreated {
		t.Fatalf("offline send status = %d (%s)", send.Code, send.Body.String())
	}
	var sent struct {
		MessageID string `json:"message_id"`
	}
	_ = json.Unmarshal(send.Body.Bytes(), &sent)

	// B connects and drains the offline envelope.
	connB := rtDial(t, env, tokenB, deviceB)
	defer connB.CloseNow()
	rtExpectHello(t, ctx, connB, deviceB)
	envFrame := rtReadFrame(t, ctx, connB)
	if rtFrameType(envFrame) != "envelope" {
		t.Fatalf("frame after hello = %#v", envFrame)
	}
	if rtString(t, envFrame, "ciphertext") != ciphertext ||
		rtString(t, envFrame, "message_id") != sent.MessageID {
		t.Fatalf("drained envelope mismatch: %#v", envFrame)
	}
	envelopeID := rtString(t, envFrame, "envelope_id")

	// A second connection for the same device replaces the first with 4001.
	connB2 := rtDial(t, env, tokenB, deviceB)
	defer connB2.CloseNow()
	rtExpectHello(t, ctx, connB2, deviceB)
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _, err := connB.Read(readCtx)
	code := websocket.CloseStatus(err)
	if code != 4001 {
		t.Fatalf("replaced socket close code = %d (err %v)", code, err)
	}

	// Ack from the active socket deletes the envelope and emits a receipt to A.
	ackCtx, ackCancel := context.WithTimeout(ctx, 5*time.Second)
	defer ackCancel()
	if err := wsjson.Write(ackCtx, connB2, map[string]any{
		"type": "ack", "envelope_ids": []string{envelopeID},
	}); err != nil {
		t.Fatalf("send ack: %v", err)
	}
	// The receipt frame is emitted after the ack transaction commits, so it
	// acts as a barrier before inspecting the database.
	receipt := rtReadFrame(t, ctx, connA)
	if rtFrameType(receipt) != "receipt" || rtString(t, receipt, "kind") != "delivered" ||
		rtString(t, receipt, "user_id") != userB.String() {
		t.Fatalf("receipt frame = %#v", receipt)
	}
	var count int
	if err := env.database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM message_envelopes WHERE id = $1`, envelopeID).Scan(&count); err != nil {
		t.Fatalf("count envelope: %v", err)
	}
	if count != 0 {
		t.Fatalf("envelope still present after ack: %d", count)
	}
	var delivered bool
	if err := env.database.Pool.QueryRow(ctx, `
		SELECT delivered_at IS NOT NULL FROM message_receipts
		WHERE message_id = $1 AND recipient_user_id = $2`, sent.MessageID, userB).Scan(&delivered); err != nil {
		t.Fatalf("load receipt: %v", err)
	}
	if !delivered {
		t.Fatal("delivered_at not set after ack")
	}

	// The replacement socket also drained the still-persisted envelope; at
	// least-once delivery means the client dedupes. Consume it before pinging.
	duplicate := rtReadFrame(t, ctx, connB2)
	if rtFrameType(duplicate) != "envelope" || rtString(t, duplicate, "envelope_id") != envelopeID {
		t.Fatalf("duplicate drain frame = %#v", duplicate)
	}

	// Application-level ping/pong.
	pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
	defer pingCancel()
	if err := wsjson.Write(pingCtx, connB2, map[string]any{"type": "ping"}); err != nil {
		t.Fatalf("send ping: %v", err)
	}
	pong := rtReadFrame(t, ctx, connB2)
	if rtFrameType(pong) != "pong" {
		t.Fatalf("frame after ping = %#v", pong)
	}
}

func TestRealtimeInvalidTicketCloses4401(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()
	conn, _, err := websocket.Dial(ctx, env.wsURL+"?ticket=not-a-ticket", nil)
	if err != nil {
		t.Fatalf("dial with invalid ticket: %v", err)
	}
	defer conn.CloseNow()
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _, readErr := conn.Read(readCtx)
	if code := websocket.CloseStatus(readErr); code != 4401 {
		t.Fatalf("invalid ticket close code = %d (err %v)", code, readErr)
	}
}

// TestOutboxPublisherDeliversWhenImmediatePathDisabled proves the guaranteed
// delivery path from Section 10.4: with the API's immediate publish hook
// disabled (a simulated crash after commit), a connected device still receives
// the envelope once the worker republishes the stored outbox row.
func TestOutboxPublisherDeliversWhenImmediatePathDisabled(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "ob-a-" + suffix + "@example.test"
	emailB := "ob-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "ob_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "ob_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceA := rtRegisterDevice(t, env.router, tokenA, 3)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 4)
	conversation := rtCreateDirect(t, env.router, tokenA, userB.String())

	// B holds a live socket, but the immediate publish path is replaced with a
	// no-op hook to simulate a crash between commit and immediate delivery.
	connB := rtDial(t, env, tokenB, deviceB)
	defer connB.CloseNow()
	rtExpectHello(t, ctx, connB, deviceB)
	env.messagingService.SetEnvelopeHook(messaging.NoopEnvelopeHook{})

	ciphertext := base64.StdEncoding.EncodeToString([]byte("outbox-ciphertext"))
	send := rtRequest(t, env.router, http.MethodPost, "/v1/messages", tokenA, map[string]any{
		"conversation_id": conversation.ID, "sender_device_id": deviceA,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB, "envelope_type": 1, "ciphertext": ciphertext,
		}},
	})
	if send.Code != http.StatusCreated {
		t.Fatalf("send status = %d (%s)", send.Code, send.Body.String())
	}

	// A dedicated reader with a long-lived context keeps the socket alive;
	// coder/websocket closes a connection when a Read context expires, so a
	// plain timed read cannot be used for this negative assertion.
	frameCh := make(chan map[string]json.RawMessage, 1)
	errCh := make(chan error, 1)
	go func() {
		var f map[string]json.RawMessage
		if err := wsjson.Read(ctx, connB, &f); err != nil {
			errCh <- err
			return
		}
		frameCh <- f
	}()

	select {
	case f := <-frameCh:
		t.Fatalf("received a frame before the outbox publisher ran: %#v", f)
	case err := <-errCh:
		t.Fatalf("socket read failed before the outbox publisher ran: %v", err)
	case <-time.After(400 * time.Millisecond):
		// Expected: the immediate path was disabled, so nothing arrives yet.
	}

	// The worker's 500 ms job republishes the stored event to Redis, which
	// this node routes to B's local socket.
	published, err := jobs.PublishOutbox(ctx, env.database, env.rdb)
	if err != nil {
		t.Fatalf("publish outbox: %v", err)
	}
	if published == 0 {
		t.Fatal("outbox publisher published 0 rows")
	}

	var envelope map[string]json.RawMessage
	select {
	case envelope = <-frameCh:
	case err := <-errCh:
		t.Fatalf("socket read after publish: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for outbox-delivered envelope")
	}
	if rtFrameType(envelope) != "envelope" || rtString(t, envelope, "ciphertext") != ciphertext {
		t.Fatalf("outbox-delivered frame = %#v", envelope)
	}

	// The row is marked published so the next tick does not republish it.
	var unpublished int
	if err := env.database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM outbox
		WHERE topic = 'envelope.created' AND published_at IS NULL
		  AND payload::jsonb->>'envelope_id' = $1`, rtString(t, envelope, "envelope_id")).Scan(&unpublished); err != nil {
		t.Fatalf("count unpublished outbox rows: %v", err)
	}
	if unpublished != 0 {
		t.Fatalf("envelope outbox row not marked published: %d", unpublished)
	}
}

// ---- helpers ----

func rtDial(t *testing.T, env *testEnv, token, deviceID string) *websocket.Conn {
	t.Helper()
	ticket := rtTicket(t, env.router, token, deviceID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, env.wsURL+"?ticket="+ticket, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	return conn
}

func rtTicket(t *testing.T, router http.Handler, token, deviceID string) string {
	t.Helper()
	rec := rtRequest(t, router, http.MethodPost, "/v1/realtime/ticket", token, map[string]any{"device_id": deviceID})
	if rec.Code != http.StatusOK {
		t.Fatalf("ticket status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Ticket == "" {
		t.Fatalf("ticket body = %s (%v)", rec.Body.String(), err)
	}
	return body.Ticket
}

func rtExpectHello(t *testing.T, ctx context.Context, conn *websocket.Conn, deviceID string) {
	t.Helper()
	hello := rtReadFrame(t, ctx, conn)
	if rtFrameType(hello) != "hello" || rtString(t, hello, "device_id") != deviceID {
		t.Fatalf("hello frame = %#v", hello)
	}
}

func rtReadFrame(t *testing.T, ctx context.Context, conn *websocket.Conn) map[string]json.RawMessage {
	t.Helper()
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var frame map[string]json.RawMessage
	if err := wsjson.Read(readCtx, conn, &frame); err != nil {
		t.Fatalf("read websocket frame: %v", err)
	}
	return frame
}

func rtFrameType(frame map[string]json.RawMessage) string {
	var value string
	_ = json.Unmarshal(frame["type"], &value)
	return value
}

func rtString(t *testing.T, frame map[string]json.RawMessage, key string) string {
	t.Helper()
	var value string
	if err := json.Unmarshal(frame[key], &value); err != nil {
		t.Fatalf("decode frame field %q: %v", key, err)
	}
	return value
}

func rtRequest(t *testing.T, router http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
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

func rtLogin(t *testing.T, router http.Handler, email string) string {
	t.Helper()
	rec := rtRequest(t, router, http.MethodPost, "/v1/auth/login", "", map[string]string{
		"identifier": email, "password": "CorrectHorse9!",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.AccessToken
}

func rtRegisterDevice(t *testing.T, router http.Handler, token string, seed int) string {
	t.Helper()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 65))
	sig := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 64))
	rec := rtRequest(t, router, http.MethodPost, "/v1/devices", token, map[string]any{
		"name": "Realtime Device", "platform": "web", "registration_id": seed,
		"identity_key":     key,
		"signed_prekey":    map[string]any{"id": seed, "public_key": key, "signature": sig},
		"one_time_prekeys": []map[string]any{{"id": seed, "public_key": key}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("register device status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		DeviceID string `json:"device_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.DeviceID
}

func rtCreateDirect(t *testing.T, router http.Handler, token, targetID string) struct{ ID string } {
	t.Helper()
	rec := rtRequest(t, router, http.MethodPost, "/v1/conversations", token, map[string]any{
		"type": "direct", "user_id": targetID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create direct status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return struct{ ID string }{ID: body.ID}
}

func rtSeedUser(t *testing.T, database *db.DB, email, username string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword("CorrectHorse9!")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	id := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at) VALUES ($1, $2, $3, now())`,
		id, email, username); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Realtime Test')`, id); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		t.Fatalf("insert credentials: %v", err)
	}
	return id
}
