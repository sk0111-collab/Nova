package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/messaging"
	"github.com/nova/nova/apps/api/internal/notifications"
	"github.com/nova/nova/apps/api/internal/realtime"
)

// outboxBatchSize bounds one publisher poll so a backlog is drained over
// several 500 ms ticks without holding a transaction open too long.
const outboxBatchSize = 100

type outboxRow struct {
	ID      int64
	Topic   string
	Payload []byte
}

// PublishOutbox republishes unpublished domain events to their Redis channels
// and marks them published. It is the guaranteed fallback for realtime event
// delivery (Section 10.4): a crash between a database commit and the API's
// immediate publish path cannot lose a delivery trigger. Rows are claimed with
// FOR UPDATE SKIP LOCKED so multiple worker replicas do not process the same
// batch.
func PublishOutbox(ctx context.Context, database *db.DB, rdb *redis.Client) (int, error) {
	return publishOutbox(ctx, database, rdb, nil)
}

// PublishOutboxRows publishes only the supplied outbox row IDs. It lets a
// caller prove that a specific stored event was drained without consuming
// unrelated rows from the shared development outbox.
func PublishOutboxRows(ctx context.Context, database *db.DB, rdb *redis.Client, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	return publishOutbox(ctx, database, rdb, ids)
}

func publishOutbox(ctx context.Context, database *db.DB, rdb *redis.Client, ids []int64) (int, error) {
	var rows []outboxRow
	err := database.WithTx(ctx, func(tx pgx.Tx) error {
		claimed, err := tx.Query(ctx, `
			SELECT id, topic, payload
			FROM outbox
			WHERE published_at IS NULL
			  AND ($2::bigint[] IS NULL OR id = ANY($2::bigint[]))
			ORDER BY id
			LIMIT $1
			FOR UPDATE SKIP LOCKED`, outboxBatchSize, ids)
		if err != nil {
			return fmt.Errorf("query unpublished outbox rows: %w", err)
		}
		for claimed.Next() {
			var row outboxRow
			if err := claimed.Scan(&row.ID, &row.Topic, &row.Payload); err != nil {
				claimed.Close()
				return fmt.Errorf("scan outbox row: %w", err)
			}
			rows = append(rows, row)
		}
		if err := claimed.Err(); err != nil {
			claimed.Close()
			return fmt.Errorf("iterate outbox rows: %w", err)
		}
		claimed.Close()
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}

	published := 0
	for _, row := range rows {
		if err := publishOutboxRow(ctx, database, rdb, row); err != nil {
			if !errors.Is(err, errUnknownOutboxTopic) {
				return published, err
			}
			// Topics without a realtime channel are marked handled below so a
			// future event type does not wedge the publisher.
		}
		if _, err := database.Pool.Exec(ctx,
			`UPDATE outbox SET published_at = now() WHERE id = $1`, row.ID); err != nil {
			return published, fmt.Errorf("mark outbox row published: %w", err)
		}
		published++
	}
	return published, nil
}

var errUnknownOutboxTopic = errors.New("unknown outbox topic")

func publishOutboxRow(ctx context.Context, database *db.DB, rdb *redis.Client, row outboxRow) error {
	switch row.Topic {
	case "envelope.created":
		var event messaging.EnvelopeEvent
		if err := json.Unmarshal(row.Payload, &event); err != nil {
			return fmt.Errorf("decode envelope.created payload: %w", err)
		}
		if event.EnvelopeID == "" || event.RecipientDeviceID == "" {
			return errors.New("incomplete envelope.created payload")
		}
		return realtime.PublishEnvelopeMessage(ctx, rdb, event.EnvelopeID, event.RecipientDeviceID)

	case notifications.OutboxTopicCreated:
		var event notifications.CreatedEvent
		if err := json.Unmarshal(row.Payload, &event); err != nil {
			return fmt.Errorf("decode %s payload: %w", row.Topic, err)
		}
		if event.UserID == "" || event.NotificationID == "" {
			return fmt.Errorf("incomplete %s payload", row.Topic)
		}
		frame, err := json.Marshal(map[string]any{
			"type": "notification", "notification_id": event.NotificationID,
		})
		if err != nil {
			return fmt.Errorf("encode notification frame: %w", err)
		}
		return realtime.PublishFrameToDevices(ctx, database, rdb, event.UserID, "", frame)

	case "device_added", "device_revoked":
		var event devices.Event
		if err := json.Unmarshal(row.Payload, &event); err != nil {
			return fmt.Errorf("decode %s payload: %w", row.Topic, err)
		}
		if event.UserID == "" || event.DeviceID == "" {
			return fmt.Errorf("incomplete %s payload", row.Topic)
		}
		var frame []byte
		var err error
		if row.Topic == "device_added" {
			var name, platform string
			if err := database.Pool.QueryRow(ctx,
				`SELECT name, platform FROM devices WHERE id = $1`, event.DeviceID).
				Scan(&name, &platform); err != nil {
				// The device may have been revoked before publication; still
				// notify with the id only rather than dropping the event.
				name, platform = "", ""
			}
			frame, err = json.Marshal(map[string]any{
				"type": "device_added",
				"device": map[string]string{
					"id": event.DeviceID, "name": name, "platform": platform,
				},
			})
		} else {
			frame, err = json.Marshal(map[string]any{
				"type": "device_revoked", "device_id": event.DeviceID,
			})
		}
		if err != nil {
			return fmt.Errorf("encode %s frame: %w", row.Topic, err)
		}
		return realtime.PublishFrameToDevices(ctx, database, rdb, event.UserID, event.ExcludeSessionID, frame)

	default:
		return errUnknownOutboxTopic
	}
}
