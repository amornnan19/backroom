package categories_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/categories"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// The seeded tree, positions among siblings in brackets:
//
//	Clothing [0]
//	  Tops [0]
//	    T-Shirts [0]
//	  Bottoms [1]
//	Accessories [1]
//	  Bags [0]
//	  Hats [1]
//
// Every category but Clothing has one product.
const (
	clothing    = "01940500-0000-7000-8000-000000000001"
	tops        = "01940500-0000-7000-8000-000000000002"
	tshirts     = "01940500-0000-7000-8000-000000000003"
	bottoms     = "01940500-0000-7000-8000-000000000004"
	accessories = "01940500-0000-7000-8000-000000000005"
	bags        = "01940500-0000-7000-8000-000000000006"
	hats        = "01940500-0000-7000-8000-000000000007"

	missingID = "01940500-0000-7000-8000-0000000000ff"
	base      = "/api/v1/categories"
)

const (
	msgDepth = "would nest categories more than 4 levels deep"
	msgCycle = "cannot be the category itself or one of its descendants"
)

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

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	srv    *httptest.Server
	logs   *syncBuffer
	cookie string
	csrf   string
	// treeLimit, when above 0, lowers the guard of the tree endpoint.
	treeLimit int
}

// newEnv serves the real router over a seeded throwaway database and signs
// the owner in.
func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWithTreeLimit(t, 0)
}

// newEnvWithTreeLimit is newEnv with the tree endpoint's size guard lowered to
// limit categories (0 keeps the real one).
func newEnvWithTreeLimit(t *testing.T, limit int) *env {
	t.Helper()
	t.Parallel()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	e := &env{t: t, pool: pool, logs: &syncBuffer{}, treeLimit: limit}
	e.srv = e.serve(pool)
	e.signIn()
	return e
}

// serve builds the server on pool, as cmd/api wires it.
func (e *env) serve(pool *pgxpool.Pool) *httptest.Server {
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	authn := auth.New(pool, log, mailer.None{Logger: log}, auth.Options{PublicURL: "http://localhost:5173"})
	e.t.Cleanup(func() { _ = authn.Close(context.Background()) })
	cat := categories.New(pool, log)
	if e.treeLimit > 0 {
		cat.SetMaxCategories(e.treeLimit)
	}
	srv, _ := httpserver.Build(config.Config{}, log, pool, func(r *httpx.Router) {
		authn.Register(r)
		cat.Register(r.WithGuard(access.New(pool, log, authn, tenant.New(pool, log))))
	})
	ts := httptest.NewServer(srv.Handler)
	e.t.Cleanup(ts.Close)
	return ts
}

func (e *env) signIn() {
	e.t.Helper()
	res := e.send(e.srv, http.MethodPost, "/api/v1/auth/login", `{"email":"owner@backroom.test","password":"`+seed.DevPassword+`"}`, nil)
	if res.status != 200 {
		e.t.Fatalf("login: %d %s", res.status, res.body)
	}
	for _, c := range res.cookies {
		if c.Name == auth.CookieName {
			e.cookie = c.Value
		}
	}
	res = e.send(e.srv, http.MethodGet, "/api/v1/auth/me", nil, map[string]string{"Cookie": auth.CookieName + "=" + e.cookie})
	data, _ := res.json()["data"].(map[string]any)
	e.csrf, _ = data["csrf_token"].(string)
	if e.cookie == "" || e.csrf == "" {
		e.t.Fatal("sign-in gave no session or csrf token")
	}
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

// send sends one request; a string or []byte body is sent as is, anything else
// as JSON.
func (e *env) send(srv *httptest.Server, method, path string, body any, headers map[string]string) resp {
	e.t.Helper()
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
			e.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(payload))
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp{status: res.StatusCode, header: res.Header, body: out, cookies: res.Cookies()}
}

// do sends a request as the signed-in owner, with the CSRF token.
func (e *env) do(method, path string, body any) resp {
	e.t.Helper()
	return e.send(e.srv, method, path, body, map[string]string{
		"Cookie":       auth.CookieName + "=" + e.cookie,
		"X-CSRF-Token": e.csrf,
	})
}

func (e *env) get(path string) resp { e.t.Helper(); return e.do(http.MethodGet, path, nil) }

func names(rows []any) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i], _ = r.(map[string]any)["name"].(string)
	}
	return out
}

func equal(a, b []string) bool { return strings.Join(a, "|") == strings.Join(b, "|") }

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func query(params map[string]string) string {
	v := url.Values{}
	for k, val := range params {
		v.Set(k, val)
	}
	return base + "?" + v.Encode()
}

// ----- helpers for the tree -----

// valid fails the test unless the tree holds its invariants: every sibling
// list is numbered 0, 1, 2 ... without a gap or a repeat, every category can be
// reached from a root (so there is no cycle), and none is deeper than 4.
func (e *env) valid() {
	e.t.Helper()
	if n := e.count(`select count(*) from (
		select parent_id from categories group by parent_id
		having min(position) <> 0 or max(position) <> count(*) - 1 or count(distinct position) <> count(*)) bad`); n != 0 {
		e.t.Errorf("%d sibling lists are not contiguous from 0", n)
	}
	var reached, deepest, total int
	err := e.pool.QueryRow(context.Background(), `with recursive t as (
		select id, 1 as depth from categories where parent_id is null
		union all
		select c.id, t.depth + 1 from categories c join t on c.parent_id = t.id where t.depth < 10)
		select count(*), coalesce(max(depth), 0), (select count(*) from categories) from t`).Scan(&reached, &deepest, &total)
	if err != nil {
		e.t.Fatal(err)
	}
	if reached != total {
		e.t.Errorf("%d of %d categories are reachable from a root: there is a cycle", reached, total)
	}
	if deepest > 4 {
		e.t.Errorf("the tree is %d levels deep, at most 4", deepest)
	}
}

