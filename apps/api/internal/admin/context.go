package admin

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/httpx"
)

type contextKey string

const (
	adminIDKey   contextKey = "admin_id"
	adminRoleKey contextKey = "admin_role"
)

// RequireAdmin verifies an admin bearer token and reloads the admin's current
// role and status from the database. Disabled admins are rejected immediately.
func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		raw, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || strings.TrimSpace(raw) == "" {
			httpx.WriteError(w, httpx.UnauthorizedError("Admin authentication required"))
			return
		}
		claims, err := ParseAccessToken(s.Config.AdminJWTSecret, strings.TrimSpace(raw))
		if err != nil {
			httpx.WriteError(w, httpx.UnauthorizedError("Invalid admin token"))
			return
		}
		var role, status string
		err = s.DB.Pool.QueryRow(r.Context(), `
			SELECT role, status FROM admin_users WHERE id = $1`, claims.Subject).
			Scan(&role, &status)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "active") {
			httpx.WriteError(w, httpx.UnauthorizedError("Admin account is not active"))
			return
		}
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		ctx := context.WithValue(r.Context(), adminIDKey, claims.Subject)
		ctx = context.WithValue(ctx, adminRoleKey, role)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// AdminIDFromContext returns the authenticated administrator's ID.
func AdminIDFromContext(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(adminIDKey).(string)
	return id, ok
}

// AdminRoleFromContext returns the administrator's current database role.
func AdminRoleFromContext(ctx context.Context) (string, bool) {
	role, ok := ctx.Value(adminRoleKey).(string)
	return role, ok
}

func requestClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
