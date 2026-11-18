package auth

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/nova/nova/apps/api/internal/httpx"
)

type contextKey string

const (
	userIDKey    contextKey = "auth_user_id"
	sessionIDKey contextKey = "auth_session_id"
)

// RequireAuth verifies the HS256 access token and confirms the session is
// still active (Redis cache, then database) before passing control on.
func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		raw, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || strings.TrimSpace(raw) == "" {
			httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
			return
		}
		claims, err := ParseAccessToken(s.Config.JWTSecret, strings.TrimSpace(raw))
		if err != nil {
			httpx.WriteError(w, httpx.UnauthorizedError("Invalid access token"))
			return
		}
		active, err := s.SessionActive(r.Context(), claims.SID)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		if !active {
			httpx.WriteError(w, httpx.UnauthorizedError("Session is no longer active"))
			return
		}
		ctx := context.WithValue(r.Context(), userIDKey, claims.Subject)
		ctx = context.WithValue(ctx, sessionIDKey, claims.SID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// UserIDFromContext returns the authenticated user's ID.
func UserIDFromContext(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(userIDKey).(string)
	return id, ok
}

// SessionIDFromContext returns the authenticated session's ID.
func SessionIDFromContext(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(sessionIDKey).(string)
	return id, ok
}

func requestClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
