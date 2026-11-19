package messaging

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the /conversations routes from Section 8.4.
type Handler struct {
	service *Service
}

// NewHandler builds the conversations router. Authentication is supplied by
// the caller.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/", h.createDirect)
		r.Get("/", h.list)
		r.Get("/{id}", h.get)
	})
	return r
}

type createDirectBody struct {
	Type   string `json:"type" validate:"required,oneof=direct"`
	UserID string `json:"user_id" validate:"required"`
}

func (h *Handler) createDirect(w http.ResponseWriter, r *http.Request) {
	var req createDirectBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	conversation, err := h.service.CreateDirect(r.Context(), userID, req.UserID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conversation)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	items, next, err := h.service.List(r.Context(), userID, page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page{Items: items, NextCursor: next})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	conversation, err := h.service.Get(r.Context(), userID, chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conversation)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUserNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrSelfDirect):
		httpx.WriteError(w, httpx.ValidationError("Cannot direct-message yourself", nil))
	case errors.Is(err, ErrBlocked):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrInactive):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrInvalidRequest):
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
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
				details[fieldErr.Field()] = fieldErr.Tag()
			}
		}
		return httpx.ValidationError("Invalid request", details)
	}
	return nil
}
