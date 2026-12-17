package httpserver

import (
	"net/http"
	"slices"
	"strings"

	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// originCheck refuses an unsafe request whose Origin header is present and is
// neither the request's own origin nor listed in cfg.AllowedOrigins. A missing
// Origin passes: browsers always send it on a cross-site write, and the other
// clients are not subject to cross-site request forgery. There is no CORS
// support; the admin SPA is served from the same origin as the API.
func originCheck(cfg config.Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unsafeMethod(r.Method) && !originAllowed(r, cfg) {
			httpx.Write(w, httpx.New(http.StatusForbidden, "cross-origin request refused"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func unsafeMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func originAllowed(r *http.Request, cfg config.Config) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) > 1 {
		return false
	}
	origin := strings.ToLower(values[0])
	if origin == "" || origin == "null" {
		return false
	}
	if origin == requestScheme(r, cfg.TrustProxy)+"://"+strings.ToLower(r.Host) {
		return true
	}
	return slices.Contains(cfg.AllowedOrigins, origin)
}

// requestScheme is "https" for a TLS connection. With trustProxy it also
// believes the last X-Forwarded-Proto value (the one our own proxy appended).
func requestScheme(r *http.Request, trustProxy bool) string {
	if r.TLS != nil {
		return "https"
	}
	if trustProxy {
		vals := r.Header.Values("X-Forwarded-Proto")
		if len(vals) > 0 {
			parts := strings.Split(vals[len(vals)-1], ",")
			switch p := strings.ToLower(strings.TrimSpace(parts[len(parts)-1])); p {
			case "http", "https":
				return p
			}
		}
	}
	return "http"
}
