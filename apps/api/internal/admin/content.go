package admin

import (
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// deletePost and deleteComment implement the Section 8.11 content-removal
// endpoints. They soft-delete public social rows; private message rows are
// never exposed to admin handlers.
func (h *Handler) deletePost(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("Post not found"))
		return
	}
	tag, err := h.service.DB.Pool.Exec(r.Context(), `
		UPDATE posts SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("remove post: %w", err))
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, httpx.NotFoundError("Post not found"))
		return
	}
	WithAuditTarget(r.Context(), "post", id.String())
	SetAuditReason(r.Context(), "content_removal")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (h *Handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, httpx.NotFoundError("Comment not found"))
		return
	}
	tag, err := h.service.DB.Pool.Exec(r.Context(), `
		UPDATE comments SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("remove comment: %w", err))
		return
	}
	if tag.RowsAffected() == 0 {
		httpx.WriteError(w, httpx.NotFoundError("Comment not found"))
		return
	}
	WithAuditTarget(r.Context(), "comment", id.String())
	SetAuditReason(r.Context(), "content_removal")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
