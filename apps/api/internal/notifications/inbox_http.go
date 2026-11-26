package notifications

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

// NewInboxHandler builds the authenticated /v1/notifications router. The push
// registration router remains mounted separately at /v1/push.
func NewInboxHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	if requireAuth == nil {
		requireAuth = func(next http.Handler) http.Handler { return next }
	}
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Get("/", h.listNotifications)
		r.Post("/read", h.markNotificationsRead)
	})
	return r
}

type markReadBody struct {
	UpToID string `json:"up_to_id" validate:"omitempty,uuid"`
}

func (h *Handler) listNotifications(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	result, err := h.service.ListNotifications(r.Context(), userID, page)
	if err != nil {
		writeInboxError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *Handler) markNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var req markReadBody
	if err := decodeOptionalAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	var upTo *string
	if req.UpToID != "" {
		upTo = &req.UpToID
	}
	if err := h.service.MarkNotificationsRead(r.Context(), userID, upTo); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeInboxError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidNotificationRequest):
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
	default:
		httpx.WriteError(w, err)
	}
}

func decodeOptionalAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := httpx.DecodeJSONOptional(w, r, dst, httpx.DefaultMaxBodyBytes); err != nil {
		return err
	}
	if err := requestValidator.Struct(dst); err != nil {
		details := make(map[string]string)
		var fieldErrs validator.ValidationErrors
		if errors.As(err, &fieldErrs) {
			for _, fieldErr := range fieldErrs {
				details[strings.ToLower(fieldErr.Field())] = fieldErr.Tag()
			}
		}
		return httpx.ValidationError("Invalid request", details)
	}
	return nil
}