// children is the names under a parent ("" for the roots), in position order.
func (e *env) children(parent string) []string {
	e.t.Helper()
	sql := `select name from categories where parent_id is null order by position, id`
	var args []any
	if parent != "" {
		sql = `select name from categories where parent_id = $1 order by position, id`
		args = []any{parent}
	}
	rows, err := e.pool.Query(context.Background(), sql, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

type stored struct {
	Name     string
	Parent   *string
	Position int
	Version  int
}

func (e *env) row(id string) stored {
	e.t.Helper()
	var s stored
	err := e.pool.QueryRow(context.Background(), `select name, parent_id::text, position, version from categories where id = $1`, id).
		Scan(&s.Name, &s.Parent, &s.Position, &s.Version)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// snapshot is every category's parent, position and version, to prove that a
// refused request changed nothing.
func (e *env) snapshot() string {
	e.t.Helper()
	var s string
	err := e.pool.QueryRow(context.Background(), `select coalesce(string_agg(id || ' ' || coalesce(parent_id::text, '-') || ' ' || position || ' ' || version || ' ' || name, ';' order by id), '') from categories`).Scan(&s)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) create(name string, parent any) string {
	e.t.Helper()
	res := e.do(http.MethodPost, base, map[string]any{"name": name, "parent_id": parent})
	if res.status != 201 {
		e.t.Fatalf("create %q: %d %s", name, res.status, res.body)
	}
	id, _ := res.data()["id"].(string)
	return id
}

// move sends a move with the version the database holds now.
func (e *env) move(id string, parent any, position int) resp {
	e.t.Helper()
	return e.do(http.MethodPost, base+"/"+id+"/move", map[string]any{
		"parent_id": parent, "position": position, "version": e.row(id).Version,
	})
}

func node(v any) map[string]any { m, _ := v.(map[string]any); return m }

// ----- auth -----

func TestEveryRouteNeedsASessionAndUnsafeOnesTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	routes := []struct {
		method, path string
		body         any
		unsafe       bool
	}{
		{http.MethodGet, base, nil, false},
		{http.MethodGet, base + "/tree", nil, false},
		{http.MethodGet, base + "/" + bags, nil, false},
		{http.MethodPost, base, map[string]any{"name": "New"}, true},
		{http.MethodPatch, base + "/" + bags, map[string]any{"version": 1, "name": "Renamed"}, true},
		{http.MethodPost, base + "/" + bags + "/move", map[string]any{"parent_id": nil, "position": 0, "version": 1}, true},
		{http.MethodDelete, base + "/" + bags, nil, true},
	}
	cookie := map[string]string{"Cookie": auth.CookieName + "=" + e.cookie}
	before := e.snapshot()
	for _, r := range routes {
		name := r.method + " " + r.path
		if got := e.send(e.srv, r.method, r.path, r.body, nil); got.status != 401 {
			t.Errorf("%s without a session: %d, want 401", name, got.status)
		}
		if got := e.send(e.srv, r.method, r.path, r.body, map[string]string{"Cookie": auth.CookieName + "=" + strings.Repeat("A", 43)}); got.status != 401 {
			t.Errorf("%s with an unknown session: %d, want 401", name, got.status)
		}
		if !r.unsafe {
			continue
		}
		if got := e.send(e.srv, r.method, r.path, r.body, cookie); got.status != 403 {
			t.Errorf("%s without the CSRF token: %d, want 403", name, got.status)
		}
		wrong := map[string]string{"Cookie": cookie["Cookie"], "X-CSRF-Token": "wrong"}
		if got := e.send(e.srv, r.method, r.path, r.body, wrong); got.status != 403 {
			t.Errorf("%s with a wrong CSRF token: %d, want 403", name, got.status)
		}
	}
	if after := e.snapshot(); after != before {
		t.Error("a refused request changed a category")
	}
}

func TestWrongMethodIs405(t *testing.T) {
	e := newEnv(t)
	for path, allow := range map[string]string{
		base:                        "GET, POST",
		base + "/tree":              "GET",
		base + "/" + bags:           "DELETE, GET, PATCH",
		base + "/" + bags + "/move": "POST",
	} {
		res := e.do(http.MethodPut, path, map[string]any{"name": "x"})
		if res.status != 405 || res.header.Get("Allow") != allow {
			t.Errorf("PUT %s: %d Allow=%q, want %q", path, res.status, res.header.Get("Allow"), allow)
		}
	}
}

// ----- tree -----

func TestTreeShapeAndOrder(t *testing.T) {
	e := newEnv(t)
	res := e.get(base + "/tree")
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	var out []string
	var walk func(depth int, nodes []any)
	walk = func(depth int, nodes []any) {
		for _, n := range nodes {
			m := node(n)
			out = append(out, fmt.Sprintf("%s%s [%v] products=%v v%v", strings.Repeat("  ", depth), m["name"], m["position"], m["product_count"], m["version"]))
			if len(m) != 7 {
				t.Errorf("a node has %d keys, want exactly 7: %v", len(m), m)
			}
			kids, ok := m["children"].([]any)
			if !ok {
				t.Errorf("%v: children is %T, want an array (empty, not null)", m["name"], m["children"])
			}
			walk(depth+1, kids)
		}
	}
	walk(0, res.rows())
	want := []string{
		"Clothing [0] products=0 v1",
		"  Tops [0] products=1 v1",
		"    T-Shirts [0] products=1 v1",
		"  Bottoms [1] products=1 v1",
		"Accessories [1] products=1 v1",
		"  Bags [0] products=1 v1",
		"  Hats [1] products=1 v1",
	}
	if !equal(out, want) {
		t.Errorf("tree:\n%s\nwant:\n%s", strings.Join(out, "\n"), strings.Join(want, "\n"))
	}
	roots := res.rows()
	if node(roots[0])["parent_id"] != nil {
		t.Errorf("a root has parent_id %v, want null", node(roots[0])["parent_id"])
	}
	tops := node(node(roots[0])["children"].([]any)[0])
	if tops["parent_id"] != clothing {
		t.Errorf("Tops has parent_id %v", tops["parent_id"])
	}
}

func TestTreeCountsOnlyDirectProducts(t *testing.T) {
	e := newEnv(t)
	for _, sku := range []string{"P-A", "P-B", "P-C"} {
		if _, err := e.pool.Exec(context.Background(), `insert into products (sku, name, category_id, price) values ($1, $1, $2, 1)`, sku, tshirts); err != nil {
			t.Fatal(err)
		}
	}
	res := e.get(base + "/tree")
	clothingNode := node(res.rows()[0])
	topsNode := node(clothingNode["children"].([]any)[0])
	tshirtsNode := node(topsNode["children"].([]any)[0])
	if clothingNode["product_count"] != float64(0) || topsNode["product_count"] != float64(1) || tshirtsNode["product_count"] != float64(4) {
		t.Errorf("counts: Clothing %v, Tops %v, T-Shirts %v, want 0, 1, 4 (a product counts for its own category only)",
			clothingNode["product_count"], topsNode["product_count"], tshirtsNode["product_count"])
	}
}

// The seed has 7 categories: a guard of 7 lets them through, 6 does not.
func TestTreeAtTheGuardLimitIsServed(t *testing.T) {
	e := newEnvWithTreeLimit(t, 7)
	if res := e.get(base + "/tree"); res.status != 200 || len(res.rows()) != 2 {
		t.Errorf("%d %s, want 200 with the tree", res.status, res.body)
	}
}

func TestTreeOverTheGuardLimitIsTheFixed500(t *testing.T) {
	e := newEnvWithTreeLimit(t, 6)
	res := e.get(base + "/tree")
	want := `{"statusCode":500,"message":"internal server error"}` + "\n"
	if res.status != 500 || string(res.body) != want {
		t.Errorf("%d %s, want the fixed 500", res.status, res.body)
	}
	if !strings.Contains(e.logs.String(), "category tree too large") {
		t.Error("the real cause was not logged")
	}
}

func TestTreeOfAnEmptyDatabaseIsAnEmptyList(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `truncate categories, products cascade`); err != nil {
		t.Fatal(err)
	}
	res := e.get(base + "/tree")
	if res.status != 200 || string(res.body) != `{"data":[]}`+"\n" {
		t.Errorf("%d %s, want {\"data\":[]}", res.status, res.body)
	}
}

func TestTreeOrdersSiblingsByPositionThenName(t *testing.T) {
	e := newEnv(t)
	// Two roots share a position (the database does not forbid it); the name
	// breaks the tie.
	if _, err := e.pool.Exec(context.Background(), `update categories set position = 1 where id = $1`, clothing); err != nil {
		t.Fatal(err)
	}
	got := names(e.get(base + "/tree").rows())
	if !equal(got, []string{"Accessories", "Clothing"}) {
		t.Errorf("roots = %v, want Accessories before Clothing (same position, then name)", got)
	}
}

// ----- list and get -----

func TestListFlat(t *testing.T) {
	e := newEnv(t)
	res := e.get(base)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	want := []string{"Accessories", "Bags", "Bottoms", "Clothing", "Hats", "T-Shirts", "Tops"}
	if got := names(res.rows()); !equal(got, want) {
		t.Errorf("names = %v, want %v (default order is name)", got, want)
	}
	if res.json()["total"] != float64(7) {
		t.Errorf("total = %v, want 7", res.json()["total"])
	}
	first := node(res.rows()[0])
	if len(first) != 7 {
		t.Errorf("a row has %d keys, want exactly 7: %v", len(first), first)
	}
}

func TestListFiltersByParent(t *testing.T) {
	e := newEnv(t)
	roots := e.get(query(map[string]string{"filters": `[{"field":"parent.id","operator":"null","value":true}]`}))
	if got := names(roots.rows()); roots.status != 200 || !equal(got, []string{"Accessories", "Clothing"}) {
		t.Errorf("roots: %d %v %s", roots.status, got, roots.body)
	}
	if roots.json()["total"] != float64(2) {
		t.Errorf("total = %v, want 2: the count must apply the filter too", roots.json()["total"])
	}
	rest := e.get(query(map[string]string{"filters": `[{"field":"parent.id","operator":"nnull","value":true}]`}))
	if rest.status != 200 || rest.json()["total"] != float64(5) {
		t.Errorf("non-roots: %d %s", rest.status, rest.body)
	}
	under := e.get(query(map[string]string{"filters": `[{"field":"parent.id","operator":"eq","value":"` + clothing + `"}]`, "sort": "position"}))
	if got := names(under.rows()); under.status != 200 || !equal(got, []string{"Tops", "Bottoms"}) {
		t.Errorf("children of Clothing by position: %d %v", under.status, got)
	}
}

func TestListByIDsAndPaging(t *testing.T) {
	e := newEnv(t)
	res := e.get(query(map[string]string{"ids": hats + "," + tops}))
	if got := names(res.rows()); res.status != 200 || !equal(got, []string{"Tops", "Hats"}) {
		t.Errorf("ids: %d %v, want exactly the two asked for", res.status, got)
	}
	if _, has := res.json()["total"]; has {
		t.Error("many mode has no total")
	}
	page := e.get(query(map[string]string{"page": "2", "per_page": "3", "sort": "-position,name"}))
	if page.status != 200 || len(page.rows()) != 3 || page.json()["total"] != float64(7) {
		t.Errorf("page 2: %d %s", page.status, page.body)
	}
}

func TestListRefusesWhatItDoesNotAllow(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]struct {
		params map[string]string
		field  string
	}{
		"unknown filter field": {map[string]string{"filters": `[{"field":"version","operator":"eq","value":1}]`}, "filters"},
		"parent_id as a field": {map[string]string{"filters": `[{"field":"parent_id","operator":"null","value":true}]`}, "filters"},
		"unknown sort field":   {map[string]string{"sort": "version"}, "sort"},
		"parent.id sort":       {map[string]string{"sort": "parent.id"}, "sort"},
		"cursor mode":          {map[string]string{"cursor": ""}, "cursor"},
	} {
		res := e.get(query(c.params))
		if res.status != 422 || len(res.fieldErrors(c.field)) == 0 {
			t.Errorf("%s: %d %s, want 422 on %q", name, res.status, res.body, c.field)
		}
	}
}

