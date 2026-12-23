package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// AuditMetadata is the only metadata an admin handler may attach to an audit
// row. Keeping it typed prevents secrets, ciphertext, and private message
// content from ever being copied into the append-only log.
type AuditMetadata struct {
	Status int    `json:"status,omitempty"`
	Role   string `json:"role,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type auditState struct {
	targetType string
	targetID   string
	reason     string
}

type auditStateKey struct{}

// WithAuditTarget records a non-secret target identifier on the request. The
// audit middleware reads it after the handler returns.
func WithAuditTarget(ctx context.Context, targetType, targetID string) {
	if state, ok := ctx.Value(auditStateKey{}).(*auditState); ok {
		state.targetType = targetType
		state.targetID = targetID
	}
}

// SetAuditReason records a short, non-secret denial or outcome reason.
func SetAuditReason(ctx context.Context, reason string) {
	if state, ok := ctx.Value(auditStateKey{}).(*auditState); ok {
		state.reason = reason
	}
}

// Audit writes exactly one admin_audit_logs row for every authenticated admin
// request, including requests denied by a role check. The response is buffered
// until the insert succeeds so a failed audit can never produce a successful
// admin response. Unauthenticated requests have no admin_id and are skipped.
func (s *Service) Audit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := &auditState{}
		ctx := context.WithValue(r.Context(), auditStateKey{}, state)
		buffer := &auditBuffer{header: make(http.Header)}
		next.ServeHTTP(buffer, r.WithContext(ctx))

		adminID, ok := AdminIDFromContext(ctx)
		if !ok {
			copyResponse(w, buffer)
			return
		}
		role, _ := AdminRoleFromContext(ctx)
		action := auditAction(r, buffer.status)
		metadata := AuditMetadata{Status: buffer.status, Role: role, Reason: state.reason}
		encoded, err := json.Marshal(metadata)
		if err != nil {
			httpx.WriteError(w, fmt.Errorf("encode audit metadata: %w", err))
			return
		}
		_, err = s.DB.Pool.Exec(r.Context(), `
			INSERT INTO admin_audit_logs (admin_id, action, target_type, target_id, metadata, ip)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6::inet)`,
			adminID, action, nullable(state.targetType), nullable(state.targetID),
			string(encoded), nullable(requestClientIP(r)))
		if err != nil {
			httpx.WriteError(w, fmt.Errorf("write admin audit log: %w", err))
			return
		}
		copyResponse(w, buffer)
	})
}

func auditAction(r *http.Request, status int) string {
	pattern := ""
	if routeCtx := chi.RouteContext(r.Context()); routeCtx != nil {
		pattern = routeCtx.RoutePattern()
	}
	if pattern == "" {
		pattern = r.URL.Path
	}
	action := r.Method + " " + pattern
	if status >= 400 {
		action += " denied"
	}
	if len(action) > 200 {
		action = action[:200]
	}
	return action
}

func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func copyResponse(w http.ResponseWriter, buffer *auditBuffer) {
	for key, values := range buffer.header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	if buffer.status == 0 {
		buffer.status = http.StatusOK
	}
	w.WriteHeader(buffer.status)
	// Buffered JSON response body captured from the admin handler.
	_, _ = w.Write(buffer.body.Bytes()) // nosemgrep: go.lang.security.audit.xss.no-direct-write-to-responsewriter.no-direct-write-to-responsewriter
}

// auditBuffer captures a small admin response so the audit insert can commit
// before the client sees the result.
type auditBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *auditBuffer) Header() http.Header { return b.header }

func (b *auditBuffer) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *auditBuffer) Write(data []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(data)
}
