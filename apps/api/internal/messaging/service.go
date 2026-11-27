// Package messaging implements conversations, message envelopes, receipts,
// and their realtime side effects from Sections 8.4 and 8.5.
package messaging

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/httpx"
)

// Errors translated to public HTTP responses by the handler. Object-level
// refusals deliberately use a single not-found error so existence is not
// leaked (Section 9.3).
var (
	ErrNotFound       = errors.New("conversation not found")
	ErrSelfDirect     = errors.New("cannot direct-message yourself")
	ErrBlocked        = errors.New("conversation is unavailable due to a block")
	ErrUserNotFound   = errors.New("user not found")
	ErrInactive       = errors.New("user is not active")
	ErrInvalidRequest = errors.New("invalid conversation request")
)

// Member is one participant in a conversation view.
type Member struct {
	UserID      string  `json:"user_id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
	Role        string  `json:"role,omitempty"`
}

// Conversation is the API view of a conversation.
type Conversation struct {
	ID            string       `json:"id"`
	Type          string       `json:"type"`
	Name          *string      `json:"name"`
	Role          string       `json:"role,omitempty"`
	Members       []Member     `json:"members"`
	Events        []GroupEvent `json:"events,omitempty"`
	LastMessageAt time.Time    `json:"last_message_at"`
	UnreadCount   int          `json:"unread_count"`
}

// conversationRow is the intermediate query result before member hydration.
type conversationRow struct {
	id       uuid.UUID
	convType string
	name     *string
	lastAt   time.Time
	unread   int
}

// Service owns conversation, message, and receipt operations.
type Service struct {
	DB        *db.DB
	envelopes EnvelopeHook
	receipts  ReceiptHook
	pushes    PushHook
}

// NewService constructs a messaging service. An optional envelope hook may be
// supplied for immediate realtime delivery; outbox rows are always written.
// A receipt hook can be installed with SetReceiptHook.
func NewService(database *db.DB, envelopes ...EnvelopeHook) *Service {
	hook := EnvelopeHook(NoopEnvelopeHook{})
	if len(envelopes) > 0 && envelopes[0] != nil {
		hook = envelopes[0]
	}
	return &Service{DB: database, envelopes: hook, receipts: NoopReceiptHook{}, pushes: NoopPushHook{}}
}

// SetReceiptHook installs the hook notified when a receipt changes.
func (s *Service) SetReceiptHook(hook ReceiptHook) {
	if hook == nil {
		hook = NoopReceiptHook{}
	}
	s.receipts = hook
}

// CreateDirect returns the existing direct conversation between the two users
// or creates it. Direct conversations are idempotent by their canonical
// direct_key (Section 8.4).
func (s *Service) CreateDirect(ctx context.Context, callerID, targetID string) (*Conversation, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	target, err := uuid.Parse(targetID)
	if err != nil {
		return nil, ErrUserNotFound
	}
	if caller == target {
		return nil, ErrSelfDirect
	}

	var targetStatus string
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT status FROM users WHERE id = $1`, target).Scan(&targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("load target user: %w", err)
	}
	if targetStatus != "active" {
		return nil, ErrInactive
	}

	var blocked bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM blocks
			WHERE (blocker_id = $1 AND blocked_id = $2)
			   OR (blocker_id = $2 AND blocked_id = $1)
		)`, caller, target).Scan(&blocked); err != nil {
		return nil, fmt.Errorf("check block relationship: %w", err)
	}
	if blocked {
		return nil, ErrBlocked
	}

	key := directKey(caller, target)
	var conversationID uuid.UUID
	var createdAt time.Time
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO conversations (type, direct_key, created_by)
			VALUES ('direct', $1, $2)
			ON CONFLICT (direct_key) DO UPDATE SET direct_key = EXCLUDED.direct_key
			RETURNING id, created_at`, key, caller).Scan(&conversationID, &createdAt); err != nil {
			return fmt.Errorf("upsert direct conversation: %w", err)
		}
		for _, member := range []uuid.UUID{caller, target} {
			if _, err := tx.Exec(ctx, `
				INSERT INTO conversation_members (conversation_id, user_id, role)
				VALUES ($1, $2, 'member')
				ON CONFLICT (conversation_id, user_id) DO NOTHING`, conversationID, member); err != nil {
				return fmt.Errorf("insert conversation member: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.conversationByID(ctx, caller, conversationID)
}

// List returns the caller's active conversations ordered by last activity.
func (s *Service) List(ctx context.Context, callerID string, page httpx.PageParams) ([]Conversation, *string, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, nil, ErrInvalidRequest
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
		WITH list AS (
			SELECT c.id, c.type, c.name,
			       COALESCE(
			           (SELECT max(m.created_at) FROM messages m WHERE m.conversation_id = c.id),
			           c.created_at
			       ) AS last_at
			FROM conversations c
			JOIN conversation_members cm
			  ON cm.conversation_id = c.id AND cm.user_id = $1 AND cm.left_at IS NULL
		)
		SELECT id, type, name, last_at,
		       (SELECT count(*)
		          FROM messages m
		          LEFT JOIN message_receipts mr
		            ON mr.message_id = m.id AND mr.recipient_user_id = $1
		         WHERE m.conversation_id = list.id
		           AND m.sender_user_id <> $1
		           AND (mr.delivered_at IS NULL OR mr.read_at IS NULL)) AS unread_count
		FROM list
		WHERE ($2::timestamptz IS NULL
		       OR last_at < $2
		       OR (last_at = $2 AND id < $3::uuid))
		ORDER BY last_at DESC, id DESC
		LIMIT $4`, caller, cursorTime, cursorID, page.Limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("list conversations: %w", err)
	}

	rowsData := make([]conversationRow, 0, page.Limit+1)
	for rows.Next() {
		var item conversationRow
		if err := rows.Scan(&item.id, &item.convType, &item.name, &item.lastAt, &item.unread); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("scan conversation: %w", err)
		}
		rowsData = append(rowsData, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, fmt.Errorf("iterate conversations: %w", err)
	}
	rows.Close()

	var nextCursor *string
	if len(rowsData) > page.Limit {
		last := rowsData[page.Limit-1]
		encoded := httpx.EncodeCursor(last.lastAt, last.id.String())
		nextCursor = &encoded
		rowsData = rowsData[:page.Limit]
	}

	items, err := s.hydrate(ctx, caller, rowsData)
	if err != nil {
		return nil, nil, err
	}
	return items, nextCursor, nil
}

// Get returns one conversation the caller is an active member of.
func (s *Service) Get(ctx context.Context, callerID, conversationID string) (*Conversation, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	id, err := uuid.Parse(conversationID)
	if err != nil {
		return nil, ErrNotFound
	}
	return s.conversationByID(ctx, caller, id)
}

func (s *Service) conversationByID(ctx context.Context, caller, id uuid.UUID) (*Conversation, error) {
	var member bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM conversation_members
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
		)`, id, caller).Scan(&member); err != nil {
		return nil, fmt.Errorf("check conversation membership: %w", err)
	}
	if !member {
		return nil, ErrNotFound
	}

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT c.id, c.type, c.name,
		       COALESCE(
		           (SELECT max(m.created_at) FROM messages m WHERE m.conversation_id = c.id),
		           c.created_at
		       ) AS last_at,
		       (SELECT count(*)
		          FROM messages m
		          LEFT JOIN message_receipts mr
		            ON mr.message_id = m.id AND mr.recipient_user_id = $2
		         WHERE m.conversation_id = c.id
		           AND m.sender_user_id <> $2
		           AND (mr.delivered_at IS NULL OR mr.read_at IS NULL)) AS unread_count
		FROM conversations c WHERE c.id = $1`, id, caller)
	if err != nil {
		return nil, fmt.Errorf("load conversation: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		rows.Close()
		return nil, ErrNotFound
	}
	var item conversationRow
	if err := rows.Scan(&item.id, &item.convType, &item.name, &item.lastAt, &item.unread); err != nil {
		return nil, fmt.Errorf("scan conversation: %w", err)
	}
	rows.Close()

	items, err := s.hydrate(ctx, caller, []conversationRow{item})
	if err != nil {
		return nil, err
	}
	if item.convType == "group" {
		events, err := s.groupEvents(ctx, id)
		if err != nil {
			return nil, err
		}
		items[0].Events = events
	}
	return &items[0], nil
}

// hydrate loads member summaries and the caller's role for a batch of
// conversation rows.
func (s *Service) hydrate(ctx context.Context, caller uuid.UUID, rows []conversationRow) ([]Conversation, error) {
	items := make([]Conversation, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	for _, item := range rows {
		ids = append(ids, item.id)
		items = append(items, Conversation{
			ID:            item.id.String(),
			Type:          item.convType,
			Name:          item.name,
			LastMessageAt: item.lastAt,
			UnreadCount:   item.unread,
			Members:       make([]Member, 0),
		})
	}
	if len(ids) == 0 {
		return items, nil
	}

	memberRows, err := s.DB.Pool.Query(ctx, `
		SELECT cm.conversation_id, cm.user_id, u.username, up.display_name, up.avatar_key,
		       cm.role, CASE WHEN cm.user_id = $2 THEN cm.role ELSE '' END
		FROM conversation_members cm
		JOIN users u ON u.id = cm.user_id
		LEFT JOIN user_profiles up ON up.user_id = cm.user_id
		WHERE cm.conversation_id = ANY($1::uuid[]) AND cm.left_at IS NULL
		ORDER BY cm.joined_at, cm.user_id`, ids, caller)
	if err != nil {
		return nil, fmt.Errorf("list conversation members: %w", err)
	}
	defer memberRows.Close()

	byID := make(map[string]*Conversation, len(items))
	for i := range items {
		byID[items[i].ID] = &items[i]
	}
	for memberRows.Next() {
		var conversationID, userID uuid.UUID
		var username, displayName, memberRole, callerRole string
		var avatarKey *string
		if err := memberRows.Scan(&conversationID, &userID, &username, &displayName,
			&avatarKey, &memberRole, &callerRole); err != nil {
			return nil, fmt.Errorf("scan conversation member: %w", err)
		}
		if conv := byID[conversationID.String()]; conv != nil {
			if callerRole != "" {
				conv.Role = callerRole
			}
			conv.Members = append(conv.Members, Member{
				UserID: userID.String(), Username: username,
				DisplayName: displayName, AvatarURL: avatarKey, Role: memberRole,
			})
		}
	}
	if err := memberRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate conversation members: %w", err)
	}
	return items, nil
}

func directKey(a, b uuid.UUID) string {
	if strings.Compare(a.String(), b.String()) < 0 {
		return a.String() + ":" + b.String()
	}
	return b.String() + ":" + a.String()
}
