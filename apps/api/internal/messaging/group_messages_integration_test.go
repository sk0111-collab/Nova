//go:build integration

package messaging_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/db"
)

// TestGroupFanoutT023AndRemovedMemberT008 covers the two mandatory P9 cases:
// device_mismatch lists the exact missing/extra devices after membership
// changes, and a removed member's devices receive no later envelopes.
func TestGroupFanoutT023AndRemovedMemberT008(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	router, cfg, database := newTestRouter(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emails := []string{
		"group-msg-a-" + suffix + "@example.test",
		"group-msg-b-" + suffix + "@example.test",
		"group-msg-c-" + suffix + "@example.test",
		"group-msg-d-" + suffix + "@example.test",
	}
	users := make([]uuid.UUID, len(emails))
	for i, email := range emails {
		users[i] = seedConvUser(t, database, email, fmt.Sprintf("group_msg_%s_%d", suffix, i))
	}
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, users)
		_, _ = database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, users)
	})

	tokens := make([]string, len(emails))
	for i, email := range emails {
		tokens[i] = convLogin(t, router, cfg, email)
	}
	memberB, removedC, addedD := users[1], users[2], users[3]
	ownerToken, removedToken := tokens[0], tokens[2]

	deviceA1 := registerMsgDevice(t, router, tokens[0], "A1", "web", 11)
	deviceA2 := registerMsgDevice(t, router, tokens[0], "A2", "ios", 12)
	deviceB := registerMsgDevice(t, router, tokens[1], "B1", "web", 13)
	deviceC := registerMsgDevice(t, router, tokens[2], "C1", "ios", 14)
	deviceD := registerMsgDevice(t, router, tokens[3], "D1", "android", 15)

	created := convRequest(t, router, http.MethodPost, "/v1/conversations", ownerToken, map[string]any{
		"type":       "group",
		"name":       "Fanout group",
		"member_ids": []string{memberB.String(), removedC.String()},
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create group status = %d (%s)", created.Code, created.Body.String())
	}
	group := decodeGroup(t, created.Body.Bytes())

	ciphertext := base64.StdEncoding.EncodeToString([]byte("opaque-group-ciphertext"))
	firstMessage := sendGroupMessage(t, router, ownerToken, group.ID, deviceA1,
		[]string{deviceA2, deviceB, deviceC}, ciphertext)
	assertEnvelopeDevices(t, database, firstMessage, []string{deviceA2, deviceB, deviceC})

	added := convRequest(t, router, http.MethodPost, "/v1/conversations/"+group.ID+"/members", ownerToken,
		map[string]any{"user_ids": []string{addedD.String()}})
	if added.Code != http.StatusOK {
		t.Fatalf("add member status = %d (%s)", added.Code, added.Body.String())
	}

	// T-023: a stale set after a membership addition lists exactly the missing
	// device and no extra devices.
	missing := sendGroupMismatch(t, router, ownerToken, group.ID, deviceA1,
		[]string{deviceA2, deviceB, deviceC}, ciphertext)
	assertMismatch(t, missing, []string{deviceD}, nil)

	removed := convRequest(t, router, http.MethodDelete,
		"/v1/conversations/"+group.ID+"/members/"+removedC.String(), ownerToken, nil)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove member status = %d (%s)", removed.Code, removed.Body.String())
	}

	// T-023: a stale set after removal lists exactly the removed device.
	extra := sendGroupMismatch(t, router, ownerToken, group.ID, deviceA1,
		[]string{deviceA2, deviceB, deviceC, deviceD}, ciphertext)
	assertMismatch(t, extra, nil, []string{deviceC})

	// T-008: the corrected send has no envelope, outbox event, or receipt for
	// the removed member.
	laterMessage := sendGroupMessage(t, router, ownerToken, group.ID, deviceA1,
		[]string{deviceA2, deviceB, deviceD}, ciphertext)
	assertEnvelopeDevices(t, database, laterMessage, []string{deviceA2, deviceB, deviceD})
	for _, table := range []string{"message_envelopes", "outbox"} {
		var count int
		if table == "message_envelopes" {
			if err := database.Pool.QueryRow(ctx, `
				SELECT count(*) FROM message_envelopes
				WHERE message_id = $1 AND recipient_device_id = $2`, laterMessage, deviceC).Scan(&count); err != nil {
				t.Fatalf("count removed-member envelopes: %v", err)
			}
		} else {
			if err := database.Pool.QueryRow(ctx, `
				SELECT count(*) FROM outbox
				WHERE topic = 'envelope.created'
				  AND payload->>'message_id' = $1
				  AND payload->>'recipient_device_id' = $2`, laterMessage, deviceC).Scan(&count); err != nil {
				t.Fatalf("count removed-member outbox rows: %v", err)
			}
		}
		if count != 0 {
			t.Fatalf("%s rows for removed device = %d, want 0", table, count)
		}
	}
	var receipts int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM message_receipts
		WHERE message_id = $1 AND recipient_user_id = $2`, laterMessage, removedC).Scan(&receipts); err != nil {
		t.Fatalf("count removed-member receipts: %v", err)
	}
	if receipts != 0 {
		t.Fatalf("receipts for removed member = %d, want 0", receipts)
	}

	blockedSend := convRequest(t, router, http.MethodPost, "/v1/messages", removedToken, map[string]any{
		"conversation_id":   group.ID,
		"sender_device_id":  deviceC,
		"client_message_id": uuid.NewString(),
		"envelopes": []map[string]any{{
			"recipient_device_id": deviceA1, "envelope_type": 3, "ciphertext": ciphertext,
		}},
	})
	if blockedSend.Code != http.StatusNotFound {
		t.Fatalf("removed member send status = %d (%s)", blockedSend.Code, blockedSend.Body.String())
	}
}

func sendGroupMessage(t *testing.T, router http.Handler, token, conversationID, senderDevice string,
	recipientDevices []string, ciphertext string) string {
	t.Helper()
	rec := convRequest(t, router, http.MethodPost, "/v1/messages", token, map[string]any{
		"conversation_id":   conversationID,
		"sender_device_id":  senderDevice,
		"client_message_id": uuid.NewString(),
		"envelopes":         envelopeMaps(recipientDevices, ciphertext),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("group send status = %d (%s)", rec.Code, rec.Body.String())
	}
	var result struct {
		MessageID string `json:"message_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode send result: %v", err)
	}
	return result.MessageID
}

