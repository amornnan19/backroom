// Package auth implements staff authentication: login, logout, the session
// cookie, CSRF protection, login throttling, password change and reset, and
// the /auth/me and /auth/permissions endpoints.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
)

const (
	basePath = "/api/v1/auth"

	absoluteLifetime = 7 * 24 * time.Hour
	idleTimeout      = 12 * time.Hour
	touchInterval    = time.Minute
	resetLifetime    = time.Hour

	maxEmailBytes = 254
	maxUserAgent  = 512

	forgotQueueSize = 64
	forgotWorkers   = 2
	forgotJobTime   = 15 * time.Second

	// busyRetryAfter is the Retry-After of the 503 sent when no hashing slot
	// became free in time.
	busyRetryAfter = 5 * time.Second
)

// cleanupInterval is how often the handler deletes stale throttle rows;
// tests shorten it.
var cleanupInterval = 5 * time.Minute

// Options are the settings the handlers need from the configuration.
type Options struct {
	CookieSecure bool
	TrustProxy   bool
	// PublicURL is the SPA address used in reset links, without a trailing slash.
	PublicURL string
}

// Handler serves the authentication endpoints and provides the session
// middleware.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	mail mailer.Mailer
	opts Options

	// Password reset requests are answered at once and carried out by workers,
	// so the reply does not depend on whether the account exists.
	jobs    chan forgotJob
	workers sync.WaitGroup
	mu      sync.RWMutex // guards closed and sends on jobs
	closed  bool
	pending atomic.Int64                  // queued or running reset jobs
	gate    atomic.Pointer[chan struct{}] // test hook: workers wait on it before each job

	// ctx is the parent of every background context (reset jobs, throttle
	// cleanup). Close cancels it when its own context ends, so a worker cannot
	// keep a pool connection after Close has given up.
	ctx      context.Context
	cancel   context.CancelFunc
	tickStop chan struct{} // closed by Close: the cleanup ticker stops
}

// New returns the handler and starts its background workers and the throttle
// cleanup ticker; call Close once the HTTP server has stopped. pool, log and
// mail must not be nil.
func New(pool *pgxpool.Pool, log *slog.Logger, mail mailer.Mailer, opts Options) *Handler {
	password.PrepareDummy()
	ctx, cancel := context.WithCancel(context.Background())
	h := &Handler{
		pool: pool, log: log, mail: mail, opts: opts, jobs: make(chan forgotJob, forgotQueueSize),
		ctx: ctx, cancel: cancel, tickStop: make(chan struct{}),
	}
	for range forgotWorkers {
		h.workers.Add(1)
		go h.worker()
	}
	h.workers.Add(1)
	go h.cleanupLoop(cleanupInterval)
	return h
}

// Close stops the cleanup ticker, stops accepting reset requests and waits for
// the queued ones to finish, until ctx ends; then it cancels what is still
// running, so no worker holds a pool connection after Close returns. A request
// that arrives later is dropped silently.
func (h *Handler) Close(ctx context.Context) error {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		close(h.jobs)
		close(h.tickStop)
	}
	h.mu.Unlock()
	done := make(chan struct{})
	go func() { h.workers.Wait(); close(done) }()
	select {
	case <-done:
		h.cancel()
		return nil
	case <-ctx.Done():
		h.cancel()
		return ctx.Err()
	}
}

// cookieName is the session cookie's name. A Secure cookie gets the __Host-
// prefix, which makes the browser refuse one that was set without Secure or by
// a sibling domain; over plain http (development) the prefix cannot be used.
func (h *Handler) cookieName() string {
	if h.opts.CookieSecure {
		return SecureCookieName
	}
	return CookieName
}

// Routes adds the /api/v1/auth routes to mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	route(mux, "/login", map[string]http.Handler{
		http.MethodPost: h.handle(h.login),
	})
	route(mux, "/logout", map[string]http.Handler{
		http.MethodPost: h.handle(h.logout),
	})
	route(mux, "/me", map[string]http.Handler{
		http.MethodGet:   h.authed(h.me),
		http.MethodPatch: h.authed(h.updateMe),
	})
	route(mux, "/permissions", map[string]http.Handler{
		http.MethodGet: h.authed(h.permissions),
	})
	route(mux, "/password", map[string]http.Handler{
		http.MethodPost: h.authed(h.changePassword),
	})
	route(mux, "/password/forgot", map[string]http.Handler{
		http.MethodPost: h.handle(h.forgotPassword),
	})
	route(mux, "/password/reset", map[string]http.Handler{
		http.MethodPost: h.handle(h.resetPassword),
	})
}

// handle is httpx.Handle with one addition: a password computation that found
// no free slot in time (password.ErrBusy) is the 503 `server busy`.
func (h *Handler) handle(fn httpx.HandlerFunc) http.Handler {
	return httpx.Handle(h.log, func(w http.ResponseWriter, r *http.Request) error {
		err := fn(w, r)
		if errors.Is(err, password.ErrBusy) {
			return httpx.ServiceUnavailable(busyRetryAfter)
		}
		return err
	})
}

// authed is Authenticated around a handler that returns errors.
func (h *Handler) authed(fn httpx.HandlerFunc) http.Handler {
	return h.Authenticated(h.handle(fn))
}

// route registers path under basePath. The method is checked here, not in the
// mux pattern: the catch-all "/" route would turn a wrong method into a 404
// instead of a 405. Responses are never cacheable: they carry session state.
func route(mux *http.ServeMux, path string, methods map[string]http.Handler) {
	allow := make([]string, 0, len(methods))
	for m := range methods {
		allow = append(allow, m)
	}
	slices.Sort(allow)
	allowHeader := strings.Join(allow, ", ")
	mux.Handle(basePath+path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next, ok := methods[r.Method]
		if !ok {
			w.Header().Set("Allow", allowHeader)
			httpx.Write(w, httpx.MethodNotAllowed())
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// tx runs fn in one transaction. An error from fn rolls back and is returned
// unchanged, so an *httpx.Error keeps its status.
func (h *Handler) tx(ctx context.Context, fn func(q *dbgen.Queries) error) error {
	return pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error { return fn(dbgen.New(tx)) })
}

// newToken returns 32 random bytes as base64url, and the SHA-256 that is
// stored instead of it.
func newToken() (raw string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, hashToken(raw), nil
}

func hashToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

// tokenShape reports whether s could be a token made by newToken: 43 base64url
// characters. Anything else is refused without a database lookup.
func tokenShape(s string) bool {
	if len(s) != 43 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

func newCSRFToken() (string, error) {
	raw, _, err := newToken()
	return raw, err
}

// userAgent returns the client's User-Agent made safe to store: valid UTF-8,
// no NUL, at most maxUserAgent bytes. It is stored, never logged.
func userAgent(r *http.Request) pgtype.Text {
	ua := strings.ReplaceAll(r.UserAgent(), "\x00", "")
	if len(ua) > maxUserAgent {
		ua = ua[:maxUserAgent]
	}
	ua = strings.ToValidUTF8(ua, "")
	if ua == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: ua, Valid: true}
}

func clientIP(r *http.Request, trustProxy bool) *netip.Addr {
	a, err := netip.ParseAddr(ClientAddr(r, trustProxy))
	if err != nil {
		return nil
	}
	return &a
}
