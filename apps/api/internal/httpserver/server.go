// Package httpserver wires the HTTP routes and middleware.
package httpserver

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// New builds the HTTP server. Chain, outermost first: request id, access log,
// recoverer, origin check. The access log wraps the recoverer so a recovered
// panic is logged as a 500. register adds the application routes to the mux;
// it may be nil.
func New(cfg config.Config, log *slog.Logger, db Pinger, register func(mux *http.ServeMux)) *http.Server {
	return newServer(cfg, log, db, defaultPingTimeout, register)
}

func newServer(cfg config.Config, log *slog.Logger, db Pinger, pingTimeout time.Duration, extra func(*http.ServeMux)) *http.Server {
	srv, _ := build(cfg, log, db, pingTimeout, func(r *httpx.Router) {
		if extra != nil {
			extra(r.Mux())
		}
	})
	return srv
}

// Build is New for routes registered through an httpx.Router. It also returns
// every route the server answers, the health endpoints included, so a test
// can compare them with the OpenAPI document.
func Build(cfg config.Config, log *slog.Logger, db Pinger, register func(*httpx.Router)) (*http.Server, []httpx.Route) {
	return build(cfg, log, db, defaultPingTimeout, register)
}

func build(cfg config.Config, log *slog.Logger, db Pinger, pingTimeout time.Duration, register func(*httpx.Router)) (*http.Server, []httpx.Route) {
	mux := http.NewServeMux()
	router := httpx.NewRouter(mux)
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		router.Handle(m, "/healthz", httpx.Public("liveness probe"), healthz(log, db, pingTimeout))
		router.Handle(m, "/readyz", httpx.Public("readiness probe"), readyz(log, db, pingTimeout))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Write(w, httpx.NotFound())
	})

	if register != nil {
		register(router)
	}

	var h http.Handler = mux
	h = originCheck(cfg, h)
	h = recoverer(log, h)
	h = accessLog(log, h)
	h = requestID(h)

	return &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}, router.Routes()
}
