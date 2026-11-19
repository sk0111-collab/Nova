package jobs

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
)

// maintenanceBatchSize bounds one maintenance tick so a large backlog is
// drained over several runs without holding a long transaction open.
const maintenanceBatchSize = 500

// ExpireEnvelopes deletes message_envelopes whose retention window has ended.
// Ciphertext is never retained past expires_at (Section 13). Rows are claimed
// with FOR UPDATE SKIP LOCKED so multiple worker replicas do not race, and the
// job is idempotent: a second run finds nothing.
func ExpireEnvelopes(ctx context.Context, database *db.DB) (int64, error) {
	var deleted int64
	err := database.WithTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM message_envelopes
			WHERE id IN (
				SELECT id FROM message_envelopes
				WHERE expires_at < now()
				ORDER BY expires_at
				LIMIT $1
				FOR UPDATE SKIP LOCKED
			)`, maintenanceBatchSize)
		if err != nil {
			return fmt.Errorf("delete expired envelopes: %w", err)
		}
		deleted = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// PurgeMessageMeta deletes message metadata older than 30 days once no
// envelopes remain (all recipients acked, or the envelopes expired and were
// removed). Receipt rows cascade via the foreign key (Section 13). Rows are
// claimed with FOR UPDATE SKIP LOCKED and the job is idempotent.
func PurgeMessageMeta(ctx context.Context, database *db.DB) (int64, error) {
	var deleted int64
	err := database.WithTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM messages
			WHERE id IN (
				SELECT m.id FROM messages m
				WHERE m.created_at < now() - interval '30 days'
				  AND NOT EXISTS (SELECT 1 FROM message_envelopes e WHERE e.message_id = m.id)
				ORDER BY m.created_at
				LIMIT $1
				FOR UPDATE SKIP LOCKED
			)`, maintenanceBatchSize)
		if err != nil {
			return fmt.Errorf("purge old message metadata: %w", err)
		}
		deleted = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
