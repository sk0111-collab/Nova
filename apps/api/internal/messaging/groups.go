package messaging

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/notifications"
)

// Group limits from NOVA_BUILD_SPEC.md Section 8.4 and decision D10.
const (
	MaxGroupMembers    = 256
	MaxGroupNameLength = 100
	// A freshly created maximum-size group emits one created event plus 255
	// member_added events, so the history window must cover all of them.
	GroupEventLimit = MaxGroupMembers
)

// ErrForbidden is returned to an active member who lacks the role required by
// an operation. Existence is still hidden from non-members via ErrNotFound.
var ErrForbidden = errors.New("conversation role does not permit this operation")

// GroupEvent is a system event rendered by clients alongside messages. Event
// payloads contain user ids and display names only, never message content.
type GroupEvent struct {
	ID                string    `json:"id"`
	Type              string    `json:"type"`
	ActorUserID       string    `json:"actor_user_id"`
	ActorUsername     string    `json:"actor_username"`
	ActorDisplayName  string    `json:"actor_display_name"`
	TargetUserID      *string   `json:"target_user_id,omitempty"`
	TargetUsername    *string   `json:"target_username,omitempty"`
	TargetDisplayName *string   `json:"target_display_name,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// queryer is implemented by both pgxpool.Pool and pgx.Tx.
type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// CreateGroup creates a group with the caller as owner and 1–255 initial
// members, for a maximum active membership of 256 (Section 8.4).
func (s *Service) CreateGroup(ctx context.Context, callerID, name string, rawMemberIDs []string) (*Conversation, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > MaxGroupNameLength {
		return nil, ErrInvalidRequest
	}
	members, err := normalizeGroupMemberIDs(caller, rawMemberIDs)
	if err != nil {
		return nil, err
	}
	if len(members) < 1 || len(members) > MaxGroupMembers-1 {
		return nil, ErrInvalidRequest
	}

	var conversationID uuid.UUID
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := validateGroupUsers(ctx, tx, caller, members); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO conversations (type, name, created_by)
			VALUES ('group', $1, $2)
			RETURNING id`, name, caller).Scan(&conversationID); err != nil {
			return fmt.Errorf("insert group: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO conversation_members (conversation_id, user_id, role)
			VALUES ($1, $2, 'owner')`, conversationID, caller); err != nil {
			return fmt.Errorf("insert group owner: %w", err)
		}
		for _, member := range members {
			if _, err := tx.Exec(ctx, `
				INSERT INTO conversation_members (conversation_id, user_id, role)
				VALUES ($1, $2, 'member')`, conversationID, member); err != nil {
				return fmt.Errorf("insert group member: %w", err)
			}
		}
		if err := insertGroupEvent(ctx, tx, conversationID, caller, "created", nil); err != nil {
			return err
		}
		for _, member := range members {
			if err := insertGroupEvent(ctx, tx, conversationID, caller, "member_added", &member); err != nil {
				return err
			}
			if err := insertGroupAddedNotification(ctx, tx, conversationID, caller, member); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.conversationByID(ctx, caller, conversationID)
}

// AddMembers adds active users to a group. Existing active memberships are
// left untouched; removed members may rejoin.
func (s *Service) AddMembers(ctx context.Context, callerID, conversationID string, rawUserIDs []string) (*Conversation, error) {
	caller, id, err := parseGroupCallerConversation(callerID, conversationID)
	if err != nil {
		return nil, err
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		role, err := requireGroupRole(ctx, tx, id, caller)
		if err != nil {
			return err
		}
		if role != "owner" && role != "admin" {
			return ErrForbidden
		}
		// Validate the payload only after membership/role checks so a
		// non-member always receives 404 rather than a validation hint.
		users, err := normalizeGroupMemberIDs(caller, rawUserIDs)
		if err != nil {
			return err
		}
		if len(users) < 1 {
			return ErrInvalidRequest
		}
		if err := validateGroupUsers(ctx, tx, caller, users); err != nil {
			return err
		}

		activeRows, err := tx.Query(ctx, `
			SELECT user_id FROM conversation_members
			WHERE conversation_id = $1 AND left_at IS NULL AND user_id = ANY($2::uuid[])`, id, users)
		if err != nil {
			return fmt.Errorf("load existing members: %w", err)
		}
		activeExisting := make(map[uuid.UUID]bool, len(users))
		for activeRows.Next() {
			var userID uuid.UUID
			if err := activeRows.Scan(&userID); err != nil {
				activeRows.Close()
				return fmt.Errorf("scan existing member: %w", err)
			}
			activeExisting[userID] = true
		}
		if err := activeRows.Err(); err != nil {
			activeRows.Close()
			return fmt.Errorf("iterate existing members: %w", err)
		}
		activeRows.Close()

		var totalActive int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM conversation_members
			WHERE conversation_id = $1 AND left_at IS NULL`, id).Scan(&totalActive); err != nil {
			return fmt.Errorf("count group members: %w", err)
		}
		if totalActive+len(users)-len(activeExisting) > MaxGroupMembers {
			return ErrInvalidRequest
		}

		for _, user := range users {
			if activeExisting[user] {
				continue
			}
			tag, err := tx.Exec(ctx, `
				INSERT INTO conversation_members (conversation_id, user_id, role)
				VALUES ($1, $2, 'member')
				ON CONFLICT (conversation_id, user_id) DO UPDATE
				   SET role = 'member', joined_at = now(), left_at = NULL
				 WHERE conversation_members.left_at IS NOT NULL`, id, user)
			if err != nil {
				return fmt.Errorf("add group member: %w", err)
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			if err := insertGroupEvent(ctx, tx, id, caller, "member_added", &user); err != nil {
				return err
			}
			if err := insertGroupAddedNotification(ctx, tx, id, caller, user); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.conversationByID(ctx, caller, id)
}

// RemoveMember removes another member (owner/admin) or lets the caller leave.
// The last active owner cannot be removed or leave.
func (s *Service) RemoveMember(ctx context.Context, callerID, conversationID, userID string) error {
	caller, id, err := parseGroupCallerConversation(callerID, conversationID)
	if err != nil {
		return err
	}
	target, err := uuid.Parse(userID)
	if err != nil {
		return ErrNotFound
	}

	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		callerRole, err := requireGroupRole(ctx, tx, id, caller)
		if err != nil {
			return err
		}
		targetRole, err := requireGroupRole(ctx, tx, id, target)
		if err != nil {
			return err
		}

		eventType := "member_removed"
		if target == caller {
			eventType = "member_left"
		} else {
			if callerRole == "member" {
				return ErrForbidden
			}
			if callerRole == "admin" && targetRole != "member" {
				return ErrForbidden
			}
		}
		if targetRole == "owner" {
			var owners int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM conversation_members
				WHERE conversation_id = $1 AND left_at IS NULL AND role = 'owner'`, id).
				Scan(&owners); err != nil {
				return fmt.Errorf("count group owners: %w", err)
			}
			if owners <= 1 {
				return ErrInvalidRequest
			}
		}

		tag, err := tx.Exec(ctx, `
			UPDATE conversation_members SET left_at = now()
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL`, id, target)
		if err != nil {
			return fmt.Errorf("remove group member: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return ErrNotFound
		}
		if err := insertGroupEvent(ctx, tx, id, caller, eventType, &target); err != nil {
			return err
		}
		return nil
	})
	return err
}

// RenameGroup changes a group name. Owners and admins may rename.
func (s *Service) RenameGroup(ctx context.Context, callerID, conversationID, name string) (*Conversation, error) {
	caller, id, err := parseGroupCallerConversation(callerID, conversationID)
	if err != nil {
		return nil, err
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		role, err := requireGroupRole(ctx, tx, id, caller)
		if err != nil {
			return err
		}
		if role != "owner" && role != "admin" {
			return ErrForbidden
		}
		name = strings.TrimSpace(name)
		if name == "" || len([]rune(name)) > MaxGroupNameLength {
			return ErrInvalidRequest
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversations SET name = $1 WHERE id = $2`, name, id); err != nil {
			return fmt.Errorf("rename group: %w", err)
		}
		return insertGroupEvent(ctx, tx, id, caller, "renamed", nil)
	})
	if err != nil {
		return nil, err
	}
	return s.conversationByID(ctx, caller, id)
}

