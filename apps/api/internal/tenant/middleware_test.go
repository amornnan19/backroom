package tenant_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	bkk = "01940100-0000-7000-8000-000000000001"
	cnx = "01940100-0000-7000-8000-000000000002"

	ownerEmail   = "owner@backroom.test"       // both branches
	cashierEmail = "cashier.bkk@backroom.test" // BKK only
	managerEmail = "manager.cnx@backroom.test" // CNX only

	// the roles the seed gives them
	ownerRole = "01940200-0000-7000-8000-000000000001"
	cashRole  = "01940200-0000-7000-8000-000000000003"
)

// syncBuffer is a log sink the server's goroutines can share with the test.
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

// branchQueries counts the statements the server sent that read staff_branches
// (the branch check; sign-in does not read it).
type branchQueries struct{ n atomic.Int64 }

func (c *branchQueries) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.Contains(d.SQL, "staff_branches") {
		c.n.Add(1)
	}
	return ctx
}
func (c *branchQueries) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type env struct {
	t       *testing.T
	pool    *pgxpool.Pool // for the test's own statements, untraced
	srv     *httptest.Server
	logs    *syncBuffer
	queries *branchQueries
}

// newEnv serves the auth routes and two tenant routes on a seeded database:
// GET /probe, which reports the Scope the handler received, and POST /probe.
func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	counter := &branchQueries{}
	cfg := pool.Config().Copy()
	cfg.ConnConfig.Tracer = counter
	traced, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)

	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	authn := auth.New(traced, log, mailer.None{Logger: log}, auth.Options{PublicURL: "http://localhost:5173"})
	t.Cleanup(func() { _ = authn.Close(context.Background()) })
	tn := tenant.New(traced, log)
	probe := httpx.Handle(log, func(w http.ResponseWriter, r *http.Request) error {
		s, ok := tenant.FromContext(r.Context())
		if !ok {
			return httpx.Internal(nil)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
			"branch_id": s.BranchID(), "role_id": s.RoleID(), "valid": s.Valid(),
		}})
		return nil
	})
	srv, _ := httpserver.Build(config.Config{}, log, traced, func(r *httpx.Router) {
		authn.Register(r)
		tr := r.WithGuard(access.New(pool, log, authn, tn))
		tr.HandleTenant(http.MethodGet, "/probe", httpx.Require("stock:list"), probe)
		tr.HandleTenant(http.MethodPost, "/probe", httpx.Require("stock:list"), probe)
	})
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	return &env{t: t, pool: pool, srv: ts, logs: logs, queries: counter}
}

type resp struct {
	status int
	body   []byte
}

func (r resp) data() map[string]any {
	var m struct{ Data map[string]any }
	_ = json.Unmarshal(r.body, &m)
	return m.Data
}

func (r resp) message() string {
	var m struct{ Message string }
	_ = json.Unmarshal(r.body, &m)
	return m.Message
}

type session struct {
	e            *env
	token, csrf  string
	extraHeaders http.Header
}

func (e *env) send(method, path string, body any, mod func(*http.Request)) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if mod != nil {
		mod(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{status: res.StatusCode, body: b}
}

func (e *env) signIn(email string) *session {
	e.t.Helper()
	var token string
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/login", strings.NewReader(`{"email":"`+email+`","password":"`+seed.DevPassword+`"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName {
			token = c.Value
		}
	}
	if res.StatusCode != 200 || token == "" {
		e.t.Fatalf("sign in as %s: %d", email, res.StatusCode)
	}
	s := &session{e: e, token: token}
	me := e.send("GET", "/api/v1/auth/me", nil, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token}) })
	s.csrf, _ = me.data()["csrf_token"].(string)
	if s.csrf == "" {
		e.t.Fatal("no csrf token")
	}
	return s
}

// do sends a request as the session; branch values are sent as X-Branch-Id
// headers, one header each.
func (s *session) do(method, path string, csrf bool, branch ...string) resp {
	s.e.t.Helper()
	return s.e.send(method, path, nil, func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: s.token})
		if csrf {
			r.Header.Set("X-CSRF-Token", s.csrf)
		}
		for _, b := range branch {
			r.Header.Add("X-Branch-Id", b)
		}
	})
}

func TestHeaderIsRefusedBeforeAnySQL(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)
	cases := map[string]struct {
		branch  []string
		message string
	}{
		"missing":          {nil, "X-Branch-Id header is required"},
		"empty":            {[]string{""}, "X-Branch-Id header is required"},
		"malformed":        {[]string{"not-a-uuid"}, "X-Branch-Id header is not valid"},
		"braces":           {[]string{"{" + bkk + "}"}, "X-Branch-Id header is not valid"},
		"no dashes":        {[]string{strings.ReplaceAll(bkk, "-", "")}, "X-Branch-Id header is not valid"},
		"urn prefix":       {[]string{"urn:uuid:" + bkk}, "X-Branch-Id header is not valid"},
		"twice":            {[]string{bkk, bkk}, "X-Branch-Id header is not valid"},
		"valid then empty": {[]string{bkk, ""}, "X-Branch-Id header is not valid"},
	}
	for name, c := range cases {
		before := e.queries.n.Load()
		r := s.do("GET", "/probe", false, c.branch...)
		if r.status != 400 || r.message() != c.message {
			t.Errorf("%s: %d %s, want 400 %q", name, r.status, r.body, c.message)
		}
		if n := e.queries.n.Load() - before; n != 0 {
			t.Errorf("%s: %d branch queries ran before the header was refused", name, n)
		}
	}
}

