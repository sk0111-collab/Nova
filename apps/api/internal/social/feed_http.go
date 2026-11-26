package social

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

// NewFeedHandler builds the authenticated /v1/feed router.
func NewFeedHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service, requireAuth: authMiddleware(requireAuth)}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(h.requireAuth)
		r.Get("/home", h.homeFeed)
		r.Get("/explore", h.exploreFeed)
	})
	return r
}

func (h *Handler) homeFeed(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	result, err := h.service.HomeFeed(r.Context(), userID, page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *Handler) exploreFeed(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	result, err := h.service.ExploreFeed(r.Context(), userID, page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}