func TestGet(t *testing.T) {
	e := newEnv(t)
	res := e.get(base + "/" + bottoms)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["id"] != bottoms || d["name"] != "Bottoms" || d["parent_id"] != clothing || d["position"] != float64(1) || d["version"] != float64(1) {
		t.Errorf("data = %v", d)
	}
	if got := e.get(base + "/" + clothing).data(); got["parent_id"] != nil {
		t.Errorf("a root has parent_id %v, want null", got["parent_id"])
	}
	for name, id := range map[string]string{
		"missing":           missingID,
		"not a uuid":        "not-a-uuid",
		"uuid without dash": strings.ReplaceAll(bags, "-", ""),
		"urn form":          "urn:uuid:" + bags,
		"sql":               url.PathEscape("x' or '1'='1"),
	} {
		if got := e.get(base + "/" + id); got.status != 404 || got.message() != "not found" {
			t.Errorf("%s: %d %s, want 404 not found", name, got.status, got.body)
		}
	}
}

// ----- create -----

func TestCreateAppendsLastAmongSiblings(t *testing.T) {
	e := newEnv(t)
	root := e.do(http.MethodPost, base, map[string]any{"name": "  Shoes  "})
	if root.status != 201 {
		t.Fatalf("%d %s", root.status, root.body)
	}
	d := root.data()
	if d["name"] != "Shoes" || d["parent_id"] != nil || d["position"] != float64(2) || d["version"] != float64(1) || d["created_at"] != d["updated_at"] {
		t.Errorf("root = %v", d)
	}
	child := e.do(http.MethodPost, base, map[string]any{"name": "Boots", "parent_id": accessories})
	if child.status != 201 || child.data()["position"] != float64(2) || child.data()["parent_id"] != accessories {
		t.Errorf("child: %d %s, want position 2 (after Bags and Hats)", child.status, child.body)
	}
	null := e.do(http.MethodPost, base, map[string]any{"name": "Null parent", "parent_id": nil})
	if null.status != 201 || null.data()["position"] != float64(3) || null.data()["parent_id"] != nil {
		t.Errorf("null parent: %d %s", null.status, null.body)
	}
	if got := e.children(accessories); !equal(got, []string{"Bags", "Hats", "Boots"}) {
		t.Errorf("children of Accessories = %v", got)
	}
	e.valid()
	id, _ := d["id"].(string)
	if got := e.get(base + "/" + id); got.status != 200 {
		t.Errorf("get after create: %d", got.status)
	}
}

