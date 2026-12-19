package staff_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/roles"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/staff"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// The seeded branches and roles.
const (
	bkk = "01940100-0000-7000-8000-000000000001"
	cnx = "01940100-0000-7000-8000-000000000002"

	ownerRole   = "01940200-0000-7000-8000-000000000001"
	managerRole = "01940200-0000-7000-8000-000000000002"
	cashierRole = "01940200-0000-7000-8000-000000000003"

	ownerStaff = "01940300-0000-7000-8000-000000000001"

	missing = "01940200-0000-7000-8000-0000000000ff"
)

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	srv  *httptest.Server
	n    atomic.Int64
}

// newEnv serves the real router over a seeded throwaway database.
func newEnv(t *testing.T, tweak ...func(*pgxpool.Config)) *env {
	t.Helper()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if len(tweak) > 0 {
		// A second pool on the same database with the tweak applied (a tracer).
		cfg := pool.Config()
		for _, f := range tweak {
			f(cfg)
		}
		pool2, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool2.Close)
		pool = pool2
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	authn := auth.New(pool, log, mailer.None{Logger: log}, auth.Options{PublicURL: "http://localhost:5173"})
	t.Cleanup(func() { _ = authn.Close(context.Background()) })
	srv, _ := httpserver.Build(config.Config{}, log, pool, func(r *httpx.Router) {
		authn.Register(r)
		r = r.WithGuard(access.New(pool, log, authn, tenant.New(pool, log)))
		roles.New(pool, log).Register(r)
		staff.New(pool, log).Register(r)
	})
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	return &env{t: t, pool: pool, srv: ts}
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

// role inserts a role holding perms and returns its id.
func (e *env) role(name string, perms ...string) string {
	e.t.Helper()
	id := uuid.NewString()
	if perms == nil {
		perms = []string{}
	}
	e.exec(`insert into roles (id, name, permissions) values ($1, $2, $3)`, id, name, perms)
	return id
}

// staff inserts an active staff member with the seeded development password
// and assigns each role in its branch ({branch: role}). It returns who they are.
func (e *env) staff(assignments map[string]string) *user {
	e.t.Helper()
	id := uuid.NewString()
	email := fmt.Sprintf("test%d@backroom.test", e.n.Add(1))
	e.exec(`insert into staff (id, email, name, password_hash) select $1, $2, 'Test', password_hash from staff where email = 'owner@backroom.test'`, id, email)
	for branch, role := range assignments {
		e.assign(id, branch, role)
	}
	return &user{e: e, id: id, email: email}
}

func (e *env) assign(staff, branch, role string) {
	e.t.Helper()
	e.exec(`insert into staff_branches (id, staff_id, branch_id, role_id) values (gen_random_uuid(), $1, $2, $3)`, staff, branch, role)
}

// setPermissions replaces what a role grants.
func (e *env) setPermissions(role string, perms ...string) {
	e.t.Helper()
	if perms == nil {
		perms = []string{}
	}
	e.exec(`update roles set permissions = $2, version = version + 1 where id = $1`, role, perms)
}

func (e *env) permissionsOf(role string) []string {
	e.t.Helper()
	var perms []string
	if err := e.pool.QueryRow(context.Background(), `select permissions from roles where id = $1`, role).Scan(&perms); err != nil {
		e.t.Fatal(err)
	}
	return perms
}

func (e *env) versionOf(role string) int {
	e.t.Helper()
	var v int
	if err := e.pool.QueryRow(context.Background(), `select version from roles where id = $1`, role).Scan(&v); err != nil {
		e.t.Fatal(err)
	}
	return v
}

type user struct {
	e            *env
	id, email    string
	cookie, csrf string
}

// owner signs in the seeded owner.
func (e *env) owner() *user {
	e.t.Helper()
	return (&user{e: e, id: ownerStaff, email: "owner@backroom.test"}).signIn()
}

func (u *user) signIn() *user {
	u.e.t.Helper()
	res := u.send(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": u.email, "password": seed.DevPassword}, nil)
	if res.status != 200 {
		u.e.t.Fatalf("login %s: %d %s", u.email, res.status, res.body)
	}
	for _, c := range res.cookies {
		if c.Name == auth.CookieName {
			u.cookie = c.Value
		}
	}
	me := u.send(http.MethodGet, "/api/v1/auth/me", nil, nil)
	data, _ := me.json()["data"].(map[string]any)
	u.csrf, _ = data["csrf_token"].(string)
	if u.cookie == "" || u.csrf == "" {
		u.e.t.Fatal("sign-in gave no session or csrf token")
	}
	return u
}

// login makes the staff member and signs them in.
func (e *env) login(assignments map[string]string) *user {
	e.t.Helper()
	return e.staff(assignments).signIn()
}

type resp struct {
	status  int
	body    []byte
	cookies []*http.Cookie
}

func (r resp) json() map[string]any {
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		return nil
	}
	return m
}

func (r resp) data() map[string]any {
	d, _ := r.json()["data"].(map[string]any)
	return d
}

func (r resp) rows() []any {
	d, _ := r.json()["data"].([]any)
	return d
}

func (r resp) fieldErrors(field string) []any {
	errs, _ := r.json()["errors"].(map[string]any)
	list, _ := errs[field].([]any)
	return list
}

func (r resp) message() string {
	m, _ := r.json()["message"].(string)
	return m
}

// perms returns the data.permissions of a role response.
func (r resp) perms() []string {
	var out []string
	list, _ := r.data()["permissions"].([]any)
	for _, p := range list {
		out = append(out, p.(string))
	}
	return out
}

// send sends one request as this user (before sign-in: anonymous). Unsafe
// methods carry the CSRF token. A string or []byte body is sent as is,
// anything else as JSON.
func (u *user) send(method, path string, body any, headers map[string]string) resp {
	u.e.t.Helper()
	var payload []byte
	switch b := body.(type) {
	case nil:
	case string:
		payload = []byte(b)
	case []byte:
		payload = b
	default:
		var err error
		if payload, err = json.Marshal(b); err != nil {
			u.e.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, u.e.srv.URL+path, bytes.NewReader(payload))
	if err != nil {
		u.e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if u.cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: u.cookie})
	}
	if u.csrf != "" && method != http.MethodGet {
		req.Header.Set("X-CSRF-Token", u.csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		u.e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		u.e.t.Fatal(err)
	}
	return resp{status: res.StatusCode, body: b, cookies: res.Cookies()}
}

func (u *user) get(path string) resp { return u.send(http.MethodGet, path, nil, nil) }

func (u *user) in(branch string) map[string]string { return map[string]string{"X-Branch-Id": branch} }

func wantStatus(t *testing.T, label string, r resp, want int) {
	t.Helper()
	if r.status != want {
		t.Fatalf("%s: status %d, want %d (body: %.200s)", label, r.status, want, r.body)
	}
}

func wantField(t *testing.T, label string, r resp, field, message string) {
	t.Helper()
	wantStatus(t, label, r, 422)
	got := r.fieldErrors(field)
	if len(got) != 1 || got[0] != message {
		t.Fatalf("%s: errors[%s] = %v, want [%q]", label, field, got, message)
	}
}
