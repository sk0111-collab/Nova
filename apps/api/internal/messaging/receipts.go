package messaging

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// ReceiptEvent is emitted when a delivered or read receipt changes. The
// realtime layer turns it into the Section 10.2 receipt frame.
type ReceiptEvent struct {
	MessageID      string `json:"message_id"`
	ConversationID string `json:"conversation_id"`
	UserID         string `json:"user_id"`
	Kind           string `json:"kind"`
	At             string `json:"at"`
}

// ReceiptHook notifies the realtime layer of receipt changes.
type ReceiptHook interface {
	ReceiptChanged(ctx context.Context, event ReceiptEvent) error
}

// NoopReceiptHook discards receipt notifications.
type NoopReceiptHook struct{}

// ReceiptChanged implements ReceiptHook.
func (NoopReceiptHook) ReceiptChanged(context.Context, ReceiptEvent) error { return nil }

// MarkRead sets read_at for the caller's receipts on messages up to and
// including up_to_message_id (Section 8.5). If the caller disabled read
// receipts, nothing is stored and no notification is emitted.
func (s *Service) MarkRead(ctx context.Context, callerID, conversationID, upToMessageID string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	conversation, err := uuid.Parse(conversationID)
	if err != nil {
		return ErrNotFound
	}
	upTo, err := uuid.Parse(upToMessageID)
	if err != nil {
		return ErrInvalidRequest
	}

	// Membership, the up-to message's conversation, and the privacy setting
	// are checked together. All object-level refusals are 404 (Section 9.3).
	var readReceipts bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT COALESCE((p.settings->>'read_receipts')::boolean, true)
		FROM conversation_members cm
		JOIN user_profiles p ON p.user_id = cm.user_id
		WHERE cm.conversation_id = $1 AND cm.user_id = $2 AND cm.left_at IS NULL
		  AND EXISTS (SELECT 1 FROM messages WHERE id = $3 AND conversation_id = $1)`,
		conversation, caller, upTo).Scan(&readReceipts); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("verify read receipt request: %w", err)
	}
	if !readReceipts {
		return nil
	}

	var upToCreatedAt time.Time
	var upToID uuid.UUID
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT created_at, id FROM messages WHERE id = $1`, upTo).
		Scan(&upToCreatedAt, &upToID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("load up-to message: %w", err)
	}

	rows, err := s.DB.Pool.Query(ctx, `
		UPDATE message_receipts r
		SET read_at = now()
		FROM messages m
		WHERE r.message_id = m.id
		  AND r.recipient_user_id = $1
		  AND r.read_at IS NULL
		  AND m.conversation_id = $2
		  AND (m.created_at, m.id) <= ($3::timestamptz, $4::uuid)
		RETURNING r.message_id, m.conversation_id, r.read_at`, caller, conversation, upToCreatedAt, upToID)
	if err != nil {
		return fmt.Errorf("update read receipts: %w", err)
	}
	events := make([]ReceiptEvent, 0)
	for rows.Next() {
		var messageID, conversationID uuid.UUID
		var at time.Time
		if err := rows.Scan(&messageID, &conversationID, &at); err != nil {
			rows.Close()
			return fmt.Errorf("scan read receipt: %w", err)
		}
		events = append(events, ReceiptEvent{
			MessageID:      messageID.String(),
			ConversationID: conversationID.String(),
			UserID:         caller.String(),
			Kind:           "read",
			At:             at.UTC().Format(time.RFC3339Nano),
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate read receipts: %w", err)
	}
	rows.Close()

	for _, event := range events {
		_ = s.receipts.ReceiptChanged(ctx, event)
	}
	return nil
}

// MessageMeta is metadata for rebuilding sent/delivered/read ticks. It never
// includes message content (Section 8.5).
type MessageMeta struct {
	ID           string     `json:"id"`
	SenderUserID string     `json:"sender_user_id"`
	CreatedAt    time.Time  `json:"created_at"`
	DeliveredAt  *time.Time `json:"delivered_at"`
	ReadAt       *time.Time `json:"read_at"`
}

// ConversationMeta returns the most recent message metadata in a conversation
// the caller belongs to, cursor-paginated newest first.
func (s *Service) ConversationMeta(ctx context.Context, callerID, conversationID string, page httpx.PageParams) ([]MessageMeta, *string, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, nil, ErrInvalidRequest
	}
	conversation, err := uuid.Parse(conversationID)
	if err != nil {
		return nil, nil, ErrNotFound
	}

	var member bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM conversation_members
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
		)`, conversation, caller).Scan(&member); err != nil {
		return nil, nil, fmt.Errorf("check conversation membership: %w", err)
	}
	if !member {
		return nil, nil, ErrNotFound
	}

	var cursorTime *time.Time
	var cursorID uuid.UUID
	if page.Cursor != nil {
		parsed, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			return nil, nil, ErrInvalidRequest
		}
		cursorTime = &page.Cursor.Time
		cursorID = parsed
	}

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT m.id, m.sender_user_id, m.created_at,
		       min(r.delivered_at) AS delivered_at,
		       min(r.read_at) AS read_at
		FROM messages m
		LEFT JOIN message_receipts r ON r.message_id = m.id
		WHERE m.conversation_id = $1
		  AND ($2::timestamptz IS NULL OR (m.created_at, m.id) < ($2::timestamptz, $3::uuid))
		GROUP BY m.id
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $4`, conversation, cursorTime, cursorID, page.Limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("query conversation meta: %w", err)
	}
	defer rows.Close()

	items := make([]MessageMeta, 0, page.Limit+1)
	for rows.Next() {
		var item MessageMeta
		var id, sender uuid.UUID
		if err := rows.Scan(&id, &sender, &item.CreatedAt, &item.DeliveredAt, &item.ReadAt); err != nil {
			return nil, nil, fmt.Errorf("scan conversation meta: %w", err)
		}
		item.ID = id.String()
		item.SenderUserID = sender.String()
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate conversation meta: %w", err)
	}

	var next *string
	if len(items) > page.Limit {
		items = items[:page.Limit]
		last := items[len(items)-1]
		cursor := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &cursor
	}
	return items, next, nil
}
