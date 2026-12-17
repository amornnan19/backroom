// Command api runs the back office HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/database"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/logging"
)

func main() {
	if err := run(context.Background(), os.Getenv, os.Stderr); err != nil {
		// Errors after the logger exists were already logged through it.
		var logged loggedError
		if !errors.As(err, &logged) {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		os.Exit(1)
	}
}

// loggedError marks an error that run has already reported through the logger.
type loggedError struct{ err error }

func (e loggedError) Error() string { return e.err.Error() }
func (e loggedError) Unwrap() error { return e.err }

// hooks is test plumbing; the zero value is what production uses.
type hooks struct {
	ready func(addr string)               // called once the listener is bound
	wrap  func(http.Handler) http.Handler // wraps the server handler
}

func run(ctx context.Context, getenv func(string) string, stderr io.Writer) error {
	return runWith(ctx, getenv, stderr, hooks{})
}

func runWith(ctx context.Context, getenv func(string) string, stderr io.Writer, h hooks) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	log := logging.New(stderr, cfg.Env, cfg.LogLevel)
	if err := serve(ctx, cfg, log, h); err != nil {
		log.Error("fatal", "error", err)
		return loggedError{err}
	}
	return nil
}

func serve(ctx context.Context, cfg config.Config, log *slog.Logger, h hooks) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	// Deferred, so the pool closes only after the server has stopped.
	defer pool.Close()

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	srv := httpserver.New(cfg, log, pool)
	srv.BaseContext = func(net.Listener) context.Context { return baseCtx }
	if h.wrap != nil {
		srv.Handler = h.wrap(srv.Handler)
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String(), "env", cfg.Env)
	if h.ready != nil {
		h.ready(ln.Addr().String())
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	stop() // a second signal now terminates the process normally

	log.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		cancelBase() // cancel the contexts of requests still in flight
		_ = srv.Close()
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}
