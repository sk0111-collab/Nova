package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/realtime"
)

// AdminUserItem is the exact public shape of one user search result. It never
// includes message data or keys.
type AdminUserItem struct {
	ID         string    `json:"id"`
	Username   string    `json:"username"`
	Email      string    `json:"email"`
	Status     string    `json:"status"`
	Visibility string    `json:"visibility"`
	CreatedAt  time.Time `json:"created_at"`
}

type adminSessionView struct {
	ID         string    `json:"id"`
	Client     string    `json:"client"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	LastUsedAt time.Time `json:"last_used_at"`
}

type reportHistoryItem struct {
	ID        string    `json:"id"`
	Reason    string    `json:"reason"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

// AdminUserDetail is GET /admin/users/{id}. It contains profile metadata,
// active sessions, a device count and report history only.
type AdminUserDetail struct {
	AdminUserItem
	DisplayName string              `json:"display_name"`
	Bio         string              `json:"bio"`
	Sessions    []adminSessionView  `json:"sessions"`
	DeviceCount int                 `json:"device_count"`
	Reports     []reportHistoryItem `json:"reports"`
}

// DashboardCounts is GET /admin/dashboard (human-approved extension of 12.4).
type DashboardCounts struct {
	OpenReports    int `json:"open_reports"`
	SuspendedUsers int `json:"suspended_users"`
	ActiveSessions int `json:"active_sessions"`
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	query := r.URL.Query()
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && status != "active" && status != "suspended" && status != "deleted" {
		httpx.WriteError(w, httpx.ValidationError("Invalid status filter", nil))
		return
	}
	var search any
	if term := strings.TrimSpace(query.Get("q")); term != "" {
		search = "%" + term + "%"
	}
	var statusFilter any
	if status != "" {
		statusFilter = status
	}
	var cursorTime, cursorID any
	if page.Cursor != nil {
		parsed, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			httpx.WriteError(w, httpx.ValidationError("cursor is invalid", nil))
			return
		}
		cursorTime, cursorID = page.Cursor.Time, parsed
	}

	// Every value is a parameter; the statement itself is fixed.
	rows, err := h.service.DB.Pool.Query(r.Context(), `
		SELECT u.id, u.username, u.email, u.status, u.visibility, u.created_at
		FROM users u
		WHERE ($1::text IS NULL OR u.username ILIKE $1 OR u.email ILIKE $1)
		  AND ($2::text IS NULL OR u.status = $2)
		  AND ($3::timestamptz IS NULL OR $4::uuid IS NULL OR (u.created_at, u.id) < ($3::timestamptz, $4::uuid))
		ORDER BY u.created_at DESC, u.id DESC
		LIMIT $5`, search, statusFilter, cursorTime, cursorID, page.Limit+1)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("list users: %w", err))
		return
	}
	defer rows.Close()

	items := make([]AdminUserItem, 0, page.Limit+1)
	for rows.Next() {
		var item AdminUserItem
		if err := rows.Scan(&item.ID, &item.Username, &item.Email, &item.Status,
			&item.Visibility, &item.CreatedAt); err != nil {
			httpx.WriteError(w, fmt.Errorf("scan user: %w", err))
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, fmt.Errorf("iterate users: %w", err))
		return
	}
	writeUserPage(w, items, page.Limit)
}

func writeUserPage(w http.ResponseWriter, items []AdminUserItem, limit int) {
	var next *string
	if len(items) > limit {
		last := items[limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &encoded
		items = items[:limit]
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page{Items: items, NextCursor: next})
}

func (h *Handler) getUser(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	ctx := r.Context()
	var detail AdminUserDetail
	err = h.service.DB.Pool.QueryRow(ctx, `
		SELECT u.id, u.username, u.email, u.status, u.visibility, u.created_at,
		       COALESCE(p.display_name, ''), COALESCE(p.bio, '')
		FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`, id).
		Scan(&detail.ID, &detail.Username, &detail.Email, &detail.Status, &detail.Visibility,
			&detail.CreatedAt, &detail.DisplayName, &detail.Bio)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("load user: %w", err))
		return
	}
	WithAuditTarget(ctx, "user", id.String())

	detail.Sessions = make([]adminSessionView, 0)
	rows, err := h.service.DB.Pool.Query(ctx, `
		SELECT id, client, created_at, expires_at, last_used_at
		FROM sessions WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC, id DESC LIMIT $2`, id, httpx.MaxLimit)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("list user sessions: %w", err))
		return
	}
	for rows.Next() {
		var session adminSessionView
		var lastUsed pgtype.Timestamptz
		if err := rows.Scan(&session.ID, &session.Client, &session.CreatedAt,
			&session.ExpiresAt, &lastUsed); err != nil {
			rows.Close()
			httpx.WriteError(w, fmt.Errorf("scan session: %w", err))
			return
		}
		if lastUsed.Valid {
			session.LastUsedAt = lastUsed.Time
		}
		detail.Sessions = append(detail.Sessions, session)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		httpx.WriteError(w, fmt.Errorf("iterate sessions: %w", err))
		return
	}
	rows.Close()

	if err := h.service.DB.Pool.QueryRow(ctx, `
		SELECT count(*) FROM devices WHERE user_id = $1 AND status = 'active'`, id).
		Scan(&detail.DeviceCount); err != nil {
		httpx.WriteError(w, fmt.Errorf("count devices: %w", err))
		return
	}
	detail.Reports = make([]reportHistoryItem, 0)
	reportRows, err := h.service.DB.Pool.Query(ctx, `
		SELECT id, reason, status, created_at FROM reports
		WHERE target_type = 'user' AND target_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2`, id, httpx.MaxLimit)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("list report history: %w", err))
		return
	}
	defer reportRows.Close()
	for reportRows.Next() {
		var item reportHistoryItem
		if err := reportRows.Scan(&item.ID, &item.Reason, &item.Status, &item.CreatedAt); err != nil {
			httpx.WriteError(w, fmt.Errorf("scan report history: %w", err))
			return
		}
		detail.Reports = append(detail.Reports, item)
	}
	if err := reportRows.Err(); err != nil {
		httpx.WriteError(w, fmt.Errorf("iterate report history: %w", err))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, detail)
}