func TestCreateUnderAMissingOrBadParentIs422(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot()
	for name, c := range map[string]struct {
		parent any
		want   string
	}{
		"missing":      {missingID, "does not exist"},
		"not a uuid":   {"nope", "must be a valid id"},
		"no dashes":    {strings.ReplaceAll(bags, "-", ""), "must be a valid id"},
		"empty string": {"", "must be a valid id"},
	} {
		res := e.do(http.MethodPost, base, map[string]any{"name": "x", "parent_id": c.parent})
		if errs := res.fieldErrors("parent_id"); res.status != 422 || len(errs) == 0 || errs[0] != c.want {
			t.Errorf("%s: %d %s, want 422 %q on parent_id", name, res.status, res.body, c.want)
		}
	}
	if e.snapshot() != before {
		t.Error("a refused create changed the tree")
	}
}

func TestCreateUnderADepthFourParentIs422(t *testing.T) {
	e := newEnv(t)
	// T-Shirts is depth 3; one more level is the last allowed.
	level4 := e.create("Level 4", tshirts)
	res := e.do(http.MethodPost, base, map[string]any{"name": "Level 5", "parent_id": level4})
	if errs := res.fieldErrors("parent_id"); res.status != 422 || len(errs) == 0 || errs[0] != msgDepth {
		t.Fatalf("%d %s, want 422 %q on parent_id", res.status, res.body, msgDepth)
	}
	if n := e.count(`select count(*) from categories where name = 'Level 5'`); n != 0 {
		t.Error("the refused category was stored")
	}
	e.valid()
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"missing", map[string]any{}, "is required"},
		{"empty", map[string]any{"name": ""}, "is required"},
		{"blank", map[string]any{"name": "  \t "}, "is required"},
		{"null", map[string]any{"name": nil}, "is required"},
		{"101 characters", map[string]any{"name": strings.Repeat("a", 101)}, "must be at most 100 characters"},
		{"NUL", map[string]any{"name": "a\x00b"}, "contains an invalid character"},
		{"newline inside", map[string]any{"name": "a\nb"}, "contains an invalid character"},
		{"DEL", map[string]any{"name": "a\x7fb"}, "contains an invalid character"},
	}
	for _, c := range cases {
		res := e.do(http.MethodPost, base, c.body)
		if errs := res.fieldErrors("name"); res.status != 422 || len(errs) == 0 || errs[0] != c.want {
			t.Errorf("%s: %d %s, want 422 with %q on name", c.name, res.status, res.body, c.want)
		}
	}
	if ok := e.do(http.MethodPost, base, map[string]any{"name": strings.Repeat("a", 100)}); ok.status != 201 {
		t.Errorf("100 characters: %d %s", ok.status, ok.body)
	}
	// 100 Thai characters are 300 bytes; 101 are too many.
	if ok := e.do(http.MethodPost, base, map[string]any{"name": strings.Repeat("ก", 100)}); ok.status != 201 {
		t.Errorf("100 Thai characters: %d %s", ok.status, ok.body)
	}
	if bad := e.do(http.MethodPost, base, map[string]any{"name": strings.Repeat("ก", 101)}); bad.status != 422 {
		t.Errorf("101 Thai characters: %d %s", bad.status, bad.body)
	}
	// Every field is validated at once.
	res := e.do(http.MethodPost, base, map[string]any{"name": "", "parent_id": "nope"})
	if res.status != 422 || len(res.fieldErrors("name")) == 0 || len(res.fieldErrors("parent_id")) == 0 {
		t.Errorf("all fields: %d %s", res.status, res.body)
	}
	if n := e.count(`select count(*) from categories`); n != 9 {
		t.Errorf("categories = %d, want 7 seeded and 2 created: a refused request stored something", n)
	}
}

func TestCreateRefusesMalformedBodies(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string]any{
		"unknown field":        map[string]any{"name": "x", "colour": "red"},
		"position":             map[string]any{"name": "x", "position": 0},
		"id from the client":   map[string]any{"name": "x", "id": missingID},
		"version":              map[string]any{"name": "x", "version": 1},
		"name of wrong type":   map[string]any{"name": 5},
		"parent of wrong type": map[string]any{"name": "x", "parent_id": 5},
		"not an object":        `["x"]`,
		"not json":             `{"name":`,
	} {
		if res := e.do(http.MethodPost, base, body); res.status != 400 {
			t.Errorf("%s: %d %s, want 400", name, res.status, res.body)
		}
	}
	if n := e.count(`select count(*) from categories`); n != 7 {
		t.Errorf("categories = %d: a refused request stored something", n)
	}
}

