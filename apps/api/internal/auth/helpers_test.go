package auth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	ownerEmail   = "owner@backroom.test"
	cashierEmail = "cashier.bkk@backroom.test"
	managerEmail = "manager.cnx@backroom.test"
	formerEmail  = "former@backroom.test" // inactive
	publicURL    = "https://admin.example.test"

	bkkBranch = "01940100-0000-7000-8000-000000000001"
	cnxBranch = "01940100-0000-7000-8000-000000000002"
)

// syncBuffer is a log sink that handlers and the mail goroutine can share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type sentMail struct{ to, link string }

// fakeMailer records what it is asked to send and can be made to fail.
type fakeMailer struct {
	inner mailer.Mailer
	sent  chan sentMail
	err   error

	panicNext atomic.Bool // the next call records the mail and then panics
	hold      atomic.Bool // calls record the mail and then wait until their context ends
}

func (f *fakeMailer) SendPasswordReset(ctx context.Context, to, link string) error {
	var err error
	if f.inner != nil {
		err = f.inner.SendPasswordReset(ctx, to, link)
	}
	f.sent <- sentMail{to, link}
	if f.hold.Load() {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.panicNext.CompareAndSwap(true, false) {
		panic("mailer exploded")
	}
	if f.err != nil {
		return f.err
	}
	return err
}

func (f *fakeMailer) SendInvitation(ctx context.Context, to, _, _, link string) error {
	f.sent <- sentMail{to, link}
	return nil
}

// expectMail waits for one mail.
func (f *fakeMailer) expectMail(t *testing.T) sentMail {
	t.Helper()
	select {
	case m := <-f.sent:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no mail was sent")
		return sentMail{}
	}
}

// expectNoMail fails if a mail arrives shortly after.
func (f *fakeMailer) expectNoMail(t *testing.T) {
	t.Helper()
	select {
	case m := <-f.sent:
		t.Fatalf("unexpected mail to %q", m.to)
	case <-time.After(150 * time.Millisecond):
	}
}

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	srv    *httptest.Server
	mail   *fakeMailer
	logs   *syncBuffer
	logger *slog.Logger
	h      *auth.Handler
}

type configT = config.Config

type envOption func(*config.Config, *auth.Options)

// newEnv builds a server on its own database and lets the test run in
// parallel with the others. Tests that compare timings use newSerialEnv.
func newEnv(t *testing.T, opts ...envOption) *env {
	t.Helper()
	t.Parallel()
	return newSerialEnv(t, opts...)
}

func newSerialEnv(t *testing.T, opts ...envOption) *env {
	t.Helper()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mail := &fakeMailer{sent: make(chan sentMail, 32)}
	cfg := config.Config{}
	ao := auth.Options{PublicURL: publicURL}
	for _, o := range opts {
		o(&cfg, &ao)
	}
	h := auth.New(pool, log, mail, ao)
	// Cleanups run last in, first out: the server stops, then the workers, then
	// (registered earlier, by testdb) the pool closes.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = h.Close(ctx)
	})
	srv := httptest.NewServer(httpserver.New(cfg, log, pool, h.Routes).Handler)
	t.Cleanup(srv.Close)
	return &env{t: t, pool: pool, srv: srv, mail: mail, logs: logs, logger: log, h: h}
}

type resp struct {
	status  int
	header  http.Header
	body    []byte
	cookies []*http.Cookie
}

func (r resp) json() map[string]any {
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		panic("response is not a JSON object: " + string(r.body))
	}
	return m
}

// data returns the "data" object of a success body.
func (r resp) data() map[string]any {
	d, _ := r.json()["data"].(map[string]any)
	return d
}

// fieldErrors returns errors[field] of a 422 body.
func (r resp) fieldErrors(field string) []any {
	errs, _ := r.json()["errors"].(map[string]any)
	list, _ := errs[field].([]any)
	return list
}

func (r resp) sessionCookie() *http.Cookie {
	for _, c := range r.cookies {
		if c.Name == auth.CookieName || c.Name == auth.SecureCookieName {
			return c
		}
	}
	return nil
}

