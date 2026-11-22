package jobs

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/platform"
)

// ExpireAttachments removes attachment rows past their retention window and
// deletes their private-bucket objects. The object delete runs first because
// S3/MinIO delete is idempotent; if the DB delete fails, the next tick repeats
// a harmless delete before trying the row again.
func ExpireAttachments(ctx context.Context, database *db.DB, blob platform.Blob) (int64, error) {
	rows, err := database.Pool.Query(ctx, `
		SELECT id, storage_key FROM attachments
		WHERE expires_at < now()
		ORDER BY expires_at
		LIMIT $1`, maintenanceBatchSize)
	if err != nil {
		return 0, fmt.Errorf("list expired attachments: %w", err)
	}

	type expired struct {
		id         uuid.UUID
		storageKey string
	}
	pending := make([]expired, 0, maintenanceBatchSize)
	for rows.Next() {
		var item expired
		if err := rows.Scan(&item.id, &item.storageKey); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan expired attachment: %w", err)
		}
		pending = append(pending, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("iterate expired attachments: %w", err)
	}
	rows.Close()
	if len(pending) == 0 {
		return 0, nil
	}

	ids := make([]uuid.UUID, 0, len(pending))
	for _, item := range pending {
		if err := blob.Delete(ctx, item.storageKey); err != nil {
			return 0, err
		}
		ids = append(ids, item.id)
	}

	tag, err := database.Pool.Exec(ctx, `DELETE FROM attachments WHERE id = ANY($1)`, ids)
	if err != nil {
		return 0, fmt.Errorf("delete expired attachments: %w", err)
	}
	return tag.RowsAffected(), nil
}
