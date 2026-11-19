//go:build integration

package realtime_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
)

// TestP4DoD is the end-to-end Phase 4 acceptance test: two users with two
// devices each exchange messages online and offline, delivery/read ticks are
// observed over the WebSocket and through the meta endpoint, and no plaintext
// is stored in the database.
func TestP4DoD(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "dod-a-" + suffix + "@example.test"
	emailB := "dod-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "dod_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "dod_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	a1 := rtRegisterDevice(t, env.router, tokenA, 20)
	a2 := rtRegisterDevice(t, env.router, tokenA, 21)
	b1 := rtRegisterDevice(t, env.router, tokenB, 22)
	b2 := rtRegisterDevice(t, env.router, tokenB, 23)
	conversation := rtCreateDirect(t, env.router, tokenA, userB.String())

	// A1 observes receipts; B1 is the online recipient. A2 and B2 stay offline
	// initially so their envelopes persist for later drain.
	connA1 := rtDial(t, env, tokenA, a1)
	defer connA1.CloseNow()
	rtExpectHello(t, ctx, connA1, a1)
	connB1 := rtDial(t, env, tokenB, b1)
	defer connB1.CloseNow()
	rtExpectHello(t, ctx, connB1, b1)

	plaintext := "DOD_SECRET_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ciphertext := xorMask(plaintext)
	reversePlaintext := "reverse-" + plaintext
	reverseCiphertext := xorMask(reversePlaintext)

	// Online+offline send from A1: the exact recipient set includes A's other
	// device (A2) and both of B's devices (Section 8.5 step 4).
	msgAB := rtSendToDevices(t, env, tokenA, a1, conversation.ID,
		[]string{a2, b1, b2}, string(ciphertext))
	onlineFrame := rtReadFrame(t, ctx, connB1)
	if rtFrameType(onlineFrame) != "envelope" || rtString(t, onlineFrame, "message_id") != msgAB {
		t.Fatalf("online envelope = %#v", onlineFrame)
	}
	if err := wsjson.Write(ctx, connB1, map[string]any{
		"type": "ack", "envelope_ids": []string{rtString(t, onlineFrame, "envelope_id")},
	}); err != nil {
		t.Fatalf("ack online envelope: %v", err)
	}
	// Delivered tick reaches the sender's online device.
	delivered := rtReadFrame(t, ctx, connA1)
	if rtFrameType(delivered) != "receipt" || rtString(t, delivered, "kind") != "delivered" ||
		rtString(t, delivered, "user_id") != userB.String() {
		t.Fatalf("delivered receipt = %#v", delivered)
	}

	// Read tick: B marks the message read; A1 observes the read receipt.
	read := rtRequest(t, env.router, http.MethodPost, "/v1/receipts/read", tokenB, map[string]any{
		"conversation_id": conversation.ID, "up_to_message_id": msgAB,
	})
	if read.Code != http.StatusNoContent {
		t.Fatalf("mark read status = %d (%s)", read.Code, read.Body.String())
	}
	readFrame := rtReadFrame(t, ctx, connA1)
	if rtFrameType(readFrame) != "receipt" || rtString(t, readFrame, "kind") != "read" {
		t.Fatalf("read receipt = %#v", readFrame)
	}

	// Offline delivery: B2 connects after the send and drains its envelope.
	connB2 := rtDial(t, env, tokenB, b2)
	defer connB2.CloseNow()
	rtExpectHello(t, ctx, connB2, b2)
	offlineFrame := rtReadFrame(t, ctx, connB2)
	if rtFrameType(offlineFrame) != "envelope" || rtString(t, offlineFrame, "message_id") != msgAB {
		t.Fatalf("offline drain envelope = %#v", offlineFrame)
	}

	// Reverse-direction send from B1 while A1 is online; A2 is offline.
	msgBA := rtSendToDevices(t, env, tokenB, b1, conversation.ID,
		[]string{b2, a1, a2}, string(reverseCiphertext))
	reverseFrame := rtReadFrame(t, ctx, connA1)
	if rtFrameType(reverseFrame) != "envelope" || rtString(t, reverseFrame, "message_id") != msgBA {
		t.Fatalf("reverse envelope on A1 = %#v", reverseFrame)
	}
	// B2 is now online and also receives the new message from B1.
	reverseB2 := rtReadFrame(t, ctx, connB2)
	if rtFrameType(reverseB2) != "envelope" || rtString(t, reverseB2, "message_id") != msgBA {
		t.Fatalf("reverse envelope on B2 = %#v", reverseB2)
	}
	if err := wsjson.Write(ctx, connA1, map[string]any{
		"type": "ack", "envelope_ids": []string{rtString(t, reverseFrame, "envelope_id")},
	}); err != nil {
		t.Fatalf("ack reverse envelope: %v", err)
	}
	reverseReceipt := rtReadFrame(t, ctx, connB1)
	if rtFrameType(reverseReceipt) != "receipt" || rtString(t, reverseReceipt, "kind") != "delivered" ||
		rtString(t, reverseReceipt, "user_id") != userA.String() {
		t.Fatalf("reverse delivered receipt = %#v", reverseReceipt)
	}

	// Meta endpoint rebuilds the sent/delivered/read ticks without content.
	meta := rtRequest(t, env.router, http.MethodGet,
		"/v1/conversations/"+conversation.ID+"/meta", tokenA, nil)
	if meta.Code != http.StatusOK {
		t.Fatalf("meta status = %d (%s)", meta.Code, meta.Body.String())
	}
	var page struct {
		Items []struct {
			ID          string  `json:"id"`
			CreatedAt   string  `json:"created_at"`
			DeliveredAt *string `json:"delivered_at"`
			ReadAt      *string `json:"read_at"`
		} `json:"items"`
	}
	if err := json.Unmarshal(meta.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	byID := make(map[string]struct {
		DeliveredAt *string
		ReadAt      *string
	})
	for _, item := range page.Items {
		byID[item.ID] = struct {
			DeliveredAt *string
			ReadAt      *string
		}{item.DeliveredAt, item.ReadAt}
		if item.CreatedAt == "" {
			t.Fatalf("meta item %s missing created_at", item.ID)
		}
	}
	msgs, ok := byID[msgAB]
	if !ok || msgs.DeliveredAt == nil || msgs.ReadAt == nil {
		t.Fatalf("message %s missing delivered/read ticks in meta: %#v", msgAB, byID)
	}
	rev, ok := byID[msgBA]
	if !ok || rev.DeliveredAt == nil {
		t.Fatalf("message %s missing delivered tick in meta: %#v", msgBA, byID)
	}
	if strings.Contains(strings.ToLower(meta.Body.String()), "ciphertext") {
		t.Fatalf("meta response leaked ciphertext: %s", meta.Body.String())
	}

	// Confidentiality: neither plaintext marker is stored anywhere in the DB.
	assertNoPlaintextAnywhere(t, env.database, plaintext)
	assertNoPlaintextAnywhere(t, env.database, reversePlaintext)
}

// xorMask simulates client-side encryption: the server only ever sees the
// opaque, masked bytes, never the plaintext.
func xorMask(plaintext string) []byte {
	out := make([]byte, len(plaintext))
	for i := range plaintext {
		out[i] = plaintext[i] ^ 0x5a
	}
	return out
}