// SetMemberRole changes a group member's role. Only owners may do this.
func (s *Service) SetMemberRole(ctx context.Context, callerID, conversationID, userID, role string) (*Conversation, error) {
	caller, id, err := parseGroupCallerConversation(callerID, conversationID)
	if err != nil {
		return nil, err
	}
	target, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		callerRole, err := requireGroupRole(ctx, tx, id, caller)
		if err != nil {
			return err
		}
		if callerRole != "owner" {
			return ErrForbidden
		}
		if role != "owner" && role != "admin" && role != "member" {
			return ErrInvalidRequest
		}
		targetRole, err := requireGroupRole(ctx, tx, id, target)
		if err != nil {
			return err
		}
		if targetRole == "owner" && role != "owner" {
			var owners int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM conversation_members
				WHERE conversation_id = $1 AND left_at IS NULL AND role = 'owner'`, id).
				Scan(&owners); err != nil {
				return fmt.Errorf("count group owners: %w", err)
			}
			if owners <= 1 {
				return ErrInvalidRequest
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversation_members SET role = $1
			WHERE conversation_id = $2 AND user_id = $3 AND left_at IS NULL`, role, id, target); err != nil {
			return fmt.Errorf("set group role: %w", err)
		}
		return insertGroupEvent(ctx, tx, id, caller, "role_changed", &target)
	})
	if err != nil {
		return nil, err
	}
	return s.conversationByID(ctx, caller, id)
}

func parseGroupCallerConversation(callerID, conversationID string) (uuid.UUID, uuid.UUID, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrInvalidRequest
	}
	id, err := uuid.Parse(conversationID)
	if err != nil {
		return uuid.Nil, uuid.Nil, ErrNotFound
	}
	return caller, id, nil
}

