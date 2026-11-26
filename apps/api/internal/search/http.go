package search

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

// NewHandler builds the authenticated /v1/search router.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	if requireAuth == nil {
		requireAuth = func(next http.Handler) http.Handler { return next }
	}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Get("/users", searchUsers(service))
		r.Get("/posts", searchPosts(service))
		r.Get("/hashtags/{tag}", searchHashtags(service))
	})
	return r
}

func queryTerm(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	term := r.URL.Query().Get(name)
	if term == "" {
		httpx.WriteError(w, httpx.ValidationError("Search query is required", map[string]string{name: "required"}))
		return "", false
	}
	return term, true
}

func searchUsers(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		term, ok := queryTerm(w, r, "q")
		if !ok {
			return
		}
		userID, _ := auth.UserIDFromContext(r.Context())
		result, err := service.SearchUsers(r.Context(), userID, term)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, result)
	}
}

func searchPosts(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		term, ok := queryTerm(w, r, "q")
		if !ok {
			return
		}
		page, err := httpx.ParsePage(r)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		userID, _ := auth.UserIDFromContext(r.Context())
		result, err := service.SearchPosts(r.Context(), userID, term, page)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, result)
	}
}

func searchHashtags(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := httpx.ParsePage(r)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		userID, _ := auth.UserIDFromContext(r.Context())
		result, err := service.SearchHashtags(r.Context(), userID, chi.URLParam(r, "tag"), page)
		if err != nil {
			httpx.WriteError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, result)
	}
}
