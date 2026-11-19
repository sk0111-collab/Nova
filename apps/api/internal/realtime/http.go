package realtime

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var ticketValidator = validator.New(validator.WithRequiredStructEnabled())

type ticketBody struct {
	DeviceID string `json:"device_id" validate:"required"`
}

// NewHandler builds the /v1/realtime router. Ticket creation requires the
// normal bearer auth; the WebSocket upgrade authenticates with its ticket.
func (s *Server) NewHandler(requireAuth func(http.Handler) http.Handler) http.Handler {
	r := chi.NewRouter()
	r.With(requireAuth).Post("/ticket", s.ticket)
	r.Get("/", s.ServeWS)
	return r
}

func (s *Server) ticket(w http.ResponseWriter, r *http.Request) {
	var req ticketBody
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := ticketValidator.Struct(&req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("device_id is required", nil))
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	sessionID, _ := auth.SessionIDFromContext(r.Context())

	value, ttl, err := s.CreateTicket(r.Context(), userID, sessionID, req.DeviceID)
	if err != nil {
		switch {
		case errors.Is(err, ErrDeviceNotFound), errors.Is(err, ErrSessionMismatch):
			httpx.WriteError(w, httpx.NotFoundError("Device not found"))
		case errors.Is(err, ErrDeviceInactive):
			httpx.WriteError(w, httpx.NotFoundError("Device not found"))
		case errors.Is(err, ErrInvalidRequest):
			httpx.WriteError(w, httpx.ValidationError("Invalid device_id", nil))
		default:
			httpx.WriteError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ticket": value, "expires_in": ttl})
}
