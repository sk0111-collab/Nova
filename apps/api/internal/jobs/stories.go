package jobs

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
)

// ExpireStories deletes stories whose 24-hour window has ended. Views cascade
// with their story. Rows are claimed with FOR UPDATE SKIP LOCKED so multiple
// workers do not race; re-running the job is a no-op once the backlog is gone.
func ExpireStories(ctx context.Context, database *db.DB) (int64, error) {
	var deleted int64
	err := database.WithTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			DELETE FROM stories
			WHERE id IN (
				SELECT id FROM stories
				WHERE expires_at <= now()
				ORDER BY expires_at
				LIMIT $1
				FOR UPDATE SKIP LOCKED
			)`, maintenanceBatchSize)
		if err != nil {
			return fmt.Errorf("delete expired stories: %w", err)
		}
		deleted = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
