package suppliers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/suppliers"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// The seeded suppliers. The first two are used by purchase orders.
const (
	usedTextiles = "01940800-0000-7000-8000-000000000001"
	usedAccess   = "01940800-0000-7000-8000-000000000002"
	freeTextiles = "01940800-0000-7000-8000-000000000003"
	freePaper    = "01940800-0000-7000-8000-000000000004"

	missingID = "01940800-0000-7000-8000-0000000000ff"
	base      = "/api/v1/suppliers"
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
}

// newEnv serves the real router over a seeded throwaway database and signs
// the owner in.
func newEnv(t *testing.T) *env {
	t.Helper()
	t.Parallel()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	e := &env{t: t, pool: pool, logs: &syncBuffer{}}
	e.srv = e.serve(pool)
	e.signIn()
	return e
}

// serve builds the server on pool, as cmd/api wires it.
func (e *env) serve(pool *pgxpool.Pool) *httptest.Server {
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	authn := auth.New(pool, log, mailer.None{Logger: log}, auth.Options{PublicURL: "http://localhost:5173"})
	e.t.Cleanup(func() { _ = authn.Close(context.Background()) })
	sup := suppliers.New(pool, log)
	srv, _ := httpserver.Build(config.Config{}, log, pool, func(r *httpx.Router) {
		authn.Register(r)
		sup.Register(r.WithGuard(access.New(pool, log, authn, tenant.New(pool, log))))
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

func TestEveryRouteNeedsASessionAndUnsafeOnesTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	routes := []struct {
		method, path string
		body         any
		unsafe       bool
	}{
		{http.MethodGet, base, nil, false},
		{http.MethodGet, base + "/" + freeTextiles, nil, false},
		{http.MethodPost, base, map[string]any{"name": "New"}, true},
		{http.MethodPatch, base + "/" + freeTextiles, map[string]any{"version": 1, "name": "Renamed"}, true},
		{http.MethodDelete, base + "/" + freeTextiles, nil, true},
	}
	cookie := map[string]string{"Cookie": auth.CookieName + "=" + e.cookie}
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
	// None of those requests changed anything.
	if n := e.count(`select count(*) from suppliers`); n != 4 {
		t.Errorf("suppliers = %d after refused requests, want 4", n)
	}
	if n := e.count(`select count(*) from suppliers where name = 'Renamed' or name = 'New'`); n != 0 {
		t.Errorf("a refused request changed a supplier")
	}
}

func TestListDefaultOrderIsByName(t *testing.T) {
	e := newEnv(t)
	res := e.get(base)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	want := []string{"Baan Suan Textiles", "Example Textiles Co.", "Sample Accessories Ltd.", "Siam Paper Supply"}
	if got := names(res.rows()); !equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}
	if total := res.json()["total"]; total != float64(4) {
		t.Errorf("total = %v, want 4", total)
	}
	first := res.rows()[0].(map[string]any)
	for _, key := range []string{"id", "name", "phone", "email", "version", "created_at", "updated_at"} {
		if _, ok := first[key]; !ok {
			t.Errorf("a row has no %q", key)
		}
	}
	if len(first) != 7 {
		t.Errorf("a row has %d keys, want exactly 7: %v", len(first), first)
	}
}

func TestListSortsByCreatedAt(t *testing.T) {
	e := newEnv(t)
	// Distinct creation times, in an order unlike the names and the ids.
	for id, day := range map[string]string{usedTextiles: "03", usedAccess: "01", freeTextiles: "04", freePaper: "02"} {
		if _, err := e.pool.Exec(context.Background(), `update suppliers set created_at = '2026-12-`+day+`T00:00:00Z' where id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	for sort, want := range map[string][]string{
		"-created_at": {"Baan Suan Textiles", "Example Textiles Co.", "Siam Paper Supply", "Sample Accessories Ltd."},
		"created_at":  {"Sample Accessories Ltd.", "Siam Paper Supply", "Example Textiles Co.", "Baan Suan Textiles"},
		"-name":       {"Siam Paper Supply", "Sample Accessories Ltd.", "Example Textiles Co.", "Baan Suan Textiles"},
	} {
		res := e.get(query(map[string]string{"sort": sort}))
		if got := names(res.rows()); res.status != 200 || !equal(got, want) {
			t.Errorf("sort=%s: %d %v, want %v", sort, res.status, got, want)
		}
	}
}

func TestListFiltersOnName(t *testing.T) {
	e := newEnv(t)
	filter := `[{"field":"name","operator":"contains","value":"textiles"}]`
	res := e.get(query(map[string]string{"filters": filter}))
	want := []string{"Baan Suan Textiles", "Example Textiles Co."}
	if got := names(res.rows()); res.status != 200 || !equal(got, want) {
		t.Fatalf("filtered names = %d %v, want %v", res.status, got, want)
	}
	if total := res.json()["total"]; total != float64(2) {
		t.Errorf("total = %v, want 2: the count must apply the filter too", total)
	}
	none := e.get(query(map[string]string{"filters": `[{"field":"name","operator":"contains","value":"zzz"}]`}))
	if none.status != 200 || len(none.rows()) != 0 || none.json()["total"] != float64(0) {
		t.Errorf("no match: %d %s", none.status, none.body)
	}
	if !strings.Contains(string(none.body), `"data":[]`) {
		t.Errorf("an empty page must be [], not null: %s", none.body)
	}
}

func TestListPaging(t *testing.T) {
	e := newEnv(t)
	res := e.get(query(map[string]string{"page": "2", "per_page": "2"}))
	if got := names(res.rows()); res.status != 200 || !equal(got, []string{"Sample Accessories Ltd.", "Siam Paper Supply"}) {
		t.Errorf("page 2: %d %v", res.status, got)
	}
	if total := res.json()["total"]; total != float64(4) {
		t.Errorf("total = %v, want 4 (all rows, not the page)", total)
	}
	res = e.get(query(map[string]string{"page": "3", "per_page": "2"}))
	if res.status != 200 || len(res.rows()) != 0 || res.json()["total"] != float64(4) {
		t.Errorf("page past the end: %d %s", res.status, res.body)
	}
}

func TestListByIDs(t *testing.T) {
	e := newEnv(t)
	res := e.get(query(map[string]string{"ids": freePaper + "," + usedTextiles}))
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := names(res.rows()); !equal(got, []string{"Example Textiles Co.", "Siam Paper Supply"}) {
		t.Errorf("ids returned %v, want exactly the two asked for", got)
	}
	if _, has := res.json()["total"]; has {
		t.Error("many mode has no total")
	}
	if got := e.get(query(map[string]string{"ids": freePaper, "page": "2"})); got.status != 422 || len(got.fieldErrors("page")) == 0 {
		t.Errorf("ids with page: %d %s", got.status, got.body)
	}
}

func TestListRefusesWhatItDoesNotAllow(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]struct {
		params map[string]string
		field  string
	}{
		"unknown filter field":   {map[string]string{"filters": `[{"field":"version","operator":"eq","value":1}]`}, "filters"},
		"unknown sort field":     {map[string]string{"sort": "version"}, "sort"},
		"phone is not sortable":  {map[string]string{"sort": "phone"}, "sort"},
		"cursor mode is refused": {map[string]string{"cursor": ""}, "cursor"},
		"per_page 101":           {map[string]string{"per_page": "101"}, "per_page"},
	} {
		res := e.get(query(c.params))
		if res.status != 422 || len(res.fieldErrors(c.field)) == 0 {
			t.Errorf("%s: %d %s, want 422 on %q", name, res.status, res.body, c.field)
		}
	}
}

func TestGet(t *testing.T) {
	e := newEnv(t)
	res := e.get(base + "/" + usedTextiles)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["id"] != usedTextiles || d["name"] != "Example Textiles Co." || d["phone"] != "000-000-0001" ||
		d["email"] != "sales@textiles.test" || d["version"] != float64(1) {
		t.Errorf("data = %v", d)
	}
	for _, key := range []string{"created_at", "updated_at"} {
		s, _ := d[key].(string)
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			t.Errorf("%s = %q is not RFC 3339", key, s)
		}
	}
	for name, id := range map[string]string{
		"missing":           missingID,
		"not a uuid":        "not-a-uuid",
		"uuid without dash": strings.ReplaceAll(usedTextiles, "-", ""),
		"urn form":          "urn:uuid:" + usedTextiles,
		"sql":               url.PathEscape("x' or '1'='1"),
	} {
		if got := e.get(base + "/" + id); got.status != 404 || got.message() != "not found" {
			t.Errorf("%s: %d %s, want 404 not found", name, got.status, got.body)
		}
	}
}

func TestCreate(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodPost, base, map[string]any{
		"name": "  Chiang Mai Cotton  ", "phone": " +66 (0) 53-000-000 ", "email": "  Orders@Cotton.TEST ",
	})
	if res.status != 201 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["name"] != "Chiang Mai Cotton" || d["phone"] != "+66 (0) 53-000-000" || d["email"] != "orders@cotton.test" || d["version"] != float64(1) {
		t.Errorf("data = %v", d)
	}
	if d["created_at"] != d["updated_at"] {
		t.Errorf("created_at %v and updated_at %v differ on a new row", d["created_at"], d["updated_at"])
	}
	id, _ := d["id"].(string)
	var name, email string
	if err := e.pool.QueryRow(context.Background(), `select name, email from suppliers where id = $1`, id).Scan(&name, &email); err != nil {
		t.Fatalf("the row was not stored under the returned id: %v", err)
	}
	if name != "Chiang Mai Cotton" || email != "orders@cotton.test" {
		t.Errorf("stored %q %q", name, email)
	}
	if got := e.get(base + "/" + id); got.status != 200 {
		t.Errorf("get after create: %d", got.status)
	}
}

func TestCreateStoresBlankPhoneAndEmailAsNull(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string]any{
		"empty strings": map[string]any{"name": "A", "phone": "", "email": ""},
		"blank strings": map[string]any{"name": "B", "phone": "   ", "email": "  "},
		"nulls":         map[string]any{"name": "C", "phone": nil, "email": nil},
		"absent":        map[string]any{"name": "D"},
	} {
		res := e.do(http.MethodPost, base, body)
		if res.status != 201 || res.data()["phone"] != nil || res.data()["email"] != nil {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
	if n := e.count(`select count(*) from suppliers where name in ('A','B','C','D') and phone is null and email is null`); n != 4 {
		t.Errorf("%d rows stored with null phone and email, want 4: an empty string must not be stored", n)
	}
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name  string
		body  map[string]any
		field string
		want  string
	}{
		{"name missing", map[string]any{}, "name", "is required"},
		{"name empty", map[string]any{"name": ""}, "name", "is required"},
		{"name blank", map[string]any{"name": "  \t "}, "name", "is required"},
		{"name null", map[string]any{"name": nil}, "name", "is required"},
		{"name 201 characters", map[string]any{"name": long(201)}, "name", "must be at most 200 characters"},
		{"phone 51 characters", map[string]any{"name": "x", "phone": strings.Repeat("1", 51)}, "phone", "must be at most 50 characters"},
		{"phone with letters", map[string]any{"name": "x", "phone": "call me"}, "phone", "must be a phone number"},
		{"phone with a dot", map[string]any{"name": "x", "phone": "02.123.4567"}, "phone", "must be a phone number"},
		{"email without @", map[string]any{"name": "x", "email": "someone.example.test"}, "email", "must be a valid email address"},
		{"email with two @", map[string]any{"name": "x", "email": "a@b@c.test"}, "email", "must be a valid email address"},
		{"email without a local part", map[string]any{"name": "x", "email": "@example.test"}, "email", "must be a valid email address"},
		{"email without a domain", map[string]any{"name": "x", "email": "someone@"}, "email", "must be a valid email address"},
		{"email with a space", map[string]any{"name": "x", "email": "some one@example.test"}, "email", "must be a valid email address"},
		{"email with a tab", map[string]any{"name": "x", "email": "some\tone@example.test"}, "email", "contains an invalid character"},
		{"name with NUL", map[string]any{"name": "a\x00b"}, "name", "contains an invalid character"},
		{"name with a newline inside", map[string]any{"name": "a\nb"}, "name", "contains an invalid character"},
		{"name with DEL", map[string]any{"name": "a\x7fb"}, "name", "contains an invalid character"},
		{"phone with NUL", map[string]any{"name": "x", "phone": "02\x001"}, "phone", "contains an invalid character"},
		{"phone with a tab inside", map[string]any{"name": "x", "phone": "02\t1"}, "phone", "contains an invalid character"},
		{"email with NUL", map[string]any{"name": "x", "email": "a\x00@example.test"}, "email", "contains an invalid character"},
		{"phone of only a plus", map[string]any{"name": "x", "phone": "+"}, "phone", "must be a phone number"},
		{"phone of only brackets", map[string]any{"name": "x", "phone": "( )"}, "phone", "must be a phone number"},
		{"email 255 characters", map[string]any{"name": "x", "email": long(245) + "@example.test"}, "email", "must be a valid email address"},
	}
	for _, c := range cases {
		res := e.do(http.MethodPost, base, c.body)
		errs := res.fieldErrors(c.field)
		if res.status != 422 || len(errs) == 0 || errs[0] != c.want {
			t.Errorf("%s: %d %s, want 422 with %q on %q", c.name, res.status, res.body, c.want, c.field)
		}
	}
	// Every field is validated at once.
	res := e.do(http.MethodPost, base, map[string]any{"name": "", "phone": "x", "email": "y"})
	if res.status != 422 || len(res.fieldErrors("name")) == 0 || len(res.fieldErrors("phone")) == 0 || len(res.fieldErrors("email")) == 0 {
		t.Errorf("all fields: %d %s", res.status, res.body)
	}
	// The limits themselves are allowed.
	ok := e.do(http.MethodPost, base, map[string]any{"name": long(200), "phone": strings.Repeat("1", 50), "email": long(241) + "@example.test"})
	if ok.status != 201 {
		t.Errorf("values at the limits: %d %s", ok.status, ok.body)
	}
	if n := e.count(`select count(*) from suppliers`); n != 5 {
		t.Errorf("suppliers = %d, want 4 seeded and 1 created: a refused request stored something", n)
	}
}

func TestCreateCountsCharactersNotBytes(t *testing.T) {
	e := newEnv(t)
	// 200 Thai characters are 600 bytes.
	res := e.do(http.MethodPost, base, map[string]any{"name": strings.Repeat("ก", 200)})
	if res.status != 201 {
		t.Errorf("200 characters: %d %s", res.status, res.body)
	}
	res = e.do(http.MethodPost, base, map[string]any{"name": strings.Repeat("ก", 201)})
	if res.status != 422 {
		t.Errorf("201 characters: %d %s", res.status, res.body)
	}
}

func TestCreateRefusesMalformedBodies(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string]any{
		"unknown field":       map[string]any{"name": "x", "colour": "red"},
		"id from the client":  map[string]any{"name": "x", "id": missingID},
		"version":             map[string]any{"name": "x", "version": 1},
		"name of wrong type":  map[string]any{"name": 5},
		"phone of wrong type": map[string]any{"name": "x", "phone": 5},
		"not an object":       `["x"]`,
		"not json":            `{"name":`,
	} {
		if res := e.do(http.MethodPost, base, body); res.status != 400 {
			t.Errorf("%s: %d %s, want 400", name, res.status, res.body)
		}
	}
	if n := e.count(`select count(*) from suppliers`); n != 4 {
		t.Errorf("suppliers = %d: a refused request stored something", n)
	}
}

// row reads a supplier straight from the database.
func (e *env) row(id string) (name string, phone, email *string, version int, updated time.Time) {
	e.t.Helper()
	err := e.pool.QueryRow(context.Background(), `select name, phone, email, version, updated_at from suppliers where id = $1`, id).
		Scan(&name, &phone, &email, &version, &updated)
	if err != nil {
		e.t.Fatal(err)
	}
	return
}

func TestUpdateChangesOnlyTheNameWhenOnlyTheNameIsSent(t *testing.T) {
	e := newEnv(t)
	_, _, _, _, before := e.row(usedTextiles)
	res := e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 1, "name": " Renamed Textiles "})
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["name"] != "Renamed Textiles" || d["phone"] != "000-000-0001" || d["email"] != "sales@textiles.test" || d["version"] != float64(2) {
		t.Errorf("data = %v", d)
	}
	name, phone, email, version, after := e.row(usedTextiles)
	if name != "Renamed Textiles" || phone == nil || *phone != "000-000-0001" || email == nil || *email != "sales@textiles.test" || version != 2 {
		t.Errorf("stored %q %v %v v%d", name, phone, email, version)
	}
	if !after.After(before) {
		t.Errorf("updated_at did not move: %v then %v", before, after)
	}
}

func TestUpdateClearsAndSetsPhoneAndEmail(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 1, "phone": nil})
	if res.status != 200 || res.data()["phone"] != nil || res.data()["email"] != "sales@textiles.test" {
		t.Fatalf("null phone: %d %s", res.status, res.body)
	}
	if _, phone, _, _, _ := e.row(usedTextiles); phone != nil {
		t.Errorf("phone stored as %q, want null", *phone)
	}
	res = e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 2, "email": "", "phone": " 02-000-0000 "})
	if res.status != 200 || res.data()["email"] != nil || res.data()["phone"] != "02-000-0000" {
		t.Fatalf("empty email, new phone: %d %s", res.status, res.body)
	}
	if _, phone, email, _, _ := e.row(usedTextiles); email != nil || phone == nil || *phone != "02-000-0000" {
		t.Errorf("stored phone %v email %v", phone, email)
	}
	res = e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 3, "email": "New@Example.TEST"})
	if res.status != 200 || res.data()["email"] != "new@example.test" {
		t.Errorf("email is lower-cased on update: %d %s", res.status, res.body)
	}
}

func TestUpdateWithOnlyAVersionBumpsIt(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodPatch, base+"/"+freePaper, map[string]any{"version": 1})
	if res.status != 200 || res.data()["version"] != float64(2) || res.data()["name"] != "Siam Paper Supply" {
		t.Errorf("%d %s", res.status, res.body)
	}
}

func TestUpdateWithAStaleVersionIs409AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	if res := e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 1, "name": "First"}); res.status != 200 {
		t.Fatalf("first update: %d %s", res.status, res.body)
	}
	_, _, _, _, updated := e.row(usedTextiles)
	res := e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 1, "name": "Second", "phone": nil})
	if res.status != 409 || res.message() != "record was changed by someone else" {
		t.Fatalf("stale version: %d %s", res.status, res.body)
	}
	name, phone, _, version, after := e.row(usedTextiles)
	if name != "First" || phone == nil || version != 2 || !after.Equal(updated) {
		t.Errorf("a refused update changed the row: %q %v v%d", name, phone, version)
	}
	// A version from the future is stale too.
	if res := e.do(http.MethodPatch, base+"/"+usedTextiles, map[string]any{"version": 9, "name": "Third"}); res.status != 409 {
		t.Errorf("future version: %d %s", res.status, res.body)
	}
}

func TestUpdateOfAMissingSupplierIs404(t *testing.T) {
	e := newEnv(t)
	for name, id := range map[string]string{"missing": missingID, "malformed": "nope"} {
		res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "name": "x"})
		if res.status != 404 || res.message() != "not found" {
			t.Errorf("%s: %d %s, want 404", name, res.status, res.body)
		}
	}
	// An unknown id with a stale-looking version is still a 404, not a 409.
	if res := e.do(http.MethodPatch, base+"/"+missingID, map[string]any{"version": 7}); res.status != 404 {
		t.Errorf("%d %s", res.status, res.body)
	}
}

func TestUpdateValidation(t *testing.T) {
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
		{"version a string", map[string]any{"version": "1", "name": "x"}, 400, "", ""},
		{"version a fraction", map[string]any{"version": 1.5}, 400, "", ""},
		{"version too large", map[string]any{"version": 99999999999}, 400, "", ""},
		{"name null", map[string]any{"version": 1, "name": nil}, 422, "name", "is required"},
		{"name empty", map[string]any{"version": 1, "name": ""}, 422, "name", "is required"},
		{"name blank", map[string]any{"version": 1, "name": "   "}, 422, "name", "is required"},
		{"name 201 characters", map[string]any{"version": 1, "name": strings.Repeat("a", 201)}, 422, "name", "must be at most 200 characters"},
		{"phone with letters", map[string]any{"version": 1, "phone": "abc"}, 422, "phone", "must be a phone number"},
		{"phone without a digit", map[string]any{"version": 1, "phone": "+-()"}, 422, "phone", "must be a phone number"},
		{"name with NUL", map[string]any{"version": 1, "name": "a\x00b"}, 422, "name", "contains an invalid character"},
		{"phone with NUL", map[string]any{"version": 1, "phone": "1\x002"}, 422, "phone", "contains an invalid character"},
		{"email with NUL", map[string]any{"version": 1, "email": "a\x00@example.test"}, 422, "email", "contains an invalid character"},
		{"phone 51 characters", map[string]any{"version": 1, "phone": strings.Repeat("1", 51)}, 422, "phone", "must be at most 50 characters"},
		{"email without @", map[string]any{"version": 1, "email": "nope"}, 422, "email", "must be a valid email address"},
		{"unknown field", map[string]any{"version": 1, "colour": "red"}, 400, "", ""},
		{"id in the body", map[string]any{"version": 1, "id": missingID}, 400, "", ""},
		{"name of wrong type", map[string]any{"version": 1, "name": 5}, 400, "", ""},
		{"phone of wrong type", map[string]any{"version": 1, "phone": []string{"1"}}, 400, "", ""},
	}
	for _, c := range cases {
		res := e.do(http.MethodPatch, base+"/"+usedTextiles, c.body)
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
	// A refused update changes nothing, not even the version.
	if name, _, _, version, _ := e.row(usedTextiles); name != "Example Textiles Co." || version != 1 {
		t.Errorf("a refused update changed the row: %q v%d", name, version)
	}
}

// Two requests that read version 1 at the same moment: exactly one wins.
func TestConcurrentUpdatesWithTheSameVersion(t *testing.T) {
	e := newEnv(t)
	const rounds = 8
	for i := range rounds {
		id := freeTextiles
		if i%2 == 1 {
			id = freePaper
		}
		_, _, _, version, _ := e.row(id)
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
		if _, _, _, after, _ := e.row(id); after != version+1 {
			t.Fatalf("round %d: version %d, want %d: both writes took effect or none did", i, after, version+1)
		}
	}
}

func TestDelete(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodDelete, base+"/"+freeTextiles, nil)
	if res.status != 200 || res.data()["id"] != freeTextiles || res.data()["name"] != "Baan Suan Textiles" {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := e.get(base + "/" + freeTextiles); got.status != 404 {
		t.Errorf("get after delete: %d, want 404", got.status)
	}
	if again := e.do(http.MethodDelete, base+"/"+freeTextiles, nil); again.status != 404 {
		t.Errorf("second delete: %d, want 404", again.status)
	}
}

func TestDeleteOfASupplierInUseIs409AndKeepsIt(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{usedTextiles, usedAccess} {
		res := e.do(http.MethodDelete, base+"/"+id, nil)
		if res.status != 409 || res.message() != "record is in use" {
			t.Errorf("%s: %d %s, want 409 record is in use", id, res.status, res.body)
		}
		if got := e.get(base + "/" + id); got.status != 200 {
			t.Errorf("%s is gone after a refused delete: %d", id, got.status)
		}
	}
}

func TestDeleteOfAMissingSupplierIs404(t *testing.T) {
	e := newEnv(t)
	for name, id := range map[string]string{"missing": missingID, "malformed": "nope"} {
		if res := e.do(http.MethodDelete, base+"/"+id, nil); res.status != 404 {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
}

func TestWrongMethodIs405(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodPut, base+"/"+freePaper, map[string]any{"name": "x"})
	if res.status != 405 || res.header.Get("Allow") != "DELETE, GET, PATCH" {
		t.Errorf("%d Allow=%q", res.status, res.header.Get("Allow"))
	}
	res = e.do(http.MethodDelete, base, nil)
	if res.status != 405 || res.header.Get("Allow") != "GET, POST" {
		t.Errorf("%d Allow=%q", res.status, res.header.Get("Allow"))
	}
}

// With the schema broken, every route fails inside the database. The answer
// must be the fixed 500 and carry nothing the database said.
func TestNoRouteEchoesADatabaseError(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(context.Background(), `alter table suppliers rename column phone to phone_renamed`); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, base, nil},
		{http.MethodGet, base + "?ids=" + freePaper, nil},
		{http.MethodGet, base + "/" + freePaper, nil},
		{http.MethodPost, base, map[string]any{"name": "x"}},
		{http.MethodPatch, base + "/" + freePaper, map[string]any{"version": 1, "name": "x"}},
		{http.MethodDelete, base + "/" + freePaper, nil},
	} {
		res := e.do(r.method, r.path, r.body)
		want := `{"statusCode":500,"message":"internal server error"}` + "\n"
		if res.status != 500 || string(res.body) != want {
			t.Errorf("%s %s: %d %s, want the fixed 500", r.method, r.path, res.status, res.body)
		}
		if body := strings.ToLower(string(res.body)); strings.Contains(body, "phone") || strings.Contains(body, "column") || strings.Contains(body, "suppliers") || strings.Contains(body, "sqlstate") {
			t.Errorf("%s %s: the body names the database: %s", r.method, r.path, res.body)
		}
	}
	// The cause is in the log, where it belongs.
	if !strings.Contains(e.logs.String(), "phone") {
		t.Error("the real cause was not logged")
	}
}

// A statement that runs past the pool's statement timeout is a 503 with
// Retry-After, not a 500 and not a hung request. The statement waits on a
// table lock held by the test.
func TestStatementTimeoutIs503(t *testing.T) {
	e := newEnv(t)
	cfg := e.pool.Config().Copy()
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "300"
	// A regression that loses the statement timeout must fail in seconds
	// (55P03, a 500), not hang on the table lock until the test binary times out.
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "4000"
	short, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(short.Close)
	srv := e.serve(short) // shares the database, so the session is valid there

	tx, err := e.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table suppliers in access exclusive mode`); err != nil {
		t.Fatal(err)
	}

	headers := map[string]string{"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, base, nil},
		{http.MethodGet, base + "/" + freePaper, nil},
		{http.MethodPost, base, map[string]any{"name": "x"}},
		{http.MethodPatch, base + "/" + freePaper, map[string]any{"version": 1, "name": "x"}},
		{http.MethodDelete, base + "/" + freePaper, nil},
	} {
		start := time.Now()
		res := e.send(srv, r.method, r.path, r.body, headers)
		if res.status != 503 || res.message() != "server busy" || res.header.Get("Retry-After") != "5" {
			t.Errorf("%s %s: %d %s Retry-After=%q, want 503 server busy with 5", r.method, r.path, res.status, res.body, res.header.Get("Retry-After"))
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s %s took %v: the timeout did not apply", r.method, r.path, took)
		}
	}
	if !strings.Contains(e.logs.String(), "level=WARN") {
		t.Error("a timed-out statement was not logged as a warning")
	}

	// Once the lock is gone the same pool serves again.
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if res := e.send(srv, http.MethodGet, base+"/"+freePaper, nil, headers); res.status != 200 {
		t.Errorf("after the lock was released: %d %s", res.status, res.body)
	}
}
