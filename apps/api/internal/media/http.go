package media

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

// PublicHandler exposes the signed public-bucket upload flow from Section 8.7.
type PublicHandler struct {
	service *Service
}

// NewPublicHandler mounts /upload and /complete behind bearer authentication
// and a service middleware enforcing verified-email ("V") and active ("S").
func NewPublicHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &PublicHandler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Use(service.requireVerifiedActive)
		r.Post("/upload", h.upload)
		r.Post("/complete", h.complete)
	})
	return r
}

// requireVerifiedActive rejects unverified and non-active users. A missing
// user row is treated the same as a suspended account.
func (s *Service) requireVerifiedActive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.UserIDFromContext(r.Context())
		if !ok || userID == "" {
			httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
			return
		}
		id, err := uuid.Parse(userID)
		if err != nil {
			httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
			return
		}
		if s.DB == nil {
			httpx.WriteError(w, errors.New("database is not configured"))
			return
		}
		var verified, active bool
		err = s.DB.Pool.QueryRow(r.Context(), `
			SELECT email_verified_at IS NOT NULL, status = 'active'
			FROM users WHERE id = $1`, id).Scan(&verified, &active)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, httpx.NewError(http.StatusForbidden, "forbidden", "Account is not active", nil))
			return
		}
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		if !verified {
			httpx.WriteError(w, httpx.NewError(http.StatusForbidden, "forbidden", "Email is not verified",
				map[string]string{"reason": "email_unverified"}))
			return
		}
		if !active {
			httpx.WriteError(w, httpx.NewError(http.StatusForbidden, "forbidden", "Account is not active", nil))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type publicUploadBody struct {
	ContentType string `json:"content_type" validate:"required,oneof=image/jpeg image/png image/webp video/mp4"`
	Size        int64  `json:"size" validate:"required,gt=0,lte=104857600"`
	Purpose     string `json:"purpose" validate:"required,oneof=post story avatar"`
}

type publicCompleteBody struct {
	StorageKey string `json:"storage_key" validate:"required"`
}

func (h *PublicHandler) upload(w http.ResponseWriter, r *http.Request) {
	var req publicUploadBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	result, err := h.service.CreatePublicUpload(r.Context(), userID, req.ContentType, req.Size, req.Purpose)
	if err != nil {
		writePublicServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *PublicHandler) complete(w http.ResponseWriter, r *http.Request) {
	var req publicCompleteBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.CompletePublicUpload(r.Context(), userID, req.StorageKey); err != nil {
		writePublicServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writePublicServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrPublicMediaNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Public media not found"))
	case errors.Is(err, ErrPublicMediaInvalid),
		errors.Is(err, ErrPublicMediaTypeMismatch),
		errors.Is(err, ErrPublicMediaSizeMismatch):
		httpx.WriteError(w, httpx.ValidationError("Uploaded object does not match the declaration", nil))
	default:
		httpx.WriteError(w, err)
	}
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
