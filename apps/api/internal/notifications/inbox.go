package notifications

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// ErrInvalidNotificationRequest maps to 400 in the inbox handler.
var ErrInvalidNotificationRequest = errors.New("invalid notification request")

// NotificationItem is the exact wire shape of one inbox row (Section 8.8).
type NotificationItem struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	ActorID    *string    `json:"actor_id"`
	EntityType *string    `json:"entity_type"`
	EntityID   *string    `json:"entity_id"`
	CreatedAt  time.Time  `json:"created_at"`
	ReadAt     *time.Time `json:"read_at"`
}

// NotificationMeta carries the total unread count, not a page-scoped one.
type NotificationMeta struct {
	UnreadCount int `json:"unread_count"`
}

// NotificationList is the exact response shape for GET /v1/notifications.
type NotificationList struct {
	Items      []NotificationItem `json:"items"`
	NextCursor *string            `json:"next_cursor"`
	Meta       NotificationMeta   `json:"meta"`
}

// ListNotifications returns the caller's newest-first inbox page and the
// caller's total unread count.
func (s *Service) ListNotifications(ctx context.Context, callerID string, page httpx.PageParams) (*NotificationList, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidNotificationRequest
	}
	limit := page.Limit
	if limit < 1 {
		limit = httpx.DefaultLimit
	}
	if limit > httpx.MaxLimit {
		limit = httpx.MaxLimit
	}

	args := []any{caller}
	query := `
		SELECT id, type, actor_id, entity_type, entity_id, created_at, read_at
		FROM notifications WHERE user_id = $1`
	if page.Cursor != nil {
		cursorID, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			return nil, ErrInvalidNotificationRequest
		}
		query += ` AND (created_at, id) < ($2, $3)`
		args = append(args, page.Cursor.Time, cursorID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, limit+1)

	rows, err := s.DB.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	items := make([]NotificationItem, 0, limit+1)
	for rows.Next() {
		var item NotificationItem
		var id uuid.UUID
		var actorID, entityID pgtype.UUID
		var entityType pgtype.Text
		var readAt pgtype.Timestamptz
		if err := rows.Scan(&id, &item.Type, &actorID, &entityType, &entityID,
			&item.CreatedAt, &readAt); err != nil {
			return nil, fmt.Errorf("scan notification: %w", err)
		}
		item.ID = id.String()
		if actorID.Valid {
			value := uuid.UUID(actorID.Bytes).String()
			item.ActorID = &value
		}
		if entityType.Valid {
			value := entityType.String
			item.EntityType = &value
		}
		if entityID.Valid {
			value := uuid.UUID(entityID.Bytes).String()
			item.EntityID = &value
		}
		if readAt.Valid {
			value := readAt.Time
			item.ReadAt = &value
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate notifications: %w", err)
	}
	rows.Close()

	var next *string
	if len(items) > limit {
		last := items[limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &encoded
		items = items[:limit]
	}

	var unread int64
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, caller).Scan(&unread); err != nil {
		return nil, fmt.Errorf("count unread notifications: %w", err)
	}
	return &NotificationList{
		Items:      items,
		NextCursor: next,
		Meta:       NotificationMeta{UnreadCount: int(unread)},
	}, nil
}

// MarkNotificationsRead marks the caller's unread rows through upToID using
// the same (created_at, id) ordering as listing. An omitted id marks all rows.
// An id belonging to another user affects nothing.
func (s *Service) MarkNotificationsRead(ctx context.Context, callerID string, upToID *string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidNotificationRequest
	}
	if upToID == nil || *upToID == "" {
		if _, err := s.DB.Pool.Exec(ctx, `
			UPDATE notifications SET read_at = now()
			WHERE user_id = $1 AND read_at IS NULL`, caller); err != nil {
			return fmt.Errorf("mark notifications read: %w", err)
		}
		return nil
	}

	id, err := uuid.Parse(*upToID)
	if err != nil {
		return ErrInvalidNotificationRequest
	}
	var createdAt time.Time
	err = s.DB.Pool.QueryRow(ctx, `
		SELECT created_at FROM notifications WHERE id = $1 AND user_id = $2`, id, caller).Scan(&createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// A foreign or unknown id is a no-op and never touches other rows.
		return nil
	}
	if err != nil {
		return fmt.Errorf("load notification boundary: %w", err)
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE notifications SET read_at = now()
		WHERE user_id = $1 AND read_at IS NULL AND (created_at, id) <= ($2, $3)`,
		caller, createdAt, id); err != nil {
		return fmt.Errorf("mark notifications read: %w", err)
	}
	return nil
}

// List is a short alias for ListNotifications used by inbox callers.
func (s *Service) List(ctx context.Context, callerID string, page httpx.PageParams) (*NotificationList, error) {
	return s.ListNotifications(ctx, callerID, page)
}

// MarkRead is a short alias for MarkNotificationsRead used by inbox callers.
func (s *Service) MarkRead(ctx context.Context, callerID string, upToID *string) error {
	return s.MarkNotificationsRead(ctx, callerID, upToID)
}
