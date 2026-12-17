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
	mux := http.NewServeMux()
	mux.Handle("/healthz", getOrHead(healthz(log, db, pingTimeout)))
	mux.Handle("/readyz", getOrHead(readyz(log, db, pingTimeout)))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Write(w, httpx.NotFound())
	})

	if extra != nil {
		extra(mux)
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
	}
}

// getOrHead answers any other method with 405 in the error shape. The method
// is checked here rather than in the mux pattern because the catch-all "/"
// route would turn a wrong method into a 404.
func getOrHead(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpx.Write(w, httpx.MethodNotAllowed())
			return
		}
		next.ServeHTTP(w, r)
	})
}
