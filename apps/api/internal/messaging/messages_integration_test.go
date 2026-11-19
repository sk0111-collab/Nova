//go:build integration

package messaging_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMessageSendAlgorithmAndIdempotency(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "msg-a-" + suffix + "@example.test"
	emailB := "msg-b-" + suffix + "@example.test"
	userA := seedConvUser(t, database, emailA, "msg_a_"+suffix)
	userB := seedConvUser(t, database, emailB, "msg_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB})
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`,
			[]uuid.UUID{userA, userB})
	})

	tokenA := convLogin(t, router, cfg, emailA)
	tokenB := convLogin(t, router, cfg, emailB)
	deviceA := registerMsgDevice(t, router, tokenA, "A Phone", "ios", 1)
	deviceB := registerMsgDevice(t, router, tokenB, "B Phone", "web", 2)
	conversation := createDirect(t, router, tokenA, userB.String())

	ciphertext := base64.StdEncoding.EncodeToString([]byte("opaque-ciphertext-do-not-read"))
	clientMessageID := uuid.NewString()
	sendBody := map[string]any{
		"conversation_id":   conversation.ID,
		"sender_device_id":  deviceA,
		"client_message_id": clientMessageID,
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB,
			"envelope_type":       3,
			"ciphertext":          ciphertext,
		}},
	}

	first := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, sendBody)
	if first.Code != http.StatusCreated {
		t.Fatalf("send status = %d (%s)", first.Code, first.Body.String())
	}
	var result struct {
		MessageID string `json:"message_id"`
		CreatedAt string `json:"created_at"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode send result: %v", err)
	}
	if _, err := uuid.Parse(result.MessageID); err != nil {
		t.Fatalf("message id is not a UUID: %v", err)
	}

	// Metadata, envelope, receipt, and outbox rows are all written.
	var envelopes, receipts, outbox int
	if err := database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM message_envelopes WHERE message_id = $1`, result.MessageID).Scan(&envelopes); err != nil {
		t.Fatalf("count envelopes: %v", err)
	}
	if err := database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM message_receipts WHERE message_id = $1`, result.MessageID).Scan(&receipts); err != nil {
		t.Fatalf("count receipts: %v", err)
	}
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM outbox
		WHERE topic = 'envelope.created' AND payload->>'message_id' = $1`, result.MessageID).Scan(&outbox); err != nil {
		t.Fatalf("count outbox rows: %v", err)
	}
	if envelopes != 1 || receipts != 1 || outbox != 1 {
		t.Fatalf("envelopes/receipts/outbox = %d/%d/%d, want 1/1/1", envelopes, receipts, outbox)
	}
	var storedCiphertext []byte
	var storedRecipient uuid.UUID
	if err := database.Pool.QueryRow(ctx, `
		SELECT recipient_device_id, ciphertext FROM message_envelopes WHERE message_id = $1`, result.MessageID).
		Scan(&storedRecipient, &storedCiphertext); err != nil {
		t.Fatalf("load stored envelope: %v", err)
	}
	if storedRecipient.String() != deviceB || string(storedCiphertext) != "opaque-ciphertext-do-not-read" {
		t.Fatalf("stored envelope = %s / %q", storedRecipient, storedCiphertext)
	}

	// Identical replay returns the original body.
	replay := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, sendBody)
	if replay.Code != http.StatusCreated || replay.Body.String() != first.Body.String() {
		t.Fatalf("replay status/body = %d/%s (original %s)", replay.Code, replay.Body.String(), first.Body.String())
	}
	var messageCount int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM messages WHERE sender_device_id = $1 AND client_message_id = $2`,
		deviceA, clientMessageID).Scan(&messageCount); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if messageCount != 1 {
		t.Fatalf("messages after replay = %d, want 1", messageCount)
	}

	// Replay with different ciphertext is a conflict.
	changed := map[string]any{
		"conversation_id":   conversation.ID,
		"sender_device_id":  deviceA,
		"client_message_id": clientMessageID,
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB,
			"envelope_type":       3,
			"ciphertext":          base64.StdEncoding.EncodeToString([]byte("different ciphertext")),
		}},
	}
	conflict := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, changed)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflicting replay status = %d (%s)", conflict.Code, conflict.Body.String())
	}

	// device_mismatch reports exact missing and extra device sets.
	extraDevice := uuid.NewString()
	mismatchBody := map[string]any{
		"conversation_id":   conversation.ID,
		"sender_device_id":  deviceA,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": extraDevice,
			"envelope_type":       3,
			"ciphertext":          ciphertext,
		}},
	}
	mismatch := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, mismatchBody)
	if mismatch.Code != http.StatusConflict {
		t.Fatalf("device mismatch status = %d (%s)", mismatch.Code, mismatch.Body.String())
	}
	var mismatchResult struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Missing []string `json:"missing_devices"`
				Extra   []string `json:"extra_devices"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(mismatch.Body.Bytes(), &mismatchResult); err != nil {
		t.Fatalf("decode mismatch: %v", err)
	}
	if mismatchResult.Error.Code != "device_mismatch" ||
		len(mismatchResult.Error.Details.Missing) != 1 || mismatchResult.Error.Details.Missing[0] != deviceB ||
		len(mismatchResult.Error.Details.Extra) != 1 || mismatchResult.Error.Details.Extra[0] != extraDevice {
		t.Fatalf("mismatch details = %#v", mismatchResult)
	}

	// A sender device bound to another session is refused.
	otherToken := convLogin(t, router, cfg, emailA)
	wrongSession := convRequest(t, router, http.MethodPost, "/v1/messages", otherToken, map[string]any{
		"conversation_id":   conversation.ID,
		"sender_device_id":  deviceA,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB, "envelope_type": 3, "ciphertext": ciphertext,
		}},
	})
	if wrongSession.Code != http.StatusNotFound {
		t.Fatalf("wrong-session send status = %d (%s)", wrongSession.Code, wrongSession.Body.String())
	}

	// A non-member gets 404 rather than a membership leak.
	emailC := "msg-c-" + suffix + "@example.test"
	userC := seedConvUser(t, database, emailC, "msg_c_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM conversations WHERE created_by = $1`, userC)
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = $1`, userC)
	})
	tokenC := convLogin(t, router, cfg, emailC)
	conversationBC := createDirect(t, router, tokenB, userC.String())
	deviceC := registerMsgDevice(t, router, tokenC, "C Phone", "android", 3)
	nonMember := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, map[string]any{
		"conversation_id":   conversationBC.ID,
		"sender_device_id":  deviceA,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceC, "envelope_type": 3, "ciphertext": ciphertext,
		}},
	})
	if nonMember.Code != http.StatusNotFound {
		t.Fatalf("non-member send status = %d (%s)", nonMember.Code, nonMember.Body.String())
	}

	// Empty and oversized ciphertexts are rejected.
	empty := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, map[string]any{
		"conversation_id":   conversation.ID,
		"sender_device_id":  deviceA,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB, "envelope_type": 3, "ciphertext": "",
		}},
	})
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty ciphertext status = %d (%s)", empty.Code, empty.Body.String())
	}
	oversized := convRequest(t, router, http.MethodPost, "/v1/messages", tokenA, map[string]any{
		"conversation_id":   conversation.ID,
		"sender_device_id":  deviceA,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceB,
			"envelope_type":       3,
			"ciphertext":          base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 65537)),
		}},
	})
	if oversized.Code != http.StatusBadRequest {
		t.Fatalf("oversized ciphertext status = %d (%s)", oversized.Code, oversized.Body.String())
	}
}

func registerMsgDevice(t *testing.T, router http.Handler, token, name, platform string, seed int) string {
	t.Helper()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 65))
	sig := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(seed)}, 64))
	rec := convRequest(t, router, http.MethodPost, "/v1/devices", token, map[string]any{
		"name": name, "platform": platform, "registration_id": seed,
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
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode device id: %v", err)
	}
	return body.DeviceID
}
