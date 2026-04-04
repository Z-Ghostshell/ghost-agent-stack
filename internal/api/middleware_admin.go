package api

import (
	"net/http"
	"strings"
)

// AdminGatewayConfig enables optional API protection and CORS for browser dashboards.
// When APIKey is non-empty, requests to /api/* must include X-Admin-Key: <key>
// or Authorization: Bearer <key>, except OPTIONS and POST /api/sessions.
// GET /healthz and non-/api paths (e.g. /ws/*) are not gated by this middleware.
type AdminGatewayConfig struct {
	APIKey      string
	CORSOrigins []string // allowed Origin values (exact match)
}

func withCORS(origins []string, next http.Handler) http.Handler {
	if len(origins) == 0 {
		return next
	}
	allowed := make(map[string]struct{}, len(origins))
	for _, o := range origins {
		o = strings.TrimSpace(o)
		if o != "" {
			allowed[o] = struct{}{}
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			if _, ok := allowed[origin]; ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Admin-Key")
				w.Header().Set("Access-Control-Max-Age", "86400")
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withAdminAPIKey(key string, next http.Handler) http.Handler {
	if key == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api") {
			next.ServeHTTP(w, r)
			return
		}
		// Session creation for agent-scoped tokens (existing clients)
		if r.Method == http.MethodPost && r.URL.Path == "/api/sessions" {
			next.ServeHTTP(w, r)
			return
		}
		if adminKeyMatches(r, key) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	})
}

func adminKeyMatches(r *http.Request, want string) bool {
	if got := strings.TrimSpace(r.Header.Get("X-Admin-Key")); got != "" && got == want {
		return true
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, prefix) {
		token := strings.TrimSpace(auth[len(prefix):])
		return token == want
	}
	return false
}
