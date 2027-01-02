package httpapi

import (
	"net/http"
	"strings"
)

// CORS lets a donation page on another domain call the donor routes (GET /api/config,
// POST /api/charges, GET /api/charges/{id}). Only the origins listed are allowed; an empty list
// sends no CORS header at all, so the page must be served from the API's own domain. The admin
// routes, the audio and the overlay never get these headers from here, and no credentials are
// allowed: the donor routes use no cookies.
type CORS struct {
	origins map[string]bool
}

// NewCORS normalises the allowed origins (scheme://host[:port], lower case, no trailing slash).
func NewCORS(origins []string) *CORS {
	c := &CORS{origins: map[string]bool{}}
	for _, o := range origins {
		if o = normaliseOrigin(o); o != "" {
			c.origins[o] = true
		}
	}
	return c
}

func normaliseOrigin(o string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(o)), "/")
}

// Allowed reports whether origin is in the list.
func (c *CORS) Allowed(origin string) bool {
	return c != nil && origin != "" && c.origins[normaliseOrigin(origin)]
}

func (c *CORS) enabled() bool { return c != nil && len(c.origins) > 0 }

// donorRoute reports whether path is one of the routes the donation page calls.
func donorRoute(path string) bool {
	return path == "/api/config" || path == "/api/charges" || strings.HasPrefix(path, "/api/charges/")
}

// Wrap adds the CORS headers to the donor routes and answers their preflight requests.
func (c *CORS) Wrap(next http.Handler) http.Handler {
	if !c.enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !donorRoute(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Origin")
		origin := r.Header.Get("Origin")
		allowed := c.Allowed(origin)
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			w.Header().Add("Vary", "Access-Control-Request-Method")
			w.Header().Add("Vary", "Access-Control-Request-Headers")
			if allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		next.ServeHTTP(w, r)
	})
}
