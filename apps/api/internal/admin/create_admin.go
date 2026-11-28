package admin

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

// createAdmin implements POST /admin/admins (super_admin only). The new admin
// is seeded with TOTP disabled and must complete first-login enrollment.
func (h *Handler) createAdmin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email" validate:"required,email,max=254"`
		Password string `json:"password" validate:"required"`
		Role     string `json:"role" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		return
	}
	if !ValidRole(req.Role) {
		httpx.WriteError(w, httpx.ValidationError("Unknown admin role", nil))
		return
	}
	if err := auth.ValidatePassword(req.Password, "", req.Email); err != nil {
		httpx.WriteError(w, httpx.ValidationError(err.Error(), nil))
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.WriteError(w, fmt.Errorf("hash admin password: %w", err))
		return
	}

	var id uuid.UUID
	err = h.service.DB.Pool.QueryRow(r.Context(), `
		INSERT INTO admin_users (email, password_hash, role)
		VALUES ($1, $2, $3)
		RETURNING id`, req.Email, hash, req.Role).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			httpx.WriteError(w, httpx.ConflictError("Admin email already exists", nil))
			return
		}
		httpx.WriteError(w, fmt.Errorf("create admin: %w", err))
		return
	}
	WithAuditTarget(r.Context(), "admin_user", id.String())
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"id":            id,
		"email":         req.Email,
		"role":          req.Role,
		"totp_required": true,
	})
}
