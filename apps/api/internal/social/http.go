package social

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

// Handler exposes the social routes from Section 8.7.
type Handler struct {
	service     *Service
	requireAuth func(http.Handler) http.Handler
	router      http.Handler
}

// ServeHTTP lets NewHandler's result be mounted directly as an http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.router.ServeHTTP(w, r)
}

// NewHandler builds the /posts router. All routes are authenticated; post
// creation additionally requires a verified, active account (A V S) and likes
// require an active account (A S).
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) *Handler {
	h := &Handler{service: service, requireAuth: authMiddleware(requireAuth)}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.With(h.requireVerifiedActive).Post("/", h.createPost)
		r.Get("/{id}", h.getPost)
		r.Delete("/{id}", h.deletePost)
		r.With(h.requireActive).Post("/{id}/like", h.like)
		r.With(h.requireActive).Delete("/{id}/like", h.unlike)
		r.Get("/{id}/comments", h.listComments)
		r.Post("/{id}/comments", h.createComment)
	})
	h.router = r
	return h
}

// RegisterUserPosts adds GET /{id}/posts to an existing users router. The
// caller's router is already inside the authenticated users group.
func (h *Handler) RegisterUserPosts(r chi.Router) {
	r.Get("/{id}/posts", h.listUserPosts)
}

// NewCommentsHandler builds the /comments router for comment deletion.
func NewCommentsHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service, requireAuth: authMiddleware(requireAuth)}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.Delete("/{id}", h.deleteComment)
	})
	return r
}

func authMiddleware(requireAuth func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	if requireAuth == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return requireAuth
}

// requireVerifiedActive enforces "A V S" for post creation.
func (h *Handler) requireVerifiedActive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := callerUUID(w, r)
		if !ok {
			return
		}
		var verified, active bool
		err := h.service.DB.Pool.QueryRow(r.Context(), `
			SELECT email_verified_at IS NOT NULL, status = 'active'
			FROM users WHERE id = $1`, id).Scan(&verified, &active)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, httpx.ForbiddenError("Account is not active"))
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
			httpx.WriteError(w, httpx.ForbiddenError("Account is not active"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireActive enforces "A S" for likes. An unverified but active account is
// allowed to like.
func (h *Handler) requireActive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := callerUUID(w, r)
		if !ok {
			return
		}
		var active bool
		err := h.service.DB.Pool.QueryRow(r.Context(), `
			SELECT status = 'active' FROM users WHERE id = $1`, id).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, httpx.ForbiddenError("Account is not active"))
			return
		}
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		if !active {
			httpx.WriteError(w, httpx.ForbiddenError("Account is not active"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type createPostRequest struct {
	Body       string       `json:"body" validate:"max=2000"`
	Visibility string       `json:"visibility" validate:"required,oneof=public followers"`
	Media      []MediaInput `json:"media" validate:"omitempty,max=10,dive"`
}

type createCommentRequest struct {
	Body string `json:"body" validate:"required,max=1000"`
}

func (h *Handler) createPost(w http.ResponseWriter, r *http.Request) {
	var req createPostRequest
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	post, err := h.service.CreatePost(r.Context(), userID, req.Body, req.Visibility, req.Media)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, post)
}

func (h *Handler) getPost(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	post, err := h.service.GetPost(r.Context(), userID, chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, post)
}

func (h *Handler) deletePost(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.DeletePost(r.Context(), userID, chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listUserPosts(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	result, err := h.service.ListUserPosts(r.Context(), userID, chi.URLParam(r, "id"), page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *Handler) like(w http.ResponseWriter, r *http.Request) {
	h.setLike(w, r, true)
}

func (h *Handler) unlike(w http.ResponseWriter, r *http.Request) {
	h.setLike(w, r, false)
}

func (h *Handler) setLike(w http.ResponseWriter, r *http.Request, liked bool) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.SetLike(r.Context(), userID, chi.URLParam(r, "id"), liked); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listComments(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	result, err := h.service.ListComments(r.Context(), userID, chi.URLParam(r, "id"), page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *Handler) createComment(w http.ResponseWriter, r *http.Request) {
	var req createCommentRequest
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	comment, err := h.service.CreateComment(r.Context(), userID, chi.URLParam(r, "id"), req.Body)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, comment)
}

func (h *Handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.DeleteComment(r.Context(), userID, chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func callerUUID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw, ok := auth.UserIDFromContext(r.Context())
	if !ok || raw == "" {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return uuid.Nil, false
	}
	return id, true
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := httpx.DecodeJSON(w, r, dst, httpx.DefaultMaxBodyBytes); err != nil {
		return err
	}
	if err := requestValidator.Struct(dst); err != nil {
		return httpx.ValidationError("Invalid request", validationDetails(err))
	}
	return nil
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

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrPublicMediaNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Public media object not found"))
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Social object not found"))
	case errors.Is(err, ErrPublicMediaInvalid):
		httpx.WriteError(w, httpx.ValidationError("Invalid public media", nil))
	case errors.Is(err, ErrInvalidRequest):
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
	default:
		httpx.WriteError(w, err)
	}
}
