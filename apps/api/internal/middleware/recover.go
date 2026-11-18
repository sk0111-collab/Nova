package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// Recover turns a panic into a logged 500 without leaking stack details to the
// client. If the response was already started, it cannot be rewritten.
func Recover(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recovered := recover(); recovered != nil {
					logger.Error("panic recovered",
						"request_id", RequestIDFrom(r.Context()),
						"method", r.Method,
						"path", r.URL.Path,
						"panic", recovered,
						"stack", string(debug.Stack()),
					)
					httpx.WriteError(w, httpx.NewError(http.StatusInternalServerError, "internal", "Internal server error", nil))
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
