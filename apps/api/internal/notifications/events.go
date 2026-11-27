package notifications

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// OutboxTopicCreated is the domain event written in the same transaction as a
// notification row. The worker republishes it as a Section 10.2 frame.
const OutboxTopicCreated = "notification.created"

// CreatedEvent is the content-free outbox payload. It carries only the ids the
// server needs to route a bare "you have something new" signal.
type CreatedEvent struct {
	UserID         string `json:"user_id"`
	NotificationID string `json:"notification_id"`
}

// InsertParams describes a notification to store and announce.
type InsertParams struct {
	UserID     uuid.UUID
	Type       string
	ActorID    *uuid.UUID
	EntityType string
	EntityID   *uuid.UUID
}

// InsertCreated stores a notification and queues its outbox event atomically.
// Callers must pass an open transaction so a committed notification can never
// lack its realtime trigger (Section 10.4).
func InsertCreated(ctx context.Context, tx pgx.Tx, params InsertParams) (uuid.UUID, error) {
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO notifications (user_id, type, actor_id, entity_type, entity_id)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id`, params.UserID, params.Type, params.ActorID, params.EntityType, params.EntityID).
		Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("insert notification: %w", err)
	}

	payload, err := json.Marshal(CreatedEvent{
		UserID:         params.UserID.String(),
		NotificationID: id.String(),
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("encode notification event: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO outbox (topic, payload) VALUES ($1, $2)`, OutboxTopicCreated, payload); err != nil {
		return uuid.Nil, fmt.Errorf("queue notification event: %w", err)
	}
	return id, nil
}