// ----- rename -----

func TestRenameChangesOnlyTheNameAndBumpsTheVersion(t *testing.T) {
	e := newEnv(t)
	before := e.row(tops)
	res := e.do(http.MethodPatch, base+"/"+tops, map[string]any{"version": 1, "name": "  Upper wear "})
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["name"] != "Upper wear" || d["version"] != float64(2) || d["parent_id"] != clothing || d["position"] != float64(0) {
		t.Errorf("data = %v", d)
	}
	after := e.row(tops)
	if after.Name != "Upper wear" || after.Version != 2 || after.Position != before.Position || *after.Parent != clothing {
		t.Errorf("stored %+v", after)
	}
}

func TestRenameWithAStaleVersionIs409AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	if res := e.do(http.MethodPatch, base+"/"+tops, map[string]any{"version": 1, "name": "First"}); res.status != 200 {
		t.Fatalf("first rename: %d %s", res.status, res.body)
	}
	before := e.snapshot()
	res := e.do(http.MethodPatch, base+"/"+tops, map[string]any{"version": 1, "name": "Second"})
	if res.status != 409 || res.message() != "record was changed by someone else" {
		t.Fatalf("stale version: %d %s", res.status, res.body)
	}
	if e.snapshot() != before {
		t.Error("a refused rename changed the row")
	}
	if res := e.do(http.MethodPatch, base+"/"+tops, map[string]any{"version": 9, "name": "Third"}); res.status != 409 {
		t.Errorf("future version: %d %s", res.status, res.body)
	}
}

func TestRenameOfAMissingCategoryIs404(t *testing.T) {
	e := newEnv(t)
	for name, id := range map[string]string{"missing": missingID, "malformed": "nope"} {
		res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "name": "x"})
		if res.status != 404 || res.message() != "not found" {
			t.Errorf("%s: %d %s, want 404", name, res.status, res.body)
		}
	}
	if res := e.do(http.MethodPatch, base+"/"+missingID, map[string]any{"version": 7, "name": "x"}); res.status != 404 {
		t.Errorf("unknown id with a stale-looking version: %d %s, want 404 not 409", res.status, res.body)
	}
}

func TestRenameValidation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		name   string
		body   map[string]any
		status int
		field  string
		want   string
	}{
		{"version missing", map[string]any{"name": "x"}, 422, "version", "is required"},
		{"version null", map[string]any{"version": nil, "name": "x"}, 422, "version", "is required"},
		{"name missing", map[string]any{"version": 1}, 422, "name", "is required"},
		{"name blank", map[string]any{"version": 1, "name": "   "}, 422, "name", "is required"},
		{"name 101 characters", map[string]any{"version": 1, "name": strings.Repeat("a", 101)}, 422, "name", "must be at most 100 characters"},
		{"name with NUL", map[string]any{"version": 1, "name": "a\x00b"}, 422, "name", "contains an invalid character"},
		{"version a string", map[string]any{"version": "1", "name": "x"}, 400, "", ""},
		{"version a fraction", map[string]any{"version": 1.5, "name": "x"}, 400, "", ""},
		{"name of wrong type", map[string]any{"version": 1, "name": 5}, 400, "", ""},
	}
	for _, c := range cases {
		res := e.do(http.MethodPatch, base+"/"+tops, c.body)
		if res.status != c.status {
			t.Errorf("%s: %d %s, want %d", c.name, res.status, res.body, c.status)
			continue
		}
		if c.field != "" {
			if errs := res.fieldErrors(c.field); len(errs) == 0 || errs[0] != c.want {
				t.Errorf("%s: %s, want %q on %q", c.name, res.body, c.want, c.field)
			}
		}
	}
	if r := e.row(tops); r.Name != "Tops" || r.Version != 1 {
		t.Errorf("a refused rename changed the row: %+v", r)
	}
}

// A rename is a name change only: a body that carries a parent or a position
// is refused whole, and nothing is moved.
func TestRenameRefusesAParentOrAPosition(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot()
	for name, body := range map[string]map[string]any{
		"parent_id":      {"version": 1, "name": "x", "parent_id": accessories},
		"parent_id null": {"version": 1, "name": "x", "parent_id": nil},
		"position":       {"version": 1, "name": "x", "position": 0},
		"id":             {"version": 1, "name": "x", "id": missingID},
	} {
		res := e.do(http.MethodPatch, base+"/"+tops, body)
		if res.status != 400 {
			t.Errorf("%s: %d %s, want 400", name, res.status, res.body)
		}
	}
	if e.snapshot() != before {
		t.Error("a refused rename changed the tree")
	}
}

// Two requests that read version 1 at the same moment: exactly one wins.
func TestConcurrentRenamesWithTheSameVersion(t *testing.T) {
	e := newEnv(t)
	for i := range 6 {
		id := []string{tops, bottoms, bags}[i%3]
		version := e.row(id).Version
		start := make(chan struct{})
		results := make(chan int, 2)
		for _, name := range []string{"Left", "Right"} {
			go func() {
				<-start
				results <- e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": version, "name": name}).status
			}()
		}
		close(start)
		a, b := <-results, <-results
		if !(a == 200 && b == 409) && !(a == 409 && b == 200) {
			t.Fatalf("round %d: statuses %d and %d, want one 200 and one 409", i, a, b)
		}
		if after := e.row(id).Version; after != version+1 {
			t.Fatalf("round %d: version %d, want %d", i, after, version+1)
		}
	}
}

// ----- move -----

