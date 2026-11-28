package moderation

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the user-side report route from Section 8.10.
type Handler struct {
	service     *Service
	requireAuth func(http.Handler) http.Handler
	router      http.Handler
}

type createReportRequest struct {
	TargetType string          `json:"target_type" validate:"required,oneof=user post comment story message"`
	TargetID   uuid.UUID       `json:"target_id" validate:"required"`
	Reason     string          `json:"reason" validate:"required,oneof=spam harassment impersonation violence sexual_content other"`
	Details    string          `json:"details" validate:"omitempty,max=1000"`
	Evidence   json.RawMessage `json:"evidence,omitempty"`
}

type reportEvidence struct {
	ConversationID uuid.UUID `json:"conversation_id" validate:"required"`
	SenderUserID   uuid.UUID `json:"sender_user_id" validate:"required"`
	Excerpt        string    `json:"excerpt" validate:"required,max=4000"`
}

// NewHandler builds the /reports router. The auth middleware is injected so
// the caller can share the identity service's session checks.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) *Handler {
	h := &Handler{service: service, requireAuth: requireAuth}
	if h.requireAuth == nil {
		h.requireAuth = func(next http.Handler) http.Handler { return next }
	}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.Post("/", h.createReport)
	})
	h.router = r
	return h
}

// ServeHTTP lets the handler be mounted directly by the API router.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.router.ServeHTTP(w, r)
}

func (h *Handler) createReport(w http.ResponseWriter, r *http.Request) {
	reporterID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	var req createReportRequest
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid report", nil))
		return
	}

	var evidence []byte
	if req.TargetType == "message" {
		if len(req.Evidence) == 0 {
			httpx.WriteError(w, httpx.ValidationError("Message reports require submitted evidence", nil))
			return
		}
		var submitted reportEvidence
		if err := json.Unmarshal(req.Evidence, &submitted); err != nil {
			httpx.WriteError(w, httpx.ValidationError("Invalid evidence", nil))
			return
		}
		if err := requestValidator.Struct(submitted); err != nil {
			httpx.WriteError(w, httpx.ValidationError("Invalid evidence", nil))
			return
		}
		// Store only the exact fields the reporter chose to share. Any extra
		// keys are dropped rather than persisted.
		encoded, err := json.Marshal(submitted)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		evidence = encoded
	} else if len(req.Evidence) != 0 {
		httpx.WriteError(w, httpx.ValidationError("Evidence is only accepted for message reports", nil))
		return
	}

	parsedReporter, err := uuid.Parse(reporterID)
	if err != nil {
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid caller identity"))
		return
	}
	report, err := h.service.Create(r.Context(), ReportInput{
		ReporterID: parsedReporter,
		TargetType: req.TargetType,
		TargetID:   req.TargetID,
		Reason:     req.Reason,
		Details:    req.Details,
		Evidence:   evidence,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrTargetNotFound):
			httpx.WriteError(w, httpx.NotFoundError("Report target not found"))
		default:
			httpx.WriteError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, report)
}
