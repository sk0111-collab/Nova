package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// ReportItem is the exact wire shape of one row in the moderation queue.
type ReportItem struct {
	ID         string    `json:"id"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Reason     string    `json:"reason"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// ReportTargetContent holds only public/social fields. Private messages never
// appear here: their reports expose only the reporter-submitted excerpt.
type ReportTargetContent struct {
	Username    *string    `json:"username,omitempty"`
	DisplayName *string    `json:"display_name,omitempty"`
	Bio         *string    `json:"bio,omitempty"`
	Visibility  *string    `json:"visibility,omitempty"`
	Body        *string    `json:"body,omitempty"`
	PostID      *string    `json:"post_id,omitempty"`
	AuthorID    *string    `json:"author_id,omitempty"`
	StorageKey  *string    `json:"storage_key,omitempty"`
	Audience    *string    `json:"audience,omitempty"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
}

// ReportDetail is GET /admin/reports/{id}.
type ReportDetail struct {
	ID         string               `json:"id"`
	TargetType string               `json:"target_type"`
	TargetID   string               `json:"target_id"`
	ReporterID string               `json:"reporter_id"`
	Reason     string               `json:"reason"`
	Details    *string              `json:"details"`
	Status     string               `json:"status"`
	CreatedAt  time.Time            `json:"created_at"`
	ResolvedAt *time.Time           `json:"resolved_at"`
	Target     *ReportTargetContent `json:"target"`
	Evidence   json.RawMessage      `json:"evidence,omitempty"`
}

type submittedEvidence struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	SenderUserID   uuid.UUID `json:"sender_user_id"`
	Excerpt        string    `json:"excerpt"`
}

func (h *Handler) listReports(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "actioned" && status != "dismissed" {
		httpx.WriteError(w, httpx.ValidationError("Invalid status filter", nil))
		return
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

	rows, err := h.service.DB.Pool.Query(r.Context(), `
		SELECT id, target_type, target_id, reason, status, created_at
		FROM reports
		WHERE ($1::text IS NULL OR status = $1)
		  AND ($2::timestamptz IS NULL OR $3::uuid IS NULL OR (created_at, id) < ($2::timestamptz, $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4`, statusFilter, cursorTime, cursorID, page.Limit+1)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("list reports: %w", err))
		return
	}
	defer rows.Close()

	items := make([]ReportItem, 0, page.Limit+1)
	for rows.Next() {
		var item ReportItem
		if err := rows.Scan(&item.ID, &item.TargetType, &item.TargetID, &item.Reason,
			&item.Status, &item.CreatedAt); err != nil {
			httpx.WriteError(w, fmt.Errorf("scan report: %w", err))
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		httpx.WriteError(w, fmt.Errorf("iterate reports: %w", err))
		return
	}
	var next *string
	if len(items) > page.Limit {
		last := items[page.Limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &encoded
		items = items[:page.Limit]
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page{Items: items, NextCursor: next})
}

func (h *Handler) getReport(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("Report not found"))
		return
	}
	ctx := r.Context()
	var detail ReportDetail
	var details *string
	var rawEvidence []byte
	err = h.service.DB.Pool.QueryRow(ctx, `
		SELECT id, target_type, target_id, reporter_id, reason, details,
		       status, created_at, resolved_at, evidence
		FROM reports WHERE id = $1`, id).
		Scan(&detail.ID, &detail.TargetType, &detail.TargetID, &detail.ReporterID,
			&detail.Reason, &details, &detail.Status, &detail.CreatedAt,
			&detail.ResolvedAt, &rawEvidence)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, httpx.NotFoundError("Report not found"))
		return
	}
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("load report: %w", err))
		return
	}
	detail.Details = details
	WithAuditTarget(ctx, "report", id.String())

	if len(rawEvidence) != 0 {
		var evidence submittedEvidence
		if err := json.Unmarshal(rawEvidence, &evidence); err != nil {
			httpx.WriteError(w, fmt.Errorf("decode submitted evidence: %w", err))
			return
		}
		encoded, err := json.Marshal(evidence)
		if err != nil {
			httpx.WriteError(w, fmt.Errorf("encode submitted evidence: %w", err))
			return
		}
		detail.Evidence = encoded
	}
	if detail.TargetType != "message" {
		detail.Target, err = h.reportTarget(ctx, detail.TargetType, idFromString(detail.TargetID))
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
	}
	httpx.WriteJSON(w, http.StatusOK, detail)
}

func idFromString(raw string) uuid.UUID {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil
	}
	return id
}

// reportTarget returns only public/social fields for the reported object.
func (h *Handler) reportTarget(ctx context.Context, targetType string, id uuid.UUID) (*ReportTargetContent, error) {
	switch targetType {
	case "user":
		var target ReportTargetContent
		var username, displayName, bio, visibility string
		err := h.service.DB.Pool.QueryRow(ctx, `
			SELECT u.username, COALESCE(p.display_name, ''), COALESCE(p.bio, ''), u.visibility
			FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id WHERE u.id = $1`, id).
			Scan(&username, &displayName, &bio, &visibility)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load reported user: %w", err)
		}
		target.Username = &username
		target.DisplayName = &displayName
		target.Bio = &bio
		target.Visibility = &visibility
		return &target, nil
	case "post":
		var target ReportTargetContent
		var body, visibility, authorID string
		var createdAt time.Time
		err := h.service.DB.Pool.QueryRow(ctx, `
			SELECT body, visibility, author_id, created_at FROM posts WHERE id = $1`, id).
			Scan(&body, &visibility, &authorID, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load reported post: %w", err)
		}
		target.Body = &body
		target.Visibility = &visibility
		target.AuthorID = &authorID
		target.CreatedAt = &createdAt
		return &target, nil
	case "comment":
		var target ReportTargetContent
		var body, postID, authorID string
		var createdAt time.Time
		err := h.service.DB.Pool.QueryRow(ctx, `
			SELECT body, post_id, author_id, created_at FROM comments WHERE id = $1`, id).
			Scan(&body, &postID, &authorID, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load reported comment: %w", err)
		}
		target.Body = &body
		target.PostID = &postID
		target.AuthorID = &authorID
		target.CreatedAt = &createdAt
		return &target, nil
	case "story":
		var target ReportTargetContent
		var storageKey, audience, authorID string
		var createdAt time.Time
		err := h.service.DB.Pool.QueryRow(ctx, `
			SELECT storage_key, audience, author_id, created_at FROM stories WHERE id = $1`, id).
			Scan(&storageKey, &audience, &authorID, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load reported story: %w", err)
		}
		target.StorageKey = &storageKey
		target.Audience = &audience
		target.AuthorID = &authorID
		target.CreatedAt = &createdAt
		return &target, nil
	default:
		return nil, nil
	}
}

func (h *Handler) resolveReport(w http.ResponseWriter, r *http.Request) {
	reportID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("Report not found"))
		return
	}
	var req struct {
		Action string `json:"action" validate:"required,oneof=dismiss remove_content warn_user suspend_user reinstate_user revoke_sessions"`
		Note   string `json:"note" validate:"required,max=1000"`
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
		return
	}
	adminID, ok := AdminIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Admin authentication required"))
		return
	}
	adminUUID, err := uuid.Parse(adminID)
	if err != nil {
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid admin identity"))
		return
	}

	ctx := r.Context()
	var targetType string
	var targetID uuid.UUID
	var rawEvidence []byte
	if err := h.service.DB.Pool.QueryRow(ctx, `
		SELECT target_type, target_id, evidence FROM reports WHERE id = $1 FOR UPDATE`, reportID).
		Scan(&targetType, &targetID, &rawEvidence); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, httpx.NotFoundError("Report not found"))
			return
		}
		httpx.WriteError(w, fmt.Errorf("load report for resolve: %w", err))
		return
	}

	if req.Action == "remove_content" && targetType != "post" && targetType != "comment" && targetType != "story" {
		httpx.WriteError(w, httpx.ValidationError("remove_content requires a public content target", nil))
		return
	}
	needsUser := req.Action == "warn_user" || req.Action == "suspend_user" ||
		req.Action == "reinstate_user" || req.Action == "revoke_sessions"
	var targetUser *uuid.UUID
	if needsUser {
		targetUser, err = h.reportTargetUser(ctx, targetType, targetID, rawEvidence)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		if targetUser == nil {
			httpx.WriteError(w, httpx.ValidationError("This report has no actionable user target", nil))
			return
		}
	}

	status := "actioned"
	if req.Action == "dismiss" {
		status = "dismissed"
	}
	tx, err := h.service.DB.Pool.Begin(ctx)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("begin report resolve: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if _, err := tx.Exec(ctx, `
		UPDATE reports SET status = $1, resolved_at = now(), resolved_by = $2 WHERE id = $3`,
		status, adminUUID, reportID); err != nil {
		httpx.WriteError(w, fmt.Errorf("update report status: %w", err))
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO moderation_actions (report_id, admin_id, action, target_type, target_id, note)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		reportID, adminUUID, req.Action, targetType, targetID, req.Note); err != nil {
		httpx.WriteError(w, fmt.Errorf("record moderation action: %w", err))
		return
	}
	if err := applyModerationSideEffect(ctx, tx, req.Action, targetType, targetID, targetUser); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.WriteError(w, fmt.Errorf("commit report resolve: %w", err))
		return
	}
	if req.Action == "suspend_user" || req.Action == "revoke_sessions" {
		if err := h.service.revokeUserAccess(ctx, targetUser.String()); err != nil {
			httpx.WriteError(w, err)
			return
		}
	}

	WithAuditTarget(ctx, "report", reportID.String())
	SetAuditReason(ctx, req.Action)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"id":     reportID,
		"status": status,
		"action": req.Action,
	})
}

// reportTargetUser resolves the user a moderation action should affect. For
// message reports it uses only the excerpt metadata the reporter submitted.
func (h *Handler) reportTargetUser(ctx context.Context, targetType string, targetID uuid.UUID, rawEvidence []byte) (*uuid.UUID, error) {
	switch targetType {
	case "user":
		var exists bool
		if err := h.service.DB.Pool.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, targetID).Scan(&exists); err != nil {
			return nil, fmt.Errorf("check reported user: %w", err)
		}
		if !exists {
			return nil, nil
		}
		return &targetID, nil
	case "post":
		return h.authorFromTable(ctx, `SELECT author_id FROM posts WHERE id = $1`, targetID)
	case "comment":
		return h.authorFromTable(ctx, `SELECT author_id FROM comments WHERE id = $1`, targetID)
	case "story":
		return h.authorFromTable(ctx, `SELECT author_id FROM stories WHERE id = $1`, targetID)
	case "message":
		if len(rawEvidence) == 0 {
			return nil, nil
		}
		var evidence submittedEvidence
		if err := json.Unmarshal(rawEvidence, &evidence); err != nil {
			return nil, fmt.Errorf("decode submitted evidence: %w", err)
		}
		if evidence.SenderUserID == uuid.Nil {
			return nil, nil
		}
		var exists bool
		if err := h.service.DB.Pool.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, evidence.SenderUserID).Scan(&exists); err != nil {
			return nil, fmt.Errorf("check reported sender: %w", err)
		}
		if !exists {
			return nil, nil
		}
		return &evidence.SenderUserID, nil
	default:
		return nil, nil
	}
}

func (h *Handler) authorFromTable(ctx context.Context, statement string, id uuid.UUID) (*uuid.UUID, error) {
	var author uuid.UUID
	if err := h.service.DB.Pool.QueryRow(ctx, statement, id).Scan(&author); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("load report target author: %w", err)
	}
	return &author, nil
}

// applyModerationSideEffect uses only fixed, parameterized statements. It
// never reads or deletes private message rows.
func applyModerationSideEffect(ctx context.Context, tx pgx.Tx, action, targetType string, targetID uuid.UUID, targetUser *uuid.UUID) error {
	switch action {
	case "remove_content":
		var statement string
		switch targetType {
		case "post":
			statement = `UPDATE posts SET deleted_at = now() WHERE id = $1`
		case "comment":
			statement = `UPDATE comments SET deleted_at = now() WHERE id = $1`
		case "story":
			// Stories have no deleted_at; expiring one hides it immediately.
			statement = `UPDATE stories SET expires_at = now() WHERE id = $1`
		default:
			return httpx.ValidationError("Unsupported content target", nil)
		}
		if _, err := tx.Exec(ctx, statement, targetID); err != nil {
			return fmt.Errorf("remove reported content: %w", err)
		}
	case "suspend_user", "reinstate_user":
		status := "suspended"
		if action == "reinstate_user" {
			status = "active"
		}
		if _, err := tx.Exec(ctx, `
			UPDATE users SET status = $1, updated_at = now() WHERE id = $2`, status, *targetUser); err != nil {
			return fmt.Errorf("update reported user status: %w", err)
		}
	}
	return nil
}
