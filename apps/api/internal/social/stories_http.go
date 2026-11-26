package social

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

// NewStoriesHandler builds the authenticated /v1/stories router. Creating a
// story requires a verified, active account (A V S); viewing and listing only
// require authentication (A).
func NewStoriesHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service, requireAuth: authMiddleware(requireAuth)}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.With(h.requireVerifiedActive).Post("/", h.createStory)
		r.Get("/feed", h.storiesFeed)
		r.Post("/{id}/view", h.viewStory)
		r.Get("/{id}/views", h.storyViews)
		r.Delete("/{id}", h.deleteStory)
	})
	return r
}

func (h *Handler) createStory(w http.ResponseWriter, r *http.Request) {
	var req CreateStoryRequest
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	story, err := h.service.CreateStory(r.Context(), userID, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, story)
}

func (h *Handler) storiesFeed(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	feed, err := h.service.StoriesFeed(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, feed)
}

func (h *Handler) viewStory(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.ViewStory(r.Context(), userID, chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) storyViews(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	views, err := h.service.StoryViews(r.Context(), userID, chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, views)
}

func (h *Handler) deleteStory(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.DeleteStory(r.Context(), userID, chi.URLParam(r, "id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