func (h *Handler) suspendUser(w http.ResponseWriter, r *http.Request) {
	h.setUserStatus(w, r, "suspended")
}

func (h *Handler) reinstateUser(w http.ResponseWriter, r *http.Request) {
	h.setUserStatus(w, r, "active")
}

func (h *Handler) setUserStatus(w http.ResponseWriter, r *http.Request, status string) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	var req struct {
		Reason string `json:"reason" validate:"required,max=1000"`
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
		return
	}
	tag, err := h.service.DB.Pool.Exec(r.Context(), `
		UPDATE users SET status = $1, updated_at = now() WHERE id = $2`, status, id)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("update user status: %w", err))
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	if status == "suspended" {
		if err := h.service.revokeUserAccess(r.Context(), id.String()); err != nil {
			httpx.WriteError(w, err)
			return
		}
	}
	WithAuditTarget(r.Context(), "user", id.String())
	SetAuditReason(r.Context(), req.Reason)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": status})
}

func (h *Handler) revokeSessions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	var exists bool
	if err := h.service.DB.Pool.QueryRow(r.Context(), `
		SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, id).Scan(&exists); err != nil {
		httpx.WriteError(w, fmt.Errorf("check user: %w", err))
		return
	}
	if !exists {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	if err := h.service.revokeUserAccess(r.Context(), id.String()); err != nil {
		httpx.WriteError(w, err)
		return
	}
	WithAuditTarget(r.Context(), "user", id.String())
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

// revokeUserAccess tears down sockets first, then revokes devices, pending
// envelopes and sessions so no stale token or socket survives.
func (s *Service) revokeUserAccess(ctx context.Context, userID string) error {
	if s.RedisClient != nil {
		frame, err := json.Marshal(map[string]string{"type": "device_revoked"})
		if err == nil {
			_ = realtime.PublishFrameToDevices(ctx, s.DB, s.RedisClient, userID, "", frame)
		}
	}
	_, err := s.DB.Pool.Exec(ctx, `
		DELETE FROM message_envelopes WHERE recipient_device_id IN
		(SELECT id FROM devices WHERE user_id = $1::uuid)`, userID)
	if err != nil {
		return fmt.Errorf("delete pending envelopes: %w", err)
	}
	_, err = s.DB.Pool.Exec(ctx, `
		UPDATE devices SET status = 'revoked', revoked_at = now()
		WHERE user_id = $1::uuid AND status = 'active'`, userID)
	if err != nil {
		return fmt.Errorf("revoke devices: %w", err)
	}
	if s.Identity != nil {
		if err := s.Identity.RevokeAllUserSessions(ctx, userID); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}
		return nil
	}
	_, err = s.DB.Pool.Exec(ctx, `
		UPDATE sessions SET revoked_at = now()
		WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID)
	if err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return nil
}

func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	var counts DashboardCounts
	err := h.service.DB.Pool.QueryRow(r.Context(), `
		SELECT
		  (SELECT count(*) FROM reports WHERE status = 'open'),
		  (SELECT count(*) FROM users WHERE status = 'suspended'),
		  (SELECT count(*) FROM sessions WHERE revoked_at IS NULL AND expires_at > now())`).
		Scan(&counts.OpenReports, &counts.SuspendedUsers, &counts.ActiveSessions)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("load dashboard counts: %w", err))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, counts)
}