// Every move within one parent: each index to each index, to the end and past
// the end. The model is the list as a person would reorder it.
func TestMoveReordersWithinTheSameParent(t *testing.T) {
	e := newEnv(t)
	e.create("C", clothing)
	e.create("D", clothing)
	ids := map[string]string{}
	rows, err := e.pool.Query(context.Background(), `select name, id::text from categories where parent_id = $1`, clothing)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	rows.Close()

	model := []string{"Tops", "Bottoms", "C", "D"}
	for from := range model {
		for _, to := range []int{0, 1, 2, 3, 4, 99} {
			name := model[from]
			res := e.move(ids[name], clothing, to)
			if res.status != 200 {
				t.Fatalf("move %s (index %d) to %d: %d %s", name, from, to, res.status, res.body)
			}
			rest := slices.Delete(slices.Clone(model), from, from+1)
			at := min(to, len(rest))
			model = slices.Insert(rest, at, name)
			if got := e.children(clothing); !equal(got, model) {
				t.Fatalf("move %s (index %d) to %d: order %v, want %v", name, from, to, got, model)
			}
			if d := res.data(); d["position"] != float64(at) || d["parent_id"] != clothing {
				t.Fatalf("move %s to %d: response %v, want position %d", name, to, d, at)
			}
			e.valid()
			// Back to index `from` for the next target: the model is
			// the list as it stands, so move it to where it started.
			back := e.move(ids[name], clothing, from)
			if back.status != 200 {
				t.Fatalf("move back: %d %s", back.status, back.body)
			}
			rest = slices.Delete(slices.Clone(model), at, at+1)
			model = slices.Insert(rest, from, name)
		}
	}
}

func TestMoveToAnotherParentRenumbersBothLists(t *testing.T) {
	e := newEnv(t)
	// Tops leaves Clothing (Bottoms becomes first) and joins Accessories between Bags and Hats.
	topsBefore := e.row(tops)
	bagsBefore := e.row(bags)
	res := e.move(tops, accessories, 1)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["parent_id"] != accessories || d["position"] != float64(1) || d["version"] != float64(topsBefore.Version+1) {
		t.Errorf("moved = %v", d)
	}
	if got := e.children(clothing); !equal(got, []string{"Bottoms"}) {
		t.Errorf("Clothing now holds %v, want [Bottoms]", got)
	}
	if got := e.children(accessories); !equal(got, []string{"Bags", "Tops", "Hats"}) {
		t.Errorf("Accessories now holds %v, want [Bags Tops Hats]", got)
	}
	if e.row(bottoms).Position != 0 || e.row(hats).Position != 2 {
		t.Errorf("Bottoms at %d, Hats at %d, want 0 and 2", e.row(bottoms).Position, e.row(hats).Position)
	}
	// Only the moved row gets a new version.
	if after := e.row(bags); after.Version != bagsBefore.Version {
		t.Errorf("a sibling's version moved: %d, was %d", after.Version, bagsBefore.Version)
	}
	if e.row(bottoms).Version != 1 || e.row(hats).Version != 1 {
		t.Error("a sibling's version moved")
	}
	// Its own children came along.
	if got := e.children(tops); !equal(got, []string{"T-Shirts"}) {
		t.Errorf("Tops holds %v", got)
	}
	e.valid()
}

func TestMoveToTheTopLevel(t *testing.T) {
	e := newEnv(t)
	res := e.move(bags, nil, 0)
	if res.status != 200 || res.data()["parent_id"] != nil || res.data()["position"] != float64(0) {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := e.children(""); !equal(got, []string{"Bags", "Clothing", "Accessories"}) {
		t.Errorf("roots = %v", got)
	}
	if got := e.children(accessories); !equal(got, []string{"Hats"}) {
		t.Errorf("Accessories holds %v", got)
	}
	// Past the end of the roots is last.
	if res := e.move(tops, nil, 50); res.status != 200 || res.data()["position"] != float64(3) {
		t.Errorf("past the end: %d %s", res.status, res.body)
	}
	e.valid()
}

func TestMoveUnderItselfOrADescendantIs422AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot()
	for name, c := range map[string]struct{ id, parent string }{
		"under itself":                 {clothing, clothing},
		"a leaf under itself":          {bags, bags},
		"under a child":                {clothing, tops},
		"under a grandchild":           {clothing, tshirts},
		"a middle one under its child": {tops, tshirts},
	} {
		res := e.move(c.id, c.parent, 0)
		if errs := res.fieldErrors("parent_id"); res.status != 422 || len(errs) == 0 || errs[0] != msgCycle {
			t.Errorf("%s: %d %s, want 422 %q on parent_id", name, res.status, res.body, msgCycle)
		}
	}
	if e.snapshot() != before {
		t.Error("a refused move changed the tree")
	}
}

func TestMoveBeyondDepthFourIs422AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	deep := e.create("Deep", bags) // depth 3
	before := e.snapshot()
	// Tops is a subtree of height 2: under a depth-3 parent its deepest node would be at depth 5.
	res := e.move(tops, deep, 0)
	if errs := res.fieldErrors("parent_id"); res.status != 422 || len(errs) == 0 || errs[0] != msgDepth {
		t.Fatalf("%d %s, want 422 %q on parent_id", res.status, res.body, msgDepth)
	}
	if e.snapshot() != before {
		t.Error("a refused move changed the tree")
	}
	// The same subtree one level up is the last that fits (Bags is depth 2).
	if res := e.move(tops, bags, 0); res.status != 200 {
		t.Errorf("a subtree that ends at depth 4: %d %s", res.status, res.body)
	}
	// A leaf under the depth-3 parent lands on depth 4, which is allowed.
	if res := e.move(hats, deep, 0); res.status != 200 {
		t.Errorf("a leaf at depth 4: %d %s", res.status, res.body)
	}
	e.valid()
}

func TestMoveWithAStaleVersionIs409AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	if res := e.do(http.MethodPatch, base+"/"+bags, map[string]any{"version": 1, "name": "Bags and cases"}); res.status != 200 {
		t.Fatal(res.body)
	}
	before := e.snapshot()
	res := e.do(http.MethodPost, base+"/"+bags+"/move", map[string]any{"parent_id": clothing, "position": 0, "version": 1})
	if res.status != 409 || res.message() != "record was changed by someone else" {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if e.snapshot() != before {
		t.Error("a refused move changed the tree")
	}
	if res := e.do(http.MethodPost, base+"/"+bags+"/move", map[string]any{"parent_id": clothing, "position": 0, "version": 9}); res.status != 409 {
		t.Errorf("future version: %d %s", res.status, res.body)
	}
}

