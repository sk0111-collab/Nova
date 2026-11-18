package middleware

import (
	"net/http"
	"strings"
)

// CORS allows exactly the configured origins. Wildcards are never used with
// credentials (Section 5.1).
type CORS struct {
	AllowedOrigins []string
}

// Handler applies the CORS policy.
func (c CORS) Handler(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(c.AllowedOrigins))
	for _, origin := range c.AllowedOrigins {
		allowed[origin] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Add("Vary", "Origin")
		if _, ok := allowed[origin]; !ok {
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Expose-Headers", RequestIDHeader)

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", allowedHeaders(r))
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func allowedHeaders(r *http.Request) string {
	requested := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers"))
	if requested == "" {
		return "Authorization, Content-Type, X-Nova-Client, X-Request-Id"
	}
	// Echo the requested headers only after they were checked against the
	// allow-list; unknown headers are dropped.
	allow := map[string]struct{}{
		"authorization": {}, "content-type": {}, "x-nova-client": {}, "x-request-id": {},
	}
	var kept []string
	for _, header := range strings.Split(requested, ",") {
		name := strings.ToLower(strings.TrimSpace(header))
		if _, ok := allow[name]; ok {
			kept = append(kept, header)
		}
	}
	if len(kept) == 0 {
		return "Authorization, Content-Type, X-Nova-Client, X-Request-Id"
	}
	return strings.Join(kept, ", ")
}
