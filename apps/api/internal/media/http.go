package media

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the /attachments routes from Section 8.6.
type Handler struct {
	service *Service
}

// NewHandler builds the authenticated attachments router.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/", h.create)
		r.Post("/{id}/complete", h.complete)
		r.Get("/{id}", h.get)
	})
	return r
}

type createBody struct {
	ConversationID string `json:"conversation_id" validate:"required"`
	Size           int64  `json:"size" validate:"required,min=1"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var req createBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	attachment, url, err := h.service.Create(r.Context(), userID, req.ConversationID, req.Size)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"attachment_id": attachment.ID.String(),
		"upload_url":    url,
		"expires_in":    int(UploadURLTTL.Seconds()),
	})
}

func (h *Handler) complete(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.Complete(r.Context(), userID, chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	_, url, err := h.service.Get(r.Context(), userID, chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"download_url": url,
		"expires_in":   int(DownloadURLTTL.Seconds()),
	})
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrInvalidRequest):
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
	case errors.Is(err, ErrTooLarge):
		httpx.WriteError(w, httpx.NewError(http.StatusRequestEntityTooLarge, "too_large", "Attachment exceeds 100 MiB", nil))
	case errors.Is(err, ErrUploadSize):
		httpx.WriteError(w, httpx.ConflictError("Uploaded object size does not match the declaration", nil))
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
