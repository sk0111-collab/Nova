package users

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

var allowedSettings = map[string]struct{}{
	"read_receipts": {},
	"show_presence": {},
	"show_typing":   {},
}

// Handler exposes /users routes from Section 8.2.
type Handler struct {
	service *Service
}

// NewHandler builds the users router. requireAuth is the access-token middleware
// from the auth package; active-user enforcement ("S") is applied here. Extra
// route registrars are invoked inside the authenticated group so callers can
// add related routes such as GET /users/{id}/posts.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler, extra ...func(chi.Router)) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		for _, register := range extra {
			if register != nil {
				register(r)
			}
		}
		r.Get("/me", h.getMe)
		r.Delete("/me", h.deleteMe)
		r.Get("/by-username/{username}", h.getByUsername)
		r.Get("/{id}", h.getByID)
		// Follow / block routes (Section 8.2).
		r.Delete("/{id}/follow", h.unfollow)
		r.Post("/{id}/block", h.block)
		r.Delete("/{id}/block", h.unblock)
		// Only endpoints marked "S" require an active account (Section 8).
		r.With(service.requireActive).Patch("/me", h.patchMe)
		r.With(service.requireActive).Post("/me/avatar", h.createAvatar)
		r.With(service.requireActive).Post("/me/avatar/confirm", h.confirmAvatar)
		r.With(service.requireActive).Post("/{id}/follow", h.follow)
	})
	return r
}

// NewFollowRequestsHandler builds the /follow-requests router.
func NewFollowRequestsHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Get("/", h.listFollowRequests)
		r.Post("/{follower_id}/accept", h.acceptFollow)
		r.Post("/{follower_id}/reject", h.rejectFollow)
	})
	return r
}

// NewBlocksHandler builds the /blocks router.
func NewBlocksHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Get("/", h.listBlocks)
	})
	return r
}

func (s *Service) requireActive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.UserIDFromContext(r.Context())
		if !ok {
			httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
			return
		}
		active, err := s.Active(r.Context(), userID)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		if !active {
			httpx.WriteError(w, httpx.NewError(http.StatusForbidden, "forbidden", "Account is not active", nil))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) getMe(w http.ResponseWriter, r *http.Request) {
	profile, err := h.service.GetMe(r.Context(), authUserID(r))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handler) patchMe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName *string          `json:"display_name" validate:"omitempty,max=100"`
		Bio         *string          `json:"bio" validate:"omitempty,max=300"`
		Visibility  *string          `json:"visibility" validate:"omitempty,oneof=public private"`
		Settings    *map[string]bool `json:"settings"`
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(&req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid profile update", validationDetails(err)))
		return
	}
	if req.Settings != nil {
		for key := range *req.Settings {
			if _, ok := allowedSettings[key]; !ok {
				httpx.WriteError(w, httpx.ValidationError("Unknown setting", map[string]string{"settings": key}))
				return
			}
		}
	}

	profile, err := h.service.UpdateMe(r.Context(), authUserID(r), Patch{
		DisplayName: req.DisplayName,
		Bio:         req.Bio,
		Visibility:  req.Visibility,
		Settings:    req.Settings,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handler) deleteMe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password" validate:"required"`
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(&req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid deletion request", validationDetails(err)))
		return
	}
	if err := h.service.DeleteMe(r.Context(), authUserID(r), req.Password); err != nil {
		if errors.Is(err, ErrInvalidPassword) {
			httpx.WriteError(w, httpx.UnauthorizedError("Invalid password"))
			return
		}
		writeServiceError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "nova_rt",
		Value:    "",
		Path:     "/v1/auth",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	httpx.WriteJSON(w, http.StatusAccepted, nil)
}

func (h *Handler) createAvatar(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ContentType string `json:"content_type" validate:"required,oneof=image/jpeg image/png image/webp"`
		Size        int64  `json:"size" validate:"required,gt=0,lte=5242880"`
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(&req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid avatar request", validationDetails(err)))
		return
	}
	upload, err := h.service.AvatarUpload(r.Context(), authUserID(r), req.ContentType, req.Size)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, upload)
}

func (h *Handler) confirmAvatar(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StorageKey string `json:"storage_key" validate:"required"`
	}
	if err := httpx.DecodeJSON(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := requestValidator.Struct(&req); err != nil {
		httpx.WriteError(w, httpx.ValidationError("Invalid avatar request", validationDetails(err)))
		return
	}
	profile, err := h.service.ConfirmAvatar(r.Context(), authUserID(r), req.StorageKey)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handler) getByUsername(w http.ResponseWriter, r *http.Request) {
	profile, err := h.service.PublicProfileByUsername(r.Context(), authUserID(r), chi.URLParam(r, "username"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handler) getByID(w http.ResponseWriter, r *http.Request) {
	profile, err := h.service.PublicProfileByID(r.Context(), authUserID(r), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, profile)
}

func (h *Handler) follow(w http.ResponseWriter, r *http.Request) {
	status, err := h.service.Follow(r.Context(), authUserID(r), chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"follow_status": status})
}

func (h *Handler) unfollow(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Unfollow(r.Context(), authUserID(r), chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) block(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Block(r.Context(), authUserID(r), chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) unblock(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Unblock(r.Context(), authUserID(r), chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listFollowRequests(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.ListFollowRequests(r.Context(), authUserID(r))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) acceptFollow(w http.ResponseWriter, r *http.Request) {
	status, err := h.service.AcceptFollow(r.Context(), authUserID(r), chi.URLParam(r, "follower_id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"follow_status": status})
}

func (h *Handler) rejectFollow(w http.ResponseWriter, r *http.Request) {
	if err := h.service.RejectFollow(r.Context(), authUserID(r), chi.URLParam(r, "follower_id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listBlocks(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.ListBlocks(r.Context(), authUserID(r))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func authUserID(r *http.Request) string {
	id, _ := auth.UserIDFromContext(r.Context())
	return id
}

func writeServiceError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrUserNotFound) {
		httpx.WriteError(w, httpx.NotFoundError("User not found"))
		return
	}
	if errors.Is(err, ErrInvalidAvatar) {
		httpx.WriteError(w, httpx.ValidationError("Invalid avatar", nil))
		return
	}
	if errors.Is(err, ErrSelfFollow) || errors.Is(err, ErrSelfBlock) {
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
		return
	}
	if errors.Is(err, ErrNoPendingRequest) {
		httpx.WriteError(w, httpx.NotFoundError("Follow request not found"))
		return
	}
	httpx.WriteError(w, err)
}

func validationDetails(err error) map[string]string {
	details := make(map[string]string)
	var fieldErrs validator.ValidationErrors
	if errors.As(err, &fieldErrs) {
		for _, fieldErr := range fieldErrs {
			details[fieldErr.Field()] = fieldErr.Tag()
		}
	}
	return details
}