func TestBranchIsCheckedOnEveryRequest(t *testing.T) {
	e := newEnv(t)
	owner := e.signIn(ownerEmail)
	cashier := e.signIn(cashierEmail)

	// Assigned: the handler runs with the branch and the role of that branch.
	before := e.queries.n.Load()
	r := cashier.do("GET", "/probe", false, bkk)
	if r.status != 200 || r.data()["branch_id"] != bkk || r.data()["role_id"] != cashRole || r.data()["valid"] != true {
		t.Fatalf("assigned: %d %s", r.status, r.body)
	}
	if n := e.queries.n.Load() - before; n != 1 {
		t.Errorf("one request ran %d branch queries, want 1", n)
	}
	if r := owner.do("GET", "/probe", false, cnx); r.status != 200 || r.data()["role_id"] != ownerRole {
		t.Fatalf("owner in the second branch: %d %s", r.status, r.body)
	}

	// Three different reasons, one answer.
	e.exec(`update branches set is_active = false where id = $1`, cnx)
	unknown := owner.do("GET", "/probe", false, "01940100-0000-7000-8000-0000000000ff")
	inactive := owner.do("GET", "/probe", false, cnx)
	elsewhere := cashier.do("GET", "/probe", false, cnx) // assigned to another staff member only (and inactive now)
	e.exec(`update branches set is_active = true where id = $1`, cnx)
	elsewhere2 := cashier.do("GET", "/probe", false, cnx) // active again, still not assigned to the cashier
	for name, r := range map[string]resp{"unknown": unknown, "inactive": inactive, "elsewhere": elsewhere, "elsewhere, active": elsewhere2} {
		if r.status != 403 || r.message() != "no access to this branch" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
		if !bytes.Equal(r.body, unknown.body) {
			t.Errorf("%s: body %s differs from %s", name, r.body, unknown.body)
		}
	}

	// The assignment is read on every request, with the same session.
	if r := cashier.do("GET", "/probe", false, bkk); r.status != 200 {
		t.Fatalf("before removal: %d", r.status)
	}
	e.exec(`delete from staff_branches where staff_id = (select id from staff where email = $1) and branch_id = $2`, cashierEmail, bkk)
	if r := cashier.do("GET", "/probe", false, bkk); r.status != 403 {
		t.Errorf("after the assignment was removed: %d %s, want 403", r.status, r.body)
	}
}

func TestOrderIsSessionThenCSRFThenBranch(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(ownerEmail)

	before := e.queries.n.Load()
	r := e.send("GET", "/probe", nil, func(r *http.Request) { r.Header.Set("X-Branch-Id", bkk) })
	if r.status != 401 {
		t.Errorf("no session: %d %s", r.status, r.body)
	}
	// An unsafe request without the CSRF token is refused as such, even with
	// no branch header at all: the branch is not looked at yet.
	r = s.do("POST", "/probe", false)
	if r.status != 403 || r.message() != "invalid csrf token" {
		t.Errorf("no csrf, no branch: %d %s", r.status, r.body)
	}
	r = s.do("POST", "/probe", false, cnx+"x")
	if r.status != 403 || r.message() != "invalid csrf token" {
		t.Errorf("no csrf, bad branch: %d %s", r.status, r.body)
	}
	if n := e.queries.n.Load() - before; n != 0 {
		t.Errorf("%d branch queries ran for a request refused before the branch check", n)
	}
	if r := s.do("POST", "/probe", true); r.status != 400 {
		t.Errorf("csrf ok, no branch: %d %s", r.status, r.body)
	}
	if r := s.do("POST", "/probe", true, bkk); r.status != 200 {
		t.Errorf("csrf ok, branch ok: %d %s", r.status, r.body)
	}
}

func TestScopedWithoutAnIdentityIsA500(t *testing.T) {
	called := false
	h := tenant.New(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Scoped(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Branch-Id", bkk)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 500 || called {
		t.Errorf("status %d, handler called %v: want 500 and not called", rec.Code, called)
	}
	if strings.Contains(rec.Body.String(), "Authenticated") {
		t.Errorf("the cause leaked: %s", rec.Body)
	}
}

func TestAccessLogCarriesTheBranchOfATenantRoute(t *testing.T) {
	e := newEnv(t)
	s := e.signIn(cashierEmail)
	s.do("GET", "/probe", false, bkk)
	s.do("GET", "/probe", false, cnx)
	s.do("GET", "/probe", false, "garbage-value-1")
	out := e.logs.String()
	if n := strings.Count(out, "branch_id="+bkk); n != 1 {
		t.Errorf("branch_id of the accepted request appears %d times, want 1:\n%s", n, out)
	}
	if strings.Contains(out, "branch_id="+cnx) || strings.Contains(out, "garbage-value-1") {
		t.Errorf("a refused header reached the log:\n%s", out)
	}
}

func TestWithoutWithGuardAnythingPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("HandleTenant on a Router without WithGuard did not panic")
		}
	}()
	httpx.NewRouter(http.NewServeMux()).HandleTenant("GET", "/x", httpx.Require("stock:list"), http.NotFoundHandler())
}

func TestRoutesRecordWhetherTheyAreTenantScoped(t *testing.T) {
	r := httpx.NewRouter(http.NewServeMux())
	tr := r.WithGuard(passGuard{})
	r.Handle("GET", "/global", httpx.Public("test"), http.NotFoundHandler())
	tr.HandleTenant("GET", "/scoped", httpx.Require("stock:list"), http.NotFoundHandler())
	got := map[string]bool{}
	for _, route := range r.Routes() {
		got[route.Path] = route.Tenant
	}
	if len(got) != 2 || got["/global"] || !got["/scoped"] {
		t.Errorf("routes = %v", got)
	}
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

// passGuard is a Guard that guards nothing, for tests of the route table.
type passGuard struct{}

func (passGuard) Global([]string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return h }
}
func (passGuard) Tenant([]string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return h }
}
func (passGuard) InPathBranch(string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return h }
}