func TestMoveRefusals(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot()
	path := base + "/" + bags + "/move"
	cases := []struct {
		name   string
		path   string
		body   any
		status int
		field  string
		want   string
	}{
		{"unknown parent", path, map[string]any{"parent_id": missingID, "position": 0, "version": 1}, 422, "parent_id", "does not exist"},
		{"parent not a uuid", path, map[string]any{"parent_id": "nope", "position": 0, "version": 1}, 422, "parent_id", "must be a valid id"},
		{"parent missing", path, map[string]any{"position": 0, "version": 1}, 422, "parent_id", "is required"},
		{"position missing", path, map[string]any{"parent_id": nil, "version": 1}, 422, "position", "is required"},
		{"position null", path, map[string]any{"parent_id": nil, "position": nil, "version": 1}, 422, "position", "is required"},
		{"position negative", path, map[string]any{"parent_id": nil, "position": -1, "version": 1}, 422, "position", "must be 0 or more"},
		{"version missing", path, map[string]any{"parent_id": nil, "position": 0}, 422, "version", "is required"},
		{"position a fraction", path, map[string]any{"parent_id": nil, "position": 0.5, "version": 1}, 400, "", ""},
		{"position a string", path, map[string]any{"parent_id": nil, "position": "0", "version": 1}, 400, "", ""},
		{"unknown field", path, map[string]any{"parent_id": nil, "position": 0, "version": 1, "name": "x"}, 400, "", ""},
		{"parent of wrong type", path, map[string]any{"parent_id": 5, "position": 0, "version": 1}, 400, "", ""},
		{"missing category", base + "/" + missingID + "/move", map[string]any{"parent_id": nil, "position": 0, "version": 1}, 404, "", ""},
		{"malformed id", base + "/nope/move", map[string]any{"parent_id": nil, "position": 0, "version": 1}, 404, "", ""},
	}
	for _, c := range cases {
		res := e.do(http.MethodPost, c.path, c.body)
		if res.status != c.status {
			t.Errorf("%s: %d %s, want %d", c.name, res.status, res.body, c.status)
			continue
		}
		if c.field != "" {
			if errs := res.fieldErrors(c.field); len(errs) == 0 || errs[0] != c.want {
				t.Errorf("%s: %s, want %q on %q", c.name, res.body, c.want, c.field)
			}
		}
	}
	if e.snapshot() != before {
		t.Error("a refused move changed the tree")
	}
}

// A very large position is the end of the list, not an error.
func TestMoveClampsAHugePosition(t *testing.T) {
	e := newEnv(t)
	res := e.move(bags, accessories, 9_000_000_000)
	if res.status != 200 || res.data()["position"] != float64(1) {
		t.Errorf("%d %s, want 200 at position 1", res.status, res.body)
	}
	if got := e.children(accessories); !equal(got, []string{"Hats", "Bags"}) {
		t.Errorf("Accessories holds %v", got)
	}
}

// ----- delete -----

