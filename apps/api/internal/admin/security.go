package admin

import (
	"net/http"

	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/security"
)

// securityEvents is GET /admin/security/events. It returns durable events from
// Postgres and live one-hour counts from Redis; no secrets or private message
// content are included.
func (h *Handler) securityEvents(w http.ResponseWriter, r *http.Request) {
	if h.service.Security == nil {
		httpx.WriteError(w, httpx.NewError(http.StatusServiceUnavailable, "unavailable", "Security telemetry is unavailable", nil))
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	query := r.URL.Query()
	kind := query.Get("kind")
	if kind != "" && !security.ValidKind(kind) {
		httpx.WriteError(w, httpx.ValidationError("Invalid kind filter", nil))
		return
	}
	result, err := h.service.Security.List(r.Context(), security.Filter{
		Kind:   kind,
		IP:     query.Get("ip"),
		UserID: query.Get("user_id"),
		Scope:  query.Get("scope"),
		Page:   page,
	})
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}