// cookieValue is the session token set by the response, or "".
func (r resp) cookieValue() string {
	if c := r.sessionCookie(); c != nil {
		return c.Value
	}
	return ""
}

type reqOpt func(*http.Request)

func header(k, v string) reqOpt      { return func(r *http.Request) { r.Header.Set(k, v) } }
func withCookie(token string) reqOpt { return withNamedCookie(auth.CookieName, token) }
func withNamedCookie(name, token string) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: token}) }
}

// do sends a request. A non-nil body is sent as JSON; a string is sent as is.
func (e *env) do(method, path string, body any, opts ...reqOpt) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rd = strings.NewReader(s)
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				e.t.Fatal(err)
			}
			rd = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{status: res.StatusCode, header: res.Header, body: b, cookies: res.Cookies()}
}

func (e *env) login(email, password string, opts ...reqOpt) resp {
	e.t.Helper()
	return e.do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": password}, opts...)
}

// session is a signed-in client.
type session struct {
	e      *env
	token  string
	csrf   string
	resp   resp
	staff  string
	emailA string
}

// signIn logs in with the development password and fetches the CSRF token.
func (e *env) signIn(email string) *session {
	e.t.Helper()
	r := e.login(email, seed.DevPassword)
	if r.status != 200 || r.cookieValue() == "" {
		e.t.Fatalf("login as %s: %d %s", email, r.status, r.body)
	}
	s := &session{e: e, token: r.cookieValue(), resp: r, emailA: email}
	m := e.do("GET", "/api/v1/auth/me", nil, withCookie(s.token))
	if m.status != 200 {
		e.t.Fatalf("me: %d %s", m.status, m.body)
	}
	s.csrf, _ = m.data()["csrf_token"].(string)
	s.staff, _ = m.data()["id"].(string)
	if s.csrf == "" {
		e.t.Fatal("me returned no csrf_token")
	}
	return s
}

// do sends a request with the session cookie and, for unsafe methods, the
// CSRF header.
func (s *session) do(method, path string, body any, opts ...reqOpt) resp {
	s.e.t.Helper()
	all := []reqOpt{withCookie(s.token)}
	if method != "GET" {
		all = append(all, header("X-CSRF-Token", s.csrf))
	}
	return s.e.do(method, path, body, append(all, opts...)...)
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) staffID(email string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `select id from staff where email = $1`, email).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) failures(key string) (int, bool) {
	e.t.Helper()
	var n int
	err := e.pool.QueryRow(context.Background(), `select failures from login_throttle where key = $1`, key).Scan(&n)
	if err != nil {
		return 0, false
	}
	return n, true
}

func sha(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

// sameAnswer fails unless a and b are the same response, ignoring the headers
// that differ per request.
func sameAnswer(t *testing.T, what string, a, b resp) {
	t.Helper()
	if a.status != b.status || !bytes.Equal(a.body, b.body) {
		t.Errorf("%s: %d %s differs from %d %s", what, a.status, a.body, b.status, b.body)
	}
	strip := func(h http.Header) map[string]string {
		out := map[string]string{}
		for k, v := range h {
			if k == "Date" || k == "X-Request-Id" {
				continue
			}
			out[k] = strings.Join(v, ",")
		}
		return out
	}
	ha, hb := strip(a.header), strip(b.header)
	if len(ha) != len(hb) {
		t.Errorf("%s: headers differ: %v vs %v", what, ha, hb)
		return
	}
	for k, v := range ha {
		if hb[k] != v {
			t.Errorf("%s: header %s differs: %q vs %q", what, k, v, hb[k])
		}
	}
}

var errMail = errors.New("smtp is down")

// weakHash is a valid hash of pw made with parameters weaker than production.
func weakHash(t *testing.T, pw string) string {
	t.Helper()
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(pw), salt, 1, 1024, 1, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=1024,t=1,p=1$%s$%s", enc.EncodeToString(salt), enc.EncodeToString(key))
}
