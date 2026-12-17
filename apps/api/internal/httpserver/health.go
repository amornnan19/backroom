package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

// Pinger reports whether the database answers.
type Pinger interface {
	Ping(ctx context.Context) error
}

const defaultPingTimeout = 2 * time.Second

func ping(r *http.Request, log *slog.Logger, db Pinger, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	if err := db.Ping(ctx); err != nil {
		level := slog.LevelWarn
		if r.Context().Err() != nil {
			level = slog.LevelDebug // the client went away; not a database problem
		}
		log.Log(r.Context(), level, "database ping failed", "error", err, "request_id", httpx.RequestID(r.Context()))
		return false
	}
	return true
}

type healthBody struct {
	Status   string `json:"status"`
	Database string `json:"database"`
}

func healthz(log *slog.Logger, db Pinger, timeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		database := "up"
		if !ping(r, log, db, timeout) {
			database = "down"
		}
		httpx.WriteJSON(w, http.StatusOK, healthBody{Status: "ok", Database: database})
	}
}

func readyz(log *slog.Logger, db Pinger, timeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !ping(r, log, db, timeout) {
			httpx.Write(w, httpx.New(http.StatusServiceUnavailable, "database unavailable"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	}
}
