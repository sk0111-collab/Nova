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

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes POST/DELETE /push/register from Section 8.8.
type Handler struct {
	service *Service
}

// NewHandler builds the push router. Authentication is injected so the same
// service can be mounted in tests and in the API.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/register", h.register)
		r.Delete("/register", h.unregister)
	})
	return r
}

type registerBody struct {
	DeviceID string `json:"device_id" validate:"required,uuid"`
	Provider string `json:"provider" validate:"required,oneof=fcm apns webpush"`
	Token    string `json:"token" validate:"required,max=4096"`
}

type unregisterBody struct {
	DeviceID string `json:"device_id" validate:"required,uuid"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var req registerBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.Register(r.Context(), userID, RegisterRequest(req)); err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) unregister(w http.ResponseWriter, r *http.Request) {
	var req unregisterBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.Unregister(r.Context(), userID, req.DeviceID); err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrDeviceNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Device not found"))
	default:
		httpx.WriteError(w, err)
	}
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := httpx.DecodeJSON(w, r, dst, httpx.DefaultMaxBodyBytes); err != nil {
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
