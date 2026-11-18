// Package middleware contains the cross-cutting HTTP middleware from
// NOVA_BUILD_SPEC.md Sections 5.2 and 9.
package middleware

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// Chain applies middlewares in the order given: the first middleware is the
// outermost and runs first.
func Chain(middlewares ...func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		for i := len(middlewares) - 1; i >= 0; i-- {
			next = middlewares[i](next)
		}
		return next
	}
}

// RouterPattern returns the matched chi route pattern, or the raw path when no
// pattern matched. It is used for logs and metrics without query strings.
func RouterPattern(r *http.Request) string {
	if pattern := chi.RouteContext(r.Context()).RoutePattern(); pattern != "" {
		return pattern
	}
	return r.URL.Path
}