func sendGroupMismatch(t *testing.T, router http.Handler, token, conversationID, senderDevice string,
	recipientDevices []string, ciphertext string) []byte {
	t.Helper()
	rec := convRequest(t, router, http.MethodPost, "/v1/messages", token, map[string]any{
		"conversation_id":   conversationID,
		"sender_device_id":  senderDevice,
		"client_message_id": uuid.NewString(),
		"envelopes":         envelopeMaps(recipientDevices, ciphertext),
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("mismatch status = %d (%s)", rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func envelopeMaps(deviceIDs []string, ciphertext string) []map[string]any {
	envelopes := make([]map[string]any, 0, len(deviceIDs))
	for _, deviceID := range deviceIDs {
		envelopes = append(envelopes, map[string]any{
			"recipient_device_id": deviceID,
			"envelope_type":       3,
			"ciphertext":          ciphertext,
		})
	}
	return envelopes
}

func assertMismatch(t *testing.T, body []byte, wantMissing, wantExtra []string) {
	t.Helper()
	var result struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Missing []string `json:"missing_devices"`
				Extra   []string `json:"extra_devices"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode mismatch: %v", err)
	}
	if result.Error.Code != "device_mismatch" {
		t.Fatalf("mismatch code = %q, want device_mismatch", result.Error.Code)
	}
	sort.Strings(result.Error.Details.Missing)
	sort.Strings(result.Error.Details.Extra)
	if !equalStrings(result.Error.Details.Missing, wantMissing) ||
		!equalStrings(result.Error.Details.Extra, wantExtra) {
		t.Fatalf("mismatch details = %#v, want missing %v extra %v", result.Error.Details, wantMissing, wantExtra)
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func assertEnvelopeDevices(t *testing.T, database *db.DB, messageID string, want []string) {
	t.Helper()
	rows, err := database.Pool.Query(context.Background(), `
		SELECT recipient_device_id FROM message_envelopes WHERE message_id = $1`, messageID)
	if err != nil {
		t.Fatalf("load envelope devices: %v", err)
	}
	defer rows.Close()
	got := make([]string, 0, len(want))
	for rows.Next() {
		var deviceID uuid.UUID
		if err := rows.Scan(&deviceID); err != nil {
			t.Fatalf("scan envelope device: %v", err)
		}
		got = append(got, deviceID.String())
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate envelope devices: %v", err)
	}
	sort.Strings(got)
	sortedWant := append([]string(nil), want...)
	sort.Strings(sortedWant)
	if !equalStrings(got, sortedWant) {
		t.Fatalf("envelope devices = %v, want %v", got, sortedWant)
	}
}
