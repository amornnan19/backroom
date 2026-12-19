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
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/categories"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/database"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/invitations"
	"github.com/amornnan19/backroom/apps/api/internal/logging"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/products"
	"github.com/amornnan19/backroom/apps/api/internal/roles"
	"github.com/amornnan19/backroom/apps/api/internal/staff"
	"github.com/amornnan19/backroom/apps/api/internal/stock"
	"github.com/amornnan19/backroom/apps/api/internal/suppliers"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/uploads"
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

	closePool        func()        // replaces pool.Close
	poolCloseTimeout time.Duration // replaces poolCloseTimeout
}

// poolCloseTimeout bounds how long shutdown waits for the database pool to
// close. pool.Close blocks until every acquired connection is released.
const poolCloseTimeout = 5 * time.Second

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

func serve(ctx context.Context, cfg config.Config, log *slog.Logger, h hooks) (err error) {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	closer := pool.Close
	if h.closePool != nil {
		closer = h.closePool
	}
	timeout := poolCloseTimeout
	if h.poolCloseTimeout > 0 {
		timeout = h.poolCloseTimeout
	}
	// Deferred, so the pool closes only after the server has stopped. A pool
	// that does not close in time means a connection is still held: fail the run
	// even if the HTTP shutdown was clean.
	defer func() {
		if !closeWithin(closer, timeout) {
			log.Warn("database pool close timed out", "timeout", timeout)
			if err == nil {
				err = errors.New("database pool close timed out")
			}
		}
	}()

	uploadRoutes, err := uploads.New(pool, log, cfg.UploadDir)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	mail := mailer.New(cfg.Mailer, log)
	authn := auth.New(pool, log, mail, auth.Options{
		CookieSecure: cfg.CookieSecure,
		TrustProxy:   cfg.TrustProxy,
		PublicURL:    cfg.PublicURL,
	})
	// Deferred after the pool's close (which therefore runs later): the auth
	// workers use the pool, and are stopped once the HTTP server is done.
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := authn.Close(cctx); err != nil {
			log.Warn("auth workers did not finish in time")
		}
	}()
	supplierRoutes := suppliers.New(pool, log)
	categoryRoutes := categories.New(pool, log)
	productRoutes := products.New(pool, log)
	stockRoutes := stock.New(pool, log)
	roleRoutes := roles.New(pool, log)
	staffRoutes := staff.New(pool, log)
	invitationRoutes := invitations.New(pool, log, authn, mail, cfg.PublicURL)
	guard := access.New(pool, log, authn, tenant.New(pool, log))
	srv, _ := httpserver.Build(cfg, log, pool, func(r *httpx.Router) {
		authn.Register(r)
		r = r.WithGuard(guard)
		supplierRoutes.Register(r)
		categoryRoutes.Register(r)
		productRoutes.Register(r)
		uploadRoutes.Register(r)
		stockRoutes.Register(r)
		roleRoutes.Register(r)
		staffRoutes.Register(r)
		invitationRoutes.Register(r)
	})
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

// closeWithin runs closer and reports whether it returned within timeout. On
// timeout the goroutine running closer is abandoned: the process is exiting.
func closeWithin(closer func(), timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		closer()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
