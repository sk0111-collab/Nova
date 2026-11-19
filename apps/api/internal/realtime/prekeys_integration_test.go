//go:build integration

package realtime_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/keys"
)

// TestPreKeysLowFrameEmittedWhenCountBelowThreshold proves P4-T7: consuming a
// device's last one-time prekey (count below 20) sends that device a
// Section 10.2 prekeys_low frame carrying the remaining count.
func TestPreKeysLowFrameEmittedWhenCountBelowThreshold(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "pl-a-" + suffix + "@example.test"
	emailB := "pl-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "pl_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "pl_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 16)
	// B holds a live socket so it can observe the replenishment notification.
	connB := rtDial(t, env, tokenB, deviceB)
	defer connB.CloseNow()
	rtExpectHello(t, ctx, connB, deviceB)

	// A fetches B's bundle, consuming B's single one-time prekey (count 0 < 20).
	bundles := rtRequest(t, env.router, http.MethodPost, "/v1/keys/bundles", tokenA, map[string]any{
		"user_id": userB.String(),
	})
	if bundles.Code != http.StatusOK {
		t.Fatalf("bundles status = %d (%s)", bundles.Code, bundles.Body.String())
	}

	low := rtReadFrame(t, ctx, connB)
	if rtFrameType(low) != "prekeys_low" {
		t.Fatalf("frame after bundle fetch = %#v", low)
	}
	var count int
	if err := json.Unmarshal(low["count"], &count); err != nil {
		t.Fatalf("decode prekeys_low count: %v", err)
	}
	if count != 0 || count >= keys.LowPreKeyThreshold {
		t.Fatalf("prekeys_low count = %d, want 0", count)
	}
}

// TestNoPreKeysLowFrameWhenCountAboveThreshold proves the notification is not
// sent while a device still has at least 20 one-time prekeys remaining.
func TestNoPreKeysLowFrameWhenCountAboveThreshold(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "ph-a-" + suffix + "@example.test"
	emailB := "ph-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "ph_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "ph_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 17)
	// Top B up to 21 one-time prekeys so one consumption leaves 20 (>= 20).
	publicKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{17}, 65))
	items := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		items = append(items, map[string]any{"id": 1000 + i, "public_key": publicKey})
	}
	add := rtRequest(t, env.router, http.MethodPost, "/v1/keys/prekeys", tokenB, map[string]any{
		"device_id": deviceB, "one_time_prekeys": items,
	})
	if add.Code != http.StatusNoContent {
		t.Fatalf("add prekeys status = %d (%s)", add.Code, add.Body.String())
	}

	connB := rtDial(t, env, tokenB, deviceB)
	defer connB.CloseNow()
	rtExpectHello(t, ctx, connB, deviceB)

	bundles := rtRequest(t, env.router, http.MethodPost, "/v1/keys/bundles", tokenA, map[string]any{
		"user_id": userB.String(),
	})
	if bundles.Code != http.StatusOK {
		t.Fatalf("bundles status = %d (%s)", bundles.Code, bundles.Body.String())
	}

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
		t.Fatalf("unexpected prekeys_low frame above threshold: %#v", f)
	case err := <-errCh:
		t.Fatalf("socket read failed: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
}
