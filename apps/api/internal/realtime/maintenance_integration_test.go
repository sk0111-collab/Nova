//go:build integration

package realtime_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/jobs"
)

// TestEnvelopeExpiryRemovesOnlyExpiredRows proves the envelope_expiry job from
// Section 13: envelopes past expires_at are deleted, live ones are retained,
// message metadata survives, and the job is idempotent.
func TestEnvelopeExpiryRemovesOnlyExpiredRows(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "exp-a-" + suffix + "@example.test"
	emailB := "exp-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "exp_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "exp_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceA := rtRegisterDevice(t, env.router, tokenA, 11)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 12)
	conversation := rtCreateDirect(t, env.router, tokenA, userB.String())

	expiredMessage := rtSend(t, env, tokenA, deviceA, conversation.ID, deviceB, "expired-ciphertext")
	liveMessage := rtSend(t, env, tokenA, deviceA, conversation.ID, deviceB, "live-ciphertext")

	// Backdate only the first envelope past its retention window.
	tag, err := env.database.Pool.Exec(ctx, `
		UPDATE message_envelopes SET expires_at = now() - interval '1 hour'
		WHERE message_id = $1`, uuid.MustParse(expiredMessage))
	if err != nil {
		t.Fatalf("backdate expired envelope: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("backdated %d envelopes, want 1", tag.RowsAffected())
	}

	deleted, err := jobs.ExpireEnvelopes(ctx, env.database)
	if err != nil {
		t.Fatalf("expire envelopes: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("expired %d envelopes, want 1", deleted)
	}

	var expiredCount, liveCount int
	if err := env.database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM message_envelopes WHERE message_id = $1`, uuid.MustParse(expiredMessage)).Scan(&expiredCount); err != nil {
		t.Fatalf("count expired envelope: %v", err)
	}
	if err := env.database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM message_envelopes WHERE message_id = $1`, uuid.MustParse(liveMessage)).Scan(&liveCount); err != nil {
		t.Fatalf("count live envelope: %v", err)
	}
	if expiredCount != 0 || liveCount != 1 {
		t.Fatalf("envelopes after expiry: expired=%d live=%d", expiredCount, liveCount)
	}

	// Message metadata is kept; only ciphertext is expired.
	var messages int
	if err := env.database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM messages WHERE id = ANY($1::uuid[])`,
		[]uuid.UUID{uuid.MustParse(expiredMessage), uuid.MustParse(liveMessage)}).Scan(&messages); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if messages != 2 {
		t.Fatalf("messages after expiry = %d, want 2", messages)
	}

	// Idempotent: a second run has nothing left to delete.
	deleted, err = jobs.ExpireEnvelopes(ctx, env.database)
	if err != nil {
		t.Fatalf("expire envelopes again: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("second expiry run deleted %d, want 0", deleted)
	}
}

// TestMessageMetaPurgeRemovesOnlyOldEnvelopeFreeRows proves the
// message_meta_purge job from Section 13: messages older than 30 days with no
// remaining envelopes are removed (with cascading receipts), recent messages
// and old messages that still have envelopes are retained, and the job is
// idempotent.
func TestMessageMetaPurgeRemovesOnlyOldEnvelopeFreeRows(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "purge-a-" + suffix + "@example.test"
	emailB := "purge-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "purge_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "purge_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceA := rtRegisterDevice(t, env.router, tokenA, 13)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 14)
	conversation := rtCreateDirect(t, env.router, tokenA, userB.String())

	oldAcked := rtSend(t, env, tokenA, deviceA, conversation.ID, deviceB, "old-acked-ciphertext")
	oldPending := rtSend(t, env, tokenA, deviceA, conversation.ID, deviceB, "old-pending-ciphertext")
	recentAcked := rtSend(t, env, tokenA, deviceA, conversation.ID, deviceB, "recent-acked-ciphertext")

	// Simulate acks by removing envelopes for the two "acked" messages.
	if _, err := env.database.Pool.Exec(ctx, `
		DELETE FROM message_envelopes WHERE message_id = ANY($1::uuid[])`,
		[]uuid.UUID{uuid.MustParse(oldAcked), uuid.MustParse(recentAcked)}); err != nil {
		t.Fatalf("delete acked envelopes: %v", err)
	}
	// Backdate the two "old" messages past the 30-day retention window.
	if _, err := env.database.Pool.Exec(ctx, `
		UPDATE messages SET created_at = now() - interval '31 days'
		WHERE id = ANY($1::uuid[])`,
		[]uuid.UUID{uuid.MustParse(oldAcked), uuid.MustParse(oldPending)}); err != nil {
		t.Fatalf("backdate old messages: %v", err)
	}

	deleted, err := jobs.PurgeMessageMeta(ctx, env.database)
	if err != nil {
		t.Fatalf("purge message meta: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("purged %d messages, want 1", deleted)
	}

	// Only the old, envelope-free message is removed.
	var remaining int
	if err := env.database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM messages WHERE id = $1`, uuid.MustParse(oldAcked)).Scan(&remaining); err != nil {
		t.Fatalf("count purged message: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("old acked message still present: %d", remaining)
	}
	for name, id := range map[string]string{"old pending": oldPending, "recent acked": recentAcked} {
		if err := env.database.Pool.QueryRow(ctx,
			`SELECT count(*) FROM messages WHERE id = $1`, uuid.MustParse(id)).Scan(&remaining); err != nil {
			t.Fatalf("count %s message: %v", name, err)
		}
		if remaining != 1 {
			t.Fatalf("%s message was purged: %d", name, remaining)
		}
	}

	// Receipts for the purged message cascaded away.
	var receipts int
	if err := env.database.Pool.QueryRow(ctx,
		`SELECT count(*) FROM message_receipts WHERE message_id = $1`, uuid.MustParse(oldAcked)).Scan(&receipts); err != nil {
		t.Fatalf("count cascaded receipts: %v", err)
	}
	if receipts != 0 {
		t.Fatalf("receipts not cascaded after purge: %d", receipts)
	}

	// Idempotent: a second run has nothing left to purge.
	deleted, err = jobs.PurgeMessageMeta(ctx, env.database)
	if err != nil {
		t.Fatalf("purge message meta again: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("second purge run deleted %d, want 0", deleted)
	}
}