func normalizeGroupMemberIDs(caller uuid.UUID, raw []string) ([]uuid.UUID, error) {
	seen := make(map[uuid.UUID]bool, len(raw))
	ids := make([]uuid.UUID, 0, len(raw))
	for _, value := range raw {
		parsed, err := uuid.Parse(value)
		if err != nil || parsed == caller || seen[parsed] {
			return nil, ErrInvalidRequest
		}
		seen[parsed] = true
		ids = append(ids, parsed)
	}
	return ids, nil
}

func validateGroupUsers(ctx context.Context, q queryer, caller uuid.UUID, ids []uuid.UUID) error {
	rows, err := q.Query(ctx, `SELECT id, status FROM users WHERE id = ANY($1::uuid[])`, ids)
	if err != nil {
		return fmt.Errorf("load group users: %w", err)
	}
	defer rows.Close()
	seen := make(map[uuid.UUID]bool, len(ids))
	for rows.Next() {
		var id uuid.UUID
		var status string
		if err := rows.Scan(&id, &status); err != nil {
			rows.Close()
			return fmt.Errorf("scan group user: %w", err)
		}
		if status != "active" {
			rows.Close()
			return ErrUserNotFound
		}
		seen[id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate group users: %w", err)
	}
	rows.Close()
	if len(seen) != len(ids) {
		return ErrUserNotFound
	}

	var blocked bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM blocks
			WHERE (blocker_id = $1 AND blocked_id = ANY($2::uuid[]))
			   OR (blocked_id = $1 AND blocker_id = ANY($2::uuid[]))
		)`, caller, ids).Scan(&blocked); err != nil {
		return fmt.Errorf("check group block relationships: %w", err)
	}
	if blocked {
		return ErrBlocked
	}
	return nil
}

func requireGroupRole(ctx context.Context, q queryer, conversationID, userID uuid.UUID) (string, error) {
	var convType string
	if err := q.QueryRow(ctx,
		`SELECT type FROM conversations WHERE id = $1`, conversationID).Scan(&convType); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("load conversation: %w", err)
	}
	if convType != "group" {
		return "", ErrNotFound
	}
	var role string
	if err := q.QueryRow(ctx, `
		SELECT role FROM conversation_members
		WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL`, conversationID, userID).
		Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("load group role: %w", err)
	}
	return role, nil
}

func insertGroupEvent(ctx context.Context, tx pgx.Tx, conversationID, actor uuid.UUID, eventType string, target *uuid.UUID) error {
	var targetArg any
	if target != nil {
		targetArg = *target
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO group_events (conversation_id, actor_user_id, type, target_user_id)
		VALUES ($1, $2, $3, $4)`, conversationID, actor, eventType, targetArg); err != nil {
		return fmt.Errorf("insert group event: %w", err)
	}
	return nil
}

func insertGroupAddedNotification(ctx context.Context, tx pgx.Tx, conversationID, actor, target uuid.UUID) error {
	targetID := target
	if _, err := notifications.InsertCreated(ctx, tx, notifications.InsertParams{
		UserID: targetID, Type: "group_added", ActorID: &actor,
		EntityType: "conversation", EntityID: &conversationID,
	}); err != nil {
		return fmt.Errorf("insert group notification: %w", err)
	}
	return nil
}

func (s *Service) groupEvents(ctx context.Context, conversationID uuid.UUID) ([]GroupEvent, error) {
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT ge.id, ge.type, ge.actor_user_id, u.username,
		       COALESCE(up.display_name, u.username),
		       ge.target_user_id, tu.username,
		       COALESCE(tup.display_name, tu.username), ge.created_at
		FROM group_events ge
		JOIN users u ON u.id = ge.actor_user_id
		LEFT JOIN user_profiles up ON up.user_id = ge.actor_user_id
		LEFT JOIN users tu ON tu.id = ge.target_user_id
		LEFT JOIN user_profiles tup ON tup.user_id = ge.target_user_id
		WHERE ge.conversation_id = $1
		ORDER BY ge.created_at DESC, ge.id DESC
		LIMIT $2`, conversationID, GroupEventLimit)
	if err != nil {
		return nil, fmt.Errorf("list group events: %w", err)
	}
	defer rows.Close()

	events := make([]GroupEvent, 0)
	for rows.Next() {
		var event GroupEvent
		var eventID, actorID uuid.UUID
		var targetID *uuid.UUID
		var targetUsername, targetDisplayName *string
		if err := rows.Scan(&eventID, &event.Type, &actorID, &event.ActorUsername,
			&event.ActorDisplayName, &targetID, &targetUsername, &targetDisplayName,
			&event.CreatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan group event: %w", err)
		}
		event.ID = eventID.String()
		event.ActorUserID = actorID.String()
		if targetID != nil {
			value := targetID.String()
			event.TargetUserID = &value
		}
		event.TargetUsername = targetUsername
		event.TargetDisplayName = targetDisplayName
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate group events: %w", err)
	}
	return events, nil
}