func TestDeleteALeafClosesTheGap(t *testing.T) {
	e := newEnv(t)
	a := e.create("A", nil) // roots: Clothing 0, Accessories 1, A 2, B 3, C 4
	b := e.create("B", nil)
	c := e.create("C", nil)
	res := e.do(http.MethodDelete, base+"/"+b, nil)
	if res.status != 200 || res.data()["id"] != b || res.data()["name"] != "B" {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := e.get(base + "/" + b); got.status != 404 {
		t.Errorf("get after delete: %d, want 404", got.status)
	}
	if e.row(a).Position != 2 || e.row(c).Position != 3 {
		t.Errorf("A at %d and C at %d, want 2 and 3", e.row(a).Position, e.row(c).Position)
	}
	if got := e.children(""); !equal(got, []string{"Clothing", "Accessories", "A", "C"}) {
		t.Errorf("roots = %v", got)
	}
	// The first one of a list: the rest move up.
	if res := e.do(http.MethodDelete, base+"/"+a, nil); res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	e.valid()
	if again := e.do(http.MethodDelete, base+"/"+a, nil); again.status != 404 {
		t.Errorf("second delete: %d, want 404", again.status)
	}
}

func TestDeleteACategoryInUseIs409AndKeepsIt(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot()
	for name, id := range map[string]string{
		"with subcategories":               clothing,
		"with subcategories and a product": tops,
		"a leaf with a product":            tshirts,
	} {
		res := e.do(http.MethodDelete, base+"/"+id, nil)
		if res.status != 409 || res.message() != "record is in use" {
			t.Errorf("%s: %d %s, want 409 record is in use", name, res.status, res.body)
		}
	}
	if e.snapshot() != before {
		t.Error("a refused delete changed the tree")
	}
	// The same leaf with its product gone can be deleted.
	if _, err := e.pool.Exec(context.Background(), `truncate products cascade`); err != nil {
		t.Fatal(err)
	}
	if res := e.do(http.MethodDelete, base+"/"+tshirts, nil); res.status != 200 {
		t.Errorf("after the product was removed: %d %s", res.status, res.body)
	}
}

func TestDeleteOfAMissingCategoryIs404(t *testing.T) {
	e := newEnv(t)
	for name, id := range map[string]string{"missing": missingID, "malformed": "nope"} {
		if res := e.do(http.MethodDelete, base+"/"+id, nil); res.status != 404 {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
}

// ----- concurrency -----

// slowMoves makes every update that changes a parent wait 150 ms inside the
// database, between a move's checks and its commit. That widens the window in
// which two moves that do not exclude each other would interleave, so a
// missing lock fails here every time and not only on a lucky schedule.
func slowMoves(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, sql := range []string{
		`create function slow_move() returns trigger language plpgsql as $$ begin perform pg_sleep(0.15); return new; end $$`,
		`create trigger slow_move before update on categories for each row
		 when (new.parent_id is distinct from old.parent_id) execute function slow_move()`,
	} {
		if _, err := pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
}

// A move holds its category's row for as long as the move takes, and must not
// stop a product being added to that category (its foreign-key check takes a
// `for key share` lock, which `for no key update` leaves alone).
func TestMoveDoesNotBlockAProductInsertIntoTheMovedCategory(t *testing.T) {
	e := newEnv(t)
	for _, sql := range []string{
		`create function slow_move() returns trigger language plpgsql as $$ begin perform pg_sleep(1.5); return new; end $$`,
		`create trigger slow_move before update on categories for each row
		 when (new.parent_id is distinct from old.parent_id) execute function slow_move()`,
	} {
		if _, err := e.pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	version := e.row(bags).Version
	moved := make(chan int, 1)
	go func() {
		moved <- e.do(http.MethodPost, base+"/"+bags+"/move", map[string]any{
			"parent_id": clothing, "position": 0, "version": version,
		}).status
	}()
	time.Sleep(500 * time.Millisecond) // the move is inside its trigger now

	start := time.Now()
	if _, err := e.pool.Exec(context.Background(), `insert into products (sku, name, category_id, price) values ('P-LOCK', 'P-LOCK', $1, 1)`, bags); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("the product insert waited %v for the move: the move's row lock blocks the foreign-key check", took)
	}
	if status := <-moved; status != 200 {
		t.Errorf("move: %d", status)
	}
}

// Eight moves at once, most of them into the same parent. Whatever each one
// answers, the tree afterwards must hold its invariants.
func TestConcurrentMovesKeepTheTreeValid(t *testing.T) {
	e := newEnv(t)
	slowMoves(t, e.pool)
	var roots []string
	for i := range 5 {
		roots = append(roots, e.create(fmt.Sprintf("R%d", i), nil))
	}
	total := e.count(`select count(*) from categories`)

	type job struct {
		id     string
		parent any
		pos    int
	}
	jobs := []job{
		{roots[0], clothing, 0}, {roots[1], clothing, 0}, {roots[2], clothing, 1},
		{roots[3], clothing, 0}, {roots[4], accessories, 0},
		{bags, clothing, 0}, {hats, nil, 0}, {bottoms, accessories, 1},
	}
	var wg sync.WaitGroup
	statuses := make([]int, len(jobs))
	start := make(chan struct{})
	for i, j := range jobs {
		version := e.row(j.id).Version
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses[i] = e.do(http.MethodPost, base+"/"+j.id+"/move", map[string]any{
				"parent_id": j.parent, "position": j.pos, "version": version,
			}).status
		}()
	}
	close(start)
	wg.Wait()

	e.valid()
	if n := e.count(`select count(*) from categories`); n != total {
		t.Errorf("%d categories, want %d: a move lost or made one", n, total)
	}
	// These moves are all legal, one after the other.
	for i, status := range statuses {
		if status != 200 {
			t.Errorf("job %d answered %d, want 200: a legal move must not fail because another ran at once", i, status)
		}
	}
}

// Moves that are each legal alone and make a cycle together: A under B while B
// under A. Exactly one may succeed.
func TestConcurrentMovesCannotMakeACycle(t *testing.T) {
	e := newEnv(t)
	slowMoves(t, e.pool)
	for round := range 3 {
		a := e.create(fmt.Sprintf("A%d", round), nil)
		b := e.create(fmt.Sprintf("B%d", round), nil)
		va, vb := e.row(a).Version, e.row(b).Version
		start := make(chan struct{})
		results := make(chan int, 2)
		for _, m := range []struct {
			id, parent string
			version    int
		}{{a, b, va}, {b, a, vb}} {
			go func() {
				<-start
				results <- e.do(http.MethodPost, base+"/"+m.id+"/move", map[string]any{
					"parent_id": m.parent, "position": 0, "version": m.version,
				}).status
			}()
		}
		close(start)
		x, y := <-results, <-results
		if !(x == 200 && y == 422) && !(x == 422 && y == 200) {
			t.Fatalf("round %d: statuses %d and %d, want exactly one 200 and one 422", round, x, y)
		}
		e.valid()
	}
}

// A create and a delete run beside moves; the lists stay contiguous.
func TestConcurrentCreatesAndDeletesKeepPositionsContiguous(t *testing.T) {
	e := newEnv(t)
	slowMoves(t, e.pool)
	var leaves []string
	for i := range 3 {
		leaves = append(leaves, e.create(fmt.Sprintf("L%d", i), accessories))
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	run := func(fn func()) {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; fn() }()
	}
	for i := range 3 {
		run(func() {
			e.do(http.MethodPost, base, map[string]any{"name": fmt.Sprintf("N%d", i), "parent_id": accessories})
		})
		run(func() { e.do(http.MethodDelete, base+"/"+leaves[i], nil) })
	}
	run(func() { e.move(bags, accessories, 3) })
	close(start)
	wg.Wait()
	e.valid()
}

// ----- the database is never quoted -----

// With the schema broken, every route fails inside the database. The answer
// must be the fixed 500 and carry nothing the database said.
func TestNoRouteEchoesADatabaseError(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `alter table categories rename column position to position_renamed`); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, base, nil},
		{http.MethodGet, base + "?ids=" + bags, nil},
		{http.MethodGet, base + "/tree", nil},
		{http.MethodGet, base + "/" + bags, nil},
		{http.MethodPost, base, map[string]any{"name": "x"}},
		{http.MethodPost, base, map[string]any{"name": "x", "parent_id": bags}},
		{http.MethodPatch, base + "/" + bags, map[string]any{"version": 1, "name": "x"}},
		{http.MethodPost, base + "/" + bags + "/move", map[string]any{"parent_id": nil, "position": 0, "version": 1}},
		{http.MethodDelete, base + "/" + bags, nil},
	} {
		res := e.do(r.method, r.path, r.body)
		want := `{"statusCode":500,"message":"internal server error"}` + "\n"
		if res.status != 500 || string(res.body) != want {
			t.Errorf("%s %s: %d %s, want the fixed 500", r.method, r.path, res.status, res.body)
		}
		if body := strings.ToLower(string(res.body)); strings.Contains(body, "position") || strings.Contains(body, "column") || strings.Contains(body, "categories") || strings.Contains(body, "sqlstate") {
			t.Errorf("%s %s: the body names the database: %s", r.method, r.path, res.body)
		}
	}
	// The cause is in the log, where it belongs.
	if !strings.Contains(e.logs.String(), "position") {
		t.Error("the real cause was not logged")
	}
}
