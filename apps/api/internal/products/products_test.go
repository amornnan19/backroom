package products_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/access"
	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/config"
	"github.com/amornnan19/backroom/apps/api/internal/httpserver"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/products"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
	"github.com/amornnan19/backroom/apps/api/internal/uploads"
)

// The seeded products. Basic T-Shirt, Oxford Shirt, Slim Jeans and Canvas Tote
// are active with stock and order history; Dad Cap is a draft whose variants a
// purchase order refers to; Leather Belt is archived.
const (
	pTshirt = "01940600-0000-7000-8000-000000000001"
	pOxford = "01940600-0000-7000-8000-000000000002"
	pJeans  = "01940600-0000-7000-8000-000000000003"
	pTote   = "01940600-0000-7000-8000-000000000004"
	pCap    = "01940600-0000-7000-8000-000000000005"
	pBelt   = "01940600-0000-7000-8000-000000000006"

	vTshirtS = "01940700-0000-7000-8000-000000000001"
	vTshirtM = "01940700-0000-7000-8000-000000000002"
	vTshirtL = "01940700-0000-7000-8000-000000000003"
	vBeltBrn = "01940700-0000-7000-8000-00000000000b"
	vBeltBlk = "01940700-0000-7000-8000-00000000000c"

	catTshirts = "01940500-0000-7000-8000-000000000003"
	catTops    = "01940500-0000-7000-8000-000000000002"
	catBags    = "01940500-0000-7000-8000-000000000006"
	catHats    = "01940500-0000-7000-8000-000000000007"
	noCategory = "01940500-0000-7000-8000-0000000000ff"

	missingID = "01940600-0000-7000-8000-0000000000ff"
	base      = "/api/v1/products"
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
	prod := products.New(pool, log)
	up, err := uploads.New(pool, log, filepath.Join(e.t.TempDir(), "uploads"))
	if err != nil {
		e.t.Fatal(err)
	}
	srv, _ := httpserver.Build(config.Config{}, log, pool, func(r *httpx.Router) {
		authn.Register(r)
		r = r.WithGuard(access.New(pool, log, authn, tenant.New(pool, log)))
		prod.Register(r)
		up.Register(r)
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

func (r resp) errorKeys() []string {
	errs, _ := r.json()["errors"].(map[string]any)
	var keys []string
	for k := range errs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (r resp) message() string {
	m, _ := r.json()["message"].(string)
	return m
}

// variants is the `variants` array of a single-product response.
func (r resp) variants() []map[string]any {
	list, _ := r.data()["variants"].([]any)
	out := make([]map[string]any, len(list))
	for i, v := range list {
		out[i], _ = v.(map[string]any)
	}
	return out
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

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func query(params map[string]string) string {
	v := url.Values{}
	for k, val := range params {
		v.Set(k, val)
	}
	return base + "?" + v.Encode()
}

func skus(rows []any) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i], _ = r.(map[string]any)["sku"].(string)
	}
	return out
}

func names(rows []any) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i], _ = r.(map[string]any)["name"].(string)
	}
	return out
}

func equal(a, b []string) bool { return strings.Join(a, "|") == strings.Join(b, "|") }

// snapshot is everything stored about a product and its variants, as text, so
// a test can say "nothing changed".
func (e *env) snapshot(id string) string {
	e.t.Helper()
	ctx := context.Background()
	var product string
	err := e.pool.QueryRow(ctx, `select concat_ws('|', sku, name, category_id, status, price, cost_price, image_upload_id, version, updated_at) from products where id = $1`, id).Scan(&product)
	if err != nil {
		if err == pgx.ErrNoRows {
			return "none"
		}
		e.t.Fatal(err)
	}
	rows, err := e.pool.Query(ctx, `select concat_ws('|', id, sku, name, price_delta, version, updated_at) from product_variants where product_id = $1 order by id`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return product + "\n" + strings.Join(lines, "\n")
}

func (e *env) version(id string) int {
	e.t.Helper()
	return e.count(`select version from products where id = $1`, id)
}

// variantRow is a stored variant.
type variantRow struct {
	ID, SKU, Name string
	Delta         int64
	Version       int
}

func (e *env) storedVariants(productID string) []variantRow {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`select id::text, sku, name, price_delta, version from product_variants where product_id = $1 order by sku`, productID)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[variantRow])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func findVariant(rows []variantRow, sku string) variantRow {
	for _, r := range rows {
		if r.SKU == sku {
			return r
		}
	}
	return variantRow{}
}

// newBody is a valid create body; override replaces the keys it names.
func newBody(override map[string]any) map[string]any {
	body := map[string]any{
		"sku": "NEW-1", "name": "New Product", "category_id": catBags, "price": 10000,
		"variants": []map[string]any{{"sku": "NEW-1-A", "name": "New Product A"}},
	}
	for k, v := range override {
		if v == nil {
			delete(body, k)
		} else {
			body[k] = v
		}
	}
	return body
}

// createProduct creates a product that has no history and returns its data.
func (e *env) createProduct(override map[string]any) map[string]any {
	e.t.Helper()
	res := e.do(http.MethodPost, base, newBody(override))
	if res.status != 201 {
		e.t.Fatalf("create: %d %s", res.status, res.body)
	}
	return res.data()
}

func pngEncode(w io.Writer) error { return png.Encode(w, image.NewRGBA(image.Rect(0, 0, 2, 2))) }

// uploadImage uploads a small PNG and returns the upload's id.
func (e *env) uploadImage() string {
	e.t.Helper()
	var png bytes.Buffer
	if err := pngEncode(&png); err != nil {
		e.t.Fatal(err)
	}
	var body bytes.Buffer
	body.WriteString("--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\n\r\n")
	body.Write(png.Bytes())
	body.WriteString("\r\n--b--\r\n")
	res := e.send(e.srv, http.MethodPost, "/api/v1/uploads", body.Bytes(), map[string]string{
		"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf, "Content-Type": "multipart/form-data; boundary=b",
	})
	if res.status != 201 {
		e.t.Fatalf("upload: %d %s", res.status, res.body)
	}
	return res.data()["id"].(string)
}

func (e *env) imageUploadID(productID string) *string {
	e.t.Helper()
	var id *string
	if err := e.pool.QueryRow(context.Background(), `select image_upload_id::text from products where id = $1`, productID).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestEveryRouteNeedsASessionAndUnsafeOnesTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	routes := []struct {
		method, path string
		body         any
		unsafe       bool
	}{
		{http.MethodGet, base, nil, false},
		{http.MethodGet, base + "/" + pCap, nil, false},
		{http.MethodPost, base, newBody(map[string]any{"sku": "REFUSED-1"}), true},
		{http.MethodPatch, base + "/" + pCap, map[string]any{"version": 1, "name": "Renamed"}, true},
		{http.MethodDelete, base + "/" + pCap, nil, true},
		{http.MethodPost, bulk, map[string]any{"items": []map[string]any{bulkItem("REFUSED-2")}}, true},
		{http.MethodPatch, bulk, map[string]any{"ids": []string{pCap}, "variables": map[string]any{"name": "Renamed"}}, true},
		{http.MethodDelete, bulk, map[string]any{"ids": []string{pCap}}, true},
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
	if n := e.count(`select count(*) from products`); n != 6 {
		t.Errorf("products = %d after refused requests, want 6", n)
	}
	if n := e.count(`select count(*) from products where name = 'Renamed' or sku in ('REFUSED-1', 'REFUSED-2')`); n != 0 {
		t.Errorf("a refused request changed a product")
	}
}

func TestListDefaultOrderIsByName(t *testing.T) {
	e := newEnv(t)
	res := e.get(base)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	want := []string{"Basic T-Shirt", "Canvas Tote", "Dad Cap", "Leather Belt", "Oxford Shirt", "Slim Jeans"}
	if got := names(res.rows()); !equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}
	if total := res.json()["total"]; total != float64(6) {
		t.Errorf("total = %v, want 6", total)
	}
	first := res.rows()[0].(map[string]any)
	if len(first) != 12 {
		t.Errorf("a row has %d keys, want exactly 12: %v", len(first), first)
	}
	if _, has := first["variants"]; has {
		t.Error("a list row carries variants")
	}
	if first["sku"] != "TSHIRT-BASIC" || first["status"] != "active" || first["price"] != float64(29000) ||
		first["cost_price"] != float64(12000) || first["variant_count"] != float64(3) || first["version"] != float64(1) {
		t.Errorf("first row = %v", first)
	}
	cat, _ := first["category"].(map[string]any)
	if cat["id"] != catTshirts || cat["name"] != "T-Shirts" || len(cat) != 2 {
		t.Errorf("category = %v", first["category"])
	}
	for _, key := range []string{"created_at", "updated_at"} {
		s, _ := first[key].(string)
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			t.Errorf("%s = %q is not RFC 3339", key, s)
		}
	}
}

func TestListSortsByEveryField(t *testing.T) {
	e := newEnv(t)
	// Distinct times, in an order unlike the names and the ids.
	for id, day := range map[string]string{pTshirt: "03", pOxford: "01", pJeans: "04", pTote: "02", pCap: "06", pBelt: "05"} {
		e.exec(`update products set created_at = '2026-12-`+day+`T00:00:00Z', updated_at = '2026-12-`+day+`T00:00:00Z' where id = $1`, id)
	}
	for sort, want := range map[string][]string{
		"sku":             {"BELT-LEATHER", "CAP-DAD", "JEANS-SLIM", "SHIRT-OXFORD", "TOTE-CANVAS", "TSHIRT-BASIC"},
		"-sku":            {"TSHIRT-BASIC", "TOTE-CANVAS", "SHIRT-OXFORD", "JEANS-SLIM", "CAP-DAD", "BELT-LEATHER"},
		"name":            {"TSHIRT-BASIC", "TOTE-CANVAS", "CAP-DAD", "BELT-LEATHER", "SHIRT-OXFORD", "JEANS-SLIM"},
		"-name":           {"JEANS-SLIM", "SHIRT-OXFORD", "BELT-LEATHER", "CAP-DAD", "TOTE-CANVAS", "TSHIRT-BASIC"},
		"status":          {"TSHIRT-BASIC", "SHIRT-OXFORD", "JEANS-SLIM", "TOTE-CANVAS", "BELT-LEATHER", "CAP-DAD"},
		"-status":         {"CAP-DAD", "BELT-LEATHER", "TOTE-CANVAS", "JEANS-SLIM", "SHIRT-OXFORD", "TSHIRT-BASIC"},
		"price":           {"CAP-DAD", "TSHIRT-BASIC", "TOTE-CANVAS", "BELT-LEATHER", "SHIRT-OXFORD", "JEANS-SLIM"},
		"-price":          {"JEANS-SLIM", "SHIRT-OXFORD", "BELT-LEATHER", "TOTE-CANVAS", "TSHIRT-BASIC", "CAP-DAD"},
		"cost_price":      {"CAP-DAD", "TSHIRT-BASIC", "TOTE-CANVAS", "BELT-LEATHER", "SHIRT-OXFORD", "JEANS-SLIM"},
		"-cost_price":     {"JEANS-SLIM", "SHIRT-OXFORD", "BELT-LEATHER", "TOTE-CANVAS", "TSHIRT-BASIC", "CAP-DAD"},
		"category.name":   {"BELT-LEATHER", "TOTE-CANVAS", "JEANS-SLIM", "CAP-DAD", "TSHIRT-BASIC", "SHIRT-OXFORD"},
		"-category.name":  {"SHIRT-OXFORD", "TSHIRT-BASIC", "CAP-DAD", "JEANS-SLIM", "TOTE-CANVAS", "BELT-LEATHER"},
		"created_at":      {"SHIRT-OXFORD", "TOTE-CANVAS", "TSHIRT-BASIC", "JEANS-SLIM", "BELT-LEATHER", "CAP-DAD"},
		"-created_at":     {"CAP-DAD", "BELT-LEATHER", "JEANS-SLIM", "TSHIRT-BASIC", "TOTE-CANVAS", "SHIRT-OXFORD"},
		"updated_at":      {"SHIRT-OXFORD", "TOTE-CANVAS", "TSHIRT-BASIC", "JEANS-SLIM", "BELT-LEATHER", "CAP-DAD"},
		"-updated_at":     {"CAP-DAD", "BELT-LEATHER", "JEANS-SLIM", "TSHIRT-BASIC", "TOTE-CANVAS", "SHIRT-OXFORD"},
		"status,-price":   {"JEANS-SLIM", "SHIRT-OXFORD", "TOTE-CANVAS", "TSHIRT-BASIC", "BELT-LEATHER", "CAP-DAD"},
		"-status,name":    {"CAP-DAD", "BELT-LEATHER", "TSHIRT-BASIC", "TOTE-CANVAS", "SHIRT-OXFORD", "JEANS-SLIM"},
		"-price,sku,name": {"JEANS-SLIM", "SHIRT-OXFORD", "BELT-LEATHER", "TOTE-CANVAS", "TSHIRT-BASIC", "CAP-DAD"},
	} {
		res := e.get(query(map[string]string{"sort": sort}))
		if got := skus(res.rows()); res.status != 200 || !equal(got, want) {
			t.Errorf("sort=%s: %d %v, want %v", sort, res.status, got, want)
		}
	}
}

func TestListFilters(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]struct {
		filters string
		want    []string
	}{
		"status in": {`[{"field":"status","operator":"in","value":["draft","archived"]}]`, []string{"CAP-DAD", "BELT-LEATHER"}},
		"status eq": {`[{"field":"status","operator":"eq","value":"draft"}]`, []string{"CAP-DAD"}},
		"category":  {`[{"field":"category.id","operator":"eq","value":"` + catBags + `"}]`, []string{"TOTE-CANVAS"}},
		"price between": {`[{"field":"price","operator":"between","value":[30000,80000]}]`,
			[]string{"TOTE-CANVAS", "BELT-LEATHER", "SHIRT-OXFORD"}},
		"price gte":  {`[{"field":"price","operator":"gte","value":79000}]`, []string{"SHIRT-OXFORD", "JEANS-SLIM"}},
		"price lte":  {`[{"field":"price","operator":"lte","value":29000}]`, []string{"TSHIRT-BASIC", "CAP-DAD"}},
		"cost_price": {`[{"field":"cost_price","operator":"gt","value":50000}]`, []string{"JEANS-SLIM"}},
		"category name": {`[{"field":"category.name","operator":"contains","value":"shirt"}]`,
			[]string{"TSHIRT-BASIC"}},
		"or group on name or sku": {`[{"operator":"or","value":[` +
			`{"field":"name","operator":"contains","value":"tote"},{"field":"sku","operator":"contains","value":"cap-"}]}]`,
			[]string{"TOTE-CANVAS", "CAP-DAD"}},
		"or group is matched case-insensitively on the sku": {`[{"operator":"or","value":[` +
			`{"field":"name","operator":"contains","value":"zzz"},{"field":"sku","operator":"contains","value":"BELT"}]}]`,
			[]string{"BELT-LEATHER"}},
		"or group and status": {`[{"operator":"or","value":[` +
			`{"field":"name","operator":"contains","value":"a"},{"field":"sku","operator":"contains","value":"a"}]},` +
			`{"field":"status","operator":"in","value":["active"]},{"field":"price","operator":"lte","value":79000}]`,
			[]string{"TSHIRT-BASIC", "TOTE-CANVAS"}},
	} {
		res := e.get(query(map[string]string{"filters": c.filters, "sort": "price"}))
		if got := skus(res.rows()); res.status != 200 || !equal(got, sortedByPrice(c.want)) {
			t.Errorf("%s: %d %v, want %v (%s)", name, res.status, got, sortedByPrice(c.want), res.body)
			continue
		}
		if total := res.json()["total"]; total != float64(len(c.want)) {
			t.Errorf("%s: total = %v, want %d: the count must apply the filter too", name, total, len(c.want))
		}
	}
	none := e.get(query(map[string]string{"filters": `[{"field":"name","operator":"contains","value":"zzz"}]`}))
	if none.status != 200 || len(none.rows()) != 0 || !strings.Contains(string(none.body), `"data":[]`) {
		t.Errorf("no match: %d %s", none.status, none.body)
	}
}

// sortedByPrice puts SKUs in the ascending price order the list tests ask for.
func sortedByPrice(in []string) []string {
	price := map[string]int{"CAP-DAD": 25000, "TSHIRT-BASIC": 29000, "TOTE-CANVAS": 45000, "BELT-LEATHER": 59000, "SHIRT-OXFORD": 79000, "JEANS-SLIM": 119000}
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b string) int { return price[a] - price[b] })
	return out
}

func TestListPagingIdsAndVariantCount(t *testing.T) {
	e := newEnv(t)
	res := e.get(query(map[string]string{"page": "2", "per_page": "4"}))
	if got := names(res.rows()); res.status != 200 || !equal(got, []string{"Oxford Shirt", "Slim Jeans"}) {
		t.Errorf("page 2: %d %v", res.status, got)
	}
	if total := res.json()["total"]; total != float64(6) {
		t.Errorf("total = %v, want 6 (all rows, not the page)", total)
	}
	res = e.get(query(map[string]string{"page": "3", "per_page": "4"}))
	if res.status != 200 || len(res.rows()) != 0 || res.json()["total"] != float64(6) {
		t.Errorf("page past the end: %d %s", res.status, res.body)
	}

	res = e.get(query(map[string]string{"ids": pCap + "," + pTshirt}))
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := skus(res.rows()); !equal(got, []string{"TSHIRT-BASIC", "CAP-DAD"}) {
		t.Errorf("ids returned %v, want exactly the two asked for, by id", got)
	}
	if _, has := res.json()["total"]; has {
		t.Error("many mode has no total")
	}
	if got := e.get(query(map[string]string{"ids": pCap, "page": "2"})); got.status != 422 || len(got.fieldErrors("page")) == 0 {
		t.Errorf("ids with page: %d %s", got.status, got.body)
	}

	// variant_count follows the variants, one and zero included.
	e.do(http.MethodPost, base, newBody(nil))
	counts := map[string]float64{}
	for _, row := range e.get(base).rows() {
		m := row.(map[string]any)
		counts[m["sku"].(string)] = m["variant_count"].(float64)
	}
	want := map[string]float64{"TSHIRT-BASIC": 3, "SHIRT-OXFORD": 2, "JEANS-SLIM": 2, "TOTE-CANVAS": 1, "CAP-DAD": 2, "BELT-LEATHER": 2, "NEW-1": 1}
	for sku, n := range want {
		if counts[sku] != n {
			t.Errorf("variant_count of %s = %v, want %v", sku, counts[sku], n)
		}
	}
}

func TestListRefusesWhatItDoesNotAllow(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]struct {
		params map[string]string
		field  string
	}{
		"unknown filter field":       {map[string]string{"filters": `[{"field":"version","operator":"eq","value":1}]`}, "filters"},
		"image is not a field":       {map[string]string{"filters": `[{"field":"image_upload_id","operator":"null","value":true}]`}, "filters"},
		"variant_count not sortable": {map[string]string{"sort": "variant_count"}, "sort"},
		"category.id not sortable":   {map[string]string{"sort": "category.id"}, "sort"},
		"a status that is not one":   {map[string]string{"filters": `[{"field":"status","operator":"eq","value":"sold"}]`}, "filters"},
		"contains on a number":       {map[string]string{"filters": `[{"field":"price","operator":"contains","value":"1"}]`}, "filters"},
		"cursor mode is refused":     {map[string]string{"cursor": ""}, "cursor"},
		"per_page 101":               {map[string]string{"per_page": "101"}, "per_page"},
	} {
		res := e.get(query(c.params))
		if res.status != 422 || len(res.fieldErrors(c.field)) == 0 {
			t.Errorf("%s: %d %s, want 422 on %q", name, res.status, res.body, c.field)
		}
	}
}

// queryCounter counts the statements a pool runs.
type queryCounter struct{ n atomic.Int64 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// The number of statements one list call runs does not depend on the number
// of rows it returns (no query per product for its category or its variants).
func TestListRunsTheSameNumberOfQueriesForOneRowAndForFifty(t *testing.T) {
	e := newEnv(t)
	e.exec(`insert into products (id, sku, name, category_id, status, price)
	        select uuidv7(), 'BULK-' || n, 'Bulk ' || n, $1::uuid, 'draft', 1000 from generate_series(1, 60) n`, catBags)
	e.exec(`insert into product_variants (id, product_id, sku, name, price_delta)
	        select uuidv7(), p.id, p.sku || '-' || v, p.name || ' ' || v, 0
	        from products p cross join generate_series(1, 3) v where p.sku like 'BULK-%'`)

	cfg := e.pool.Config().Copy()
	counter := &queryCounter{}
	cfg.ConnConfig.Tracer = counter
	counted, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(counted.Close)
	srv := e.serve(counted)
	headers := map[string]string{"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf}
	e.send(srv, http.MethodGet, base+"?per_page=1", nil, headers) // warm the pool

	run := func(perPage string) (int64, int) {
		before := counter.n.Load()
		res := e.send(srv, http.MethodGet, base+"?per_page="+perPage, nil, headers)
		if res.status != 200 {
			t.Fatalf("per_page=%s: %d %s", perPage, res.status, res.body)
		}
		return counter.n.Load() - before, len(res.rows())
	}
	one, rowsOne := run("1")
	fifty, rowsFifty := run("50")
	if rowsOne != 1 || rowsFifty != 50 {
		t.Fatalf("rows = %d and %d, want 1 and 50", rowsOne, rowsFifty)
	}
	if one != fifty {
		t.Errorf("a list of 1 row ran %d statements and a list of 50 rows ran %d: a query per row", one, fifty)
	}
	// The same for the many mode.
	ids := new(strings.Builder)
	rows, err := e.pool.Query(context.Background(), `select id::text from products order by id limit 40`)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	ids.WriteString(strings.Join(list, ","))
	before := counter.n.Load()
	if res := e.send(srv, http.MethodGet, base+"?ids="+list[0], nil, headers); res.status != 200 {
		t.Fatal(res.status)
	}
	oneID := counter.n.Load() - before
	before = counter.n.Load()
	if res := e.send(srv, http.MethodGet, base+"?ids="+ids.String(), nil, headers); res.status != 200 || len(res.rows()) != 40 {
		t.Fatal(res.status)
	}
	if many := counter.n.Load() - before; many != oneID {
		t.Errorf("ids mode ran %d statements for 1 id and %d for 40", oneID, many)
	}
}

func TestGet(t *testing.T) {
	e := newEnv(t)
	res := e.get(base + "/" + pTshirt)
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["id"] != pTshirt || d["sku"] != "TSHIRT-BASIC" || d["name"] != "Basic T-Shirt" || d["status"] != "active" ||
		d["price"] != float64(29000) || d["cost_price"] != float64(12000) || d["variant_count"] != float64(3) || d["version"] != float64(1) {
		t.Errorf("data = %v", d)
	}
	if len(d) != 13 {
		t.Errorf("data has %d keys, want 13: %v", len(d), d)
	}
	cat, _ := d["category"].(map[string]any)
	if cat["id"] != catTshirts || cat["name"] != "T-Shirts" {
		t.Errorf("category = %v", d["category"])
	}
	vs := res.variants()
	if len(vs) != 3 {
		t.Fatalf("variants = %v", vs)
	}
	for i, want := range []string{"TSHIRT-BASIC-L", "TSHIRT-BASIC-M", "TSHIRT-BASIC-S"} {
		if vs[i]["sku"] != want {
			t.Errorf("variant %d = %v, want %s: variants are ordered by SKU", i, vs[i]["sku"], want)
		}
	}
	if vs[0]["id"] != vTshirtL || vs[0]["name"] != "Basic T-Shirt L" || vs[0]["price_delta"] != float64(0) || vs[0]["version"] != float64(1) || len(vs[0]) != 5 {
		t.Errorf("variant = %v", vs[0])
	}
	// A variant with a price difference.
	if got := e.get(base + "/" + pOxford).variants(); got[0]["sku"] != "SHIRT-OXFORD-L" || got[0]["price_delta"] != float64(2000) {
		t.Errorf("oxford variants = %v", got)
	}
	for name, id := range map[string]string{
		"missing":           missingID,
		"not a uuid":        "not-a-uuid",
		"uuid without dash": strings.ReplaceAll(pTshirt, "-", ""),
		"urn form":          "urn:uuid:" + pTshirt,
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
		"sku": "  polo-red  ", "name": "  Polo Shirt  ", "category_id": catTops, "status": "active", "price": 129000, "cost_price": 50000,
		"variants": []map[string]any{
			{"sku": " polo-red-m ", "name": " Polo M "},
			{"sku": "POLO-RED-L", "name": "Polo L", "price_delta": 10000},
			{"sku": "polo-red-s", "name": "Polo S", "price_delta": -9000},
		},
	})
	if res.status != 201 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["sku"] != "POLO-RED" || d["name"] != "Polo Shirt" || d["status"] != "active" || d["price"] != float64(129000) ||
		d["cost_price"] != float64(50000) || d["version"] != float64(1) || d["variant_count"] != float64(3) {
		t.Errorf("data = %v", d)
	}
	if cat, _ := d["category"].(map[string]any); cat["id"] != catTops || cat["name"] != "Tops" {
		t.Errorf("category = %v", d["category"])
	}
	if d["created_at"] != d["updated_at"] {
		t.Errorf("created_at %v and updated_at %v differ on a new row", d["created_at"], d["updated_at"])
	}
	vs := res.variants()
	if len(vs) != 3 || vs[0]["sku"] != "POLO-RED-L" || vs[1]["sku"] != "POLO-RED-M" || vs[2]["sku"] != "POLO-RED-S" ||
		vs[0]["price_delta"] != float64(10000) || vs[1]["price_delta"] != float64(0) || vs[2]["price_delta"] != float64(-9000) || vs[1]["name"] != "Polo M" {
		t.Errorf("variants = %v", vs)
	}
	id, _ := d["id"].(string)
	var sku, status string
	var price, cost int64
	if err := e.pool.QueryRow(context.Background(), `select sku, status, price, cost_price from products where id = $1`, id).Scan(&sku, &status, &price, &cost); err != nil {
		t.Fatalf("the row was not stored under the returned id: %v", err)
	}
	if sku != "POLO-RED" || status != "active" || price != 129000 || cost != 50000 {
		t.Errorf("stored %q %q %d %d", sku, status, price, cost)
	}
	stored := e.storedVariants(id)
	if len(stored) != 3 || findVariant(stored, "POLO-RED-S").Delta != -9000 {
		t.Errorf("stored variants = %v", stored)
	}
	if got := e.get(base + "/" + id); got.status != 200 || len(got.variants()) != 3 {
		t.Errorf("get after create: %d", got.status)
	}
}

func TestCreateDefaults(t *testing.T) {
	e := newEnv(t)
	d := e.createProduct(nil)
	if d["status"] != "draft" || d["cost_price"] != float64(0) || d["version"] != float64(1) {
		t.Errorf("defaults: %v", d)
	}
	for _, v := range e.get(base + "/" + d["id"].(string)).variants() {
		if v["price_delta"] != float64(0) {
			t.Errorf("a variant without price_delta has %v", v["price_delta"])
		}
	}
	// A null cost price and status are the defaults too.
	d = e.createProduct(map[string]any{"sku": "NULLS-1", "cost_price": nil, "status": nil, "variants": []map[string]any{{"sku": "NULLS-1-A", "name": "x", "price_delta": nil}}})
	if d["status"] != "draft" || d["cost_price"] != float64(0) {
		t.Errorf("defaults: %v", d)
	}
}

func TestCreateValidation(t *testing.T) {
	e := newEnv(t)
	long := func(n int) string { return strings.Repeat("a", n) }
	variant := func(sku, name string) map[string]any { return map[string]any{"sku": sku, "name": name} }
	many := func(n int) []map[string]any {
		out := make([]map[string]any, n)
		for i := range out {
			out[i] = variant(fmt.Sprintf("MANY-%d", i), "Many")
		}
		return out
	}
	cases := []struct {
		name     string
		override map[string]any
		field    string
		want     string
	}{
		{"sku missing", map[string]any{"sku": nil}, "sku", "is required"},
		{"sku empty", map[string]any{"sku": ""}, "sku", "is required"},
		{"sku blank", map[string]any{"sku": "  \t "}, "sku", "is required"},
		{"sku 65 characters", map[string]any{"sku": long(65)}, "sku", "must be at most 64 characters"},
		{"sku with a space inside", map[string]any{"sku": "AB CD"}, "sku", "may contain only letters, digits and hyphens"},
		{"sku with an underscore", map[string]any{"sku": "AB_CD"}, "sku", "may contain only letters, digits and hyphens"},
		{"sku starting with a hyphen", map[string]any{"sku": "-ABC"}, "sku", "may contain only letters, digits and hyphens"},
		{"sku with a Thai letter", map[string]any{"sku": "กข"}, "sku", "may contain only letters, digits and hyphens"},
		{"sku with a dotless i", map[string]any{"sku": "ıd-1"}, "sku", "may contain only letters, digits and hyphens"},
		{"sku with a long s", map[string]any{"sku": "ſku-1"}, "sku", "may contain only letters, digits and hyphens"},
		{"sku with NUL", map[string]any{"sku": "A\x00B"}, "sku", "may contain only letters, digits and hyphens"},
		{"name missing", map[string]any{"name": nil}, "name", "is required"},
		{"name blank", map[string]any{"name": "   "}, "name", "is required"},
		{"name null", map[string]any{"name": nil}, "name", "is required"},
		{"name 201 characters", map[string]any{"name": long(201)}, "name", "must be at most 200 characters"},
		{"name with NUL", map[string]any{"name": "a\x00b"}, "name", "contains an invalid character"},
		{"name with a newline", map[string]any{"name": "a\nb"}, "name", "contains an invalid character"},
		{"name with DEL", map[string]any{"name": "a\x7fb"}, "name", "contains an invalid character"},
		{"category missing", map[string]any{"category_id": nil}, "category_id", "is required"},
		{"category blank", map[string]any{"category_id": " "}, "category_id", "is required"},
		{"category not an id", map[string]any{"category_id": "nope"}, "category_id", "must be a valid id"},
		{"category without dashes", map[string]any{"category_id": strings.ReplaceAll(catBags, "-", "")}, "category_id", "must be a valid id"},
		{"category that does not exist", map[string]any{"category_id": noCategory}, "category_id", "does not exist"},
		{"status unknown", map[string]any{"status": "sold"}, "status", "must be draft, active or archived"},
		{"status empty", map[string]any{"status": ""}, "status", "must be draft, active or archived"},
		{"status in capitals", map[string]any{"status": "ACTIVE"}, "status", "must be draft, active or archived"},
		{"price missing", map[string]any{"price": nil}, "price", "is required"},
		{"price negative", map[string]any{"price": -1}, "price", "must be 0 or more"},
		{"price too large", map[string]any{"price": 100_000_000_000}, "price", "is too large"},
		{"cost price negative", map[string]any{"cost_price": -1}, "cost_price", "must be 0 or more"},
		{"cost price too large", map[string]any{"cost_price": 100_000_000_000}, "cost_price", "is too large"},
		{"variants missing", map[string]any{"variants": nil}, "variants", "must have at least one variant"},
		{"variants empty", map[string]any{"variants": []map[string]any{}}, "variants", "must have at least one variant"},
		{"variants 51", map[string]any{"variants": many(51)}, "variants", "must have at most 50 variants"},
		{"variant sku missing", map[string]any{"variants": []map[string]any{variant("OK-1", "a"), {"name": "b"}}}, "variants.1.sku", "is required"},
		{"variant sku too long", map[string]any{"variants": []map[string]any{variant(long(65), "a")}}, "variants.0.sku", "must be at most 64 characters"},
		{"variant sku pattern", map[string]any{"variants": []map[string]any{variant("OK-1", "a"), variant("OK-2", "b"), variant("no good", "c")}}, "variants.2.sku", "may contain only letters, digits and hyphens"},
		{"variant name missing", map[string]any{"variants": []map[string]any{{"sku": "OK-1"}}}, "variants.0.name", "is required"},
		{"variant name too long", map[string]any{"variants": []map[string]any{variant("OK-1", long(201))}}, "variants.0.name", "must be at most 200 characters"},
		{"variant name control", map[string]any{"variants": []map[string]any{variant("OK-1", "a\tb")}}, "variants.0.name", "contains an invalid character"},
		{"variant sku repeated", map[string]any{"variants": []map[string]any{variant("DUP-1", "a"), variant("DUP-2", "b"), variant("dup-1", "c")}}, "variants.2.sku", "is repeated"},
		{"variant delta too large", map[string]any{"variants": []map[string]any{{"sku": "OK-1", "name": "a", "price_delta": 100_000_000_000}}}, "variants.0.price_delta", "is too large"},
		{"variant delta too small", map[string]any{"variants": []map[string]any{{"sku": "OK-1", "name": "a", "price_delta": -100_000_000_000}}}, "variants.0.price_delta", "is too large"},
		{"variant price negative", map[string]any{"price": 1000, "variants": []map[string]any{variant("OK-1", "a"), {"sku": "OK-2", "name": "b", "price_delta": -1001}}}, "variants.1.price_delta", "would make the variant price negative"},
		{"variant with an id", map[string]any{"variants": []map[string]any{{"id": vTshirtS, "sku": "OK-1", "name": "a"}}}, "variants.0.id", "cannot be set when creating a product"},
	}
	for _, c := range cases {
		before := e.count(`select count(*) from products`)
		res := e.do(http.MethodPost, base, newBody(c.override))
		errs := res.fieldErrors(c.field)
		if res.status != 422 || len(errs) == 0 || !slices.Contains(errs, any(c.want)) {
			t.Errorf("%s: %d %s, want 422 with %q on %q", c.name, res.status, res.body, c.want, c.field)
		}
		if n := e.count(`select count(*) from products`); n != before {
			t.Errorf("%s: a refused request stored a product", c.name)
		}
	}
	// Every field is validated at once.
	res := e.do(http.MethodPost, base, map[string]any{"name": "", "status": "x", "price": -5, "variants": []map[string]any{{"sku": "", "name": ""}}})
	if want := []string{"category_id", "name", "price", "sku", "status", "variants.0.name", "variants.0.sku"}; res.status != 422 || !equal(res.errorKeys(), want) {
		t.Errorf("all fields: %d %v, want %v", res.status, res.errorKeys(), want)
	}
	if n := e.count(`select count(*) from product_variants`); n != 12 {
		t.Errorf("product_variants = %d, want the 12 seeded: a refused request stored a variant", n)
	}
}

func TestCreateAcceptsTheLimits(t *testing.T) {
	e := newEnv(t)
	variants := make([]map[string]any, 50)
	for i := range variants {
		variants[i] = map[string]any{"sku": fmt.Sprintf("LIM-%d", i), "name": strings.Repeat("ก", 200)}
	}
	variants[0]["price_delta"] = -99_999_999_999
	res := e.do(http.MethodPost, base, newBody(map[string]any{
		"sku": strings.Repeat("a", 64), "name": strings.Repeat("ก", 200), "price": 99_999_999_999, "cost_price": 99_999_999_999, "variants": variants,
	}))
	if res.status != 201 || len(res.variants()) != 50 {
		t.Errorf("values at the limits: %d %.200s", res.status, res.body)
	}
	// A variant that sells for exactly 0 is allowed.
	res = e.do(http.MethodPost, base, newBody(map[string]any{"sku": "FREE-1", "price": 1000, "variants": []map[string]any{{"sku": "FREE-1-A", "name": "x", "price_delta": -1000}}}))
	if res.status != 201 {
		t.Errorf("a variant at price 0: %d %s", res.status, res.body)
	}
}

func TestCreateSKUsAreSeparateNamespaces(t *testing.T) {
	e := newEnv(t)
	// A product SKU equal to another product's variant SKU, and a variant SKU
	// equal to a product SKU, are both fine.
	res := e.do(http.MethodPost, base, newBody(map[string]any{
		"sku": "TSHIRT-BASIC-S", "variants": []map[string]any{{"sku": "TSHIRT-BASIC", "name": "x"}},
	}))
	if res.status != 201 {
		t.Errorf("%d %s", res.status, res.body)
	}
}

func TestCreateDuplicateSKUs(t *testing.T) {
	e := newEnv(t)
	before := e.count(`select count(*) from product_variants`)
	// The product SKU exists, in another case.
	res := e.do(http.MethodPost, base, newBody(map[string]any{"sku": "tshirt-basic"}))
	if res.status != 422 || !equal(res.errorKeys(), []string{"sku"}) || res.fieldErrors("sku")[0] != "already exists" {
		t.Errorf("duplicate product sku: %d %s", res.status, res.body)
	}
	// A variant SKU exists in another product: the error is on that item.
	res = e.do(http.MethodPost, base, newBody(map[string]any{"variants": []map[string]any{
		{"sku": "NEW-1-A", "name": "a"}, {"sku": "tshirt-basic-s", "name": "b"}, {"sku": "NEW-1-C", "name": "c"},
	}}))
	if res.status != 422 || !equal(res.errorKeys(), []string{"variants.1.sku"}) || res.fieldErrors("variants.1.sku")[0] != "already exists" {
		t.Errorf("duplicate variant sku: %d %s", res.status, res.body)
	}
	if n := e.count(`select count(*) from products where sku in ('NEW-1')`); n != 0 {
		t.Error("a refused create left a product behind")
	}
	if n := e.count(`select count(*) from product_variants`); n != before {
		t.Errorf("variants = %d, want %d: a refused create left variants behind", n, before)
	}
	// The same item twice is refused before the database sees it.
	res = e.do(http.MethodPost, base, newBody(map[string]any{"variants": []map[string]any{{"sku": "A-1", "name": "a"}, {"sku": "a-1", "name": "b"}}}))
	if res.status != 422 || res.fieldErrors("variants.1.sku")[0] != "is repeated" {
		t.Errorf("repeated variant sku: %d %s", res.status, res.body)
	}
}

func TestCreateRefusesMalformedBodies(t *testing.T) {
	e := newEnv(t)
	for name, body := range map[string]any{
		"unknown field":            newBody(map[string]any{"colour": "red"}),
		"id from the client":       newBody(map[string]any{"id": missingID}),
		"version":                  newBody(map[string]any{"version": 1}),
		"image":                    newBody(map[string]any{"image": missingID}),
		"unknown field in variant": newBody(map[string]any{"variants": []map[string]any{{"sku": "A", "name": "a", "colour": "red"}}}),
		"price a string":           newBody(map[string]any{"price": "100"}),
		"price a fraction":         newBody(map[string]any{"price": 10.5}),
		"price beyond int64":       newBody(map[string]any{"price": 1e30}),
		"name of wrong type":       newBody(map[string]any{"name": 5}),
		"variants not an array":    newBody(map[string]any{"variants": "x"}),
		"variant price_delta text": newBody(map[string]any{"variants": []map[string]any{{"sku": "A", "name": "a", "price_delta": "1"}}}),
		"not an object":            `["x"]`,
		"not json":                 `{"name":`,
	} {
		if res := e.do(http.MethodPost, base, body); res.status != 400 {
			t.Errorf("%s: %d %s, want 400", name, res.status, res.body)
		}
	}
	if n := e.count(`select count(*) from products`); n != 6 {
		t.Errorf("products = %d: a refused request stored something", n)
	}
}

func TestUpdateChangesOnlyWhatIsSent(t *testing.T) {
	e := newEnv(t)
	vsBefore := e.storedVariants(pTshirt)
	var before time.Time
	if err := e.pool.QueryRow(context.Background(), `select updated_at from products where id = $1`, pTshirt).Scan(&before); err != nil {
		t.Fatal(err)
	}
	res := e.do(http.MethodPatch, base+"/"+pTshirt, map[string]any{"version": 1, "name": " Renamed Tee "})
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["name"] != "Renamed Tee" || d["sku"] != "TSHIRT-BASIC" || d["price"] != float64(29000) || d["cost_price"] != float64(12000) ||
		d["status"] != "active" || d["version"] != float64(2) || len(res.variants()) != 3 {
		t.Errorf("data = %v", d)
	}
	if cat, _ := d["category"].(map[string]any); cat["id"] != catTshirts {
		t.Errorf("category = %v", d["category"])
	}
	if got := e.storedVariants(pTshirt); fmt.Sprint(got) != fmt.Sprint(vsBefore) {
		t.Errorf("variants changed: %v, was %v", got, vsBefore)
	}
	var after time.Time
	if err := e.pool.QueryRow(context.Background(), `select updated_at from products where id = $1`, pTshirt).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.After(before) {
		t.Errorf("updated_at did not move: %v then %v", before, after)
	}
}

func TestUpdateEveryProductField(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(nil)["id"].(string)
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{
		"version": 1, "sku": " moved-1 ", "name": "Moved", "category_id": catHats, "status": "active", "price": 55500, "cost_price": 20000,
	})
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	d := res.data()
	if d["sku"] != "MOVED-1" || d["name"] != "Moved" || d["status"] != "active" || d["price"] != float64(55500) || d["cost_price"] != float64(20000) || d["version"] != float64(2) {
		t.Errorf("data = %v", d)
	}
	if cat, _ := d["category"].(map[string]any); cat["id"] != catHats || cat["name"] != "Hats" {
		t.Errorf("category = %v", d["category"])
	}
	// Status is an ordinary field: back to draft and on to archived.
	for i, status := range []string{"draft", "archived", "active"} {
		res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 2 + i, "status": status})
		if res.status != 200 || res.data()["status"] != status {
			t.Errorf("status %s: %d %s", status, res.status, res.body)
		}
	}
	// A product with history can change status too.
	if res := e.do(http.MethodPatch, base+"/"+pTshirt, map[string]any{"version": 1, "status": "archived"}); res.status != 200 {
		t.Errorf("archive an active product: %d %s", res.status, res.body)
	}
}

func TestUpdateWithOnlyAVersionBumpsIt(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodPatch, base+"/"+pCap, map[string]any{"version": 1})
	if res.status != 200 || res.data()["version"] != float64(2) || res.data()["name"] != "Dad Cap" {
		t.Errorf("%d %s", res.status, res.body)
	}
}

func TestUpdateOfVariantsOnlyBumpsTheProductVersion(t *testing.T) {
	e := newEnv(t)
	d := e.createProduct(nil)
	id := d["id"].(string)
	vid := e.storedVariants(id)[0].ID
	var before time.Time
	if err := e.pool.QueryRow(context.Background(), `select updated_at from products where id = $1`, id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{{"id": vid, "sku": "NEW-1-A", "name": "Renamed variant"}}})
	if res.status != 200 || res.data()["version"] != float64(2) {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if e.version(id) != 2 {
		t.Errorf("stored version = %d, want 2", e.version(id))
	}
	var after time.Time
	if err := e.pool.QueryRow(context.Background(), `select updated_at from products where id = $1`, id).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.After(before) {
		t.Error("updated_at did not move on a variants-only change")
	}
	if got := e.storedVariants(id); len(got) != 1 || got[0].Name != "Renamed variant" || got[0].Version != 2 {
		t.Errorf("variants = %v", got)
	}
}

func TestUpdateVariantsIsTheCompleteNewSet(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(map[string]any{"variants": []map[string]any{
		{"sku": "SET-A", "name": "A"}, {"sku": "SET-B", "name": "B", "price_delta": 100}, {"sku": "SET-C", "name": "C"},
	}})["id"].(string)
	stored := e.storedVariants(id)
	a, b, c := findVariant(stored, "SET-A"), findVariant(stored, "SET-B"), findVariant(stored, "SET-C")

	// A is kept untouched, B is changed, C is deleted, D is new. Their SKUs
	// are reused: D takes the SKU that C had.
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{
		{"sku": "SET-C", "name": "D takes C's sku"},
		{"id": b.ID, "sku": "SET-B2", "name": "B changed", "price_delta": 250},
		{"id": a.ID, "sku": "SET-A", "name": "A"},
	}})
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	got := res.variants()
	if len(got) != 3 || got[0]["sku"] != "SET-A" || got[1]["sku"] != "SET-B2" || got[2]["sku"] != "SET-C" {
		t.Fatalf("variants = %v", got)
	}
	if got[0]["id"] != a.ID || got[1]["id"] != b.ID {
		t.Errorf("an item with an id must keep its row: %v", got)
	}
	if got[2]["id"] == c.ID || got[2]["name"] != "D takes C's sku" {
		t.Errorf("an item without an id is a new row: %v", got[2])
	}
	if got[1]["price_delta"] != float64(250) || got[1]["name"] != "B changed" || got[1]["version"] != float64(2) {
		t.Errorf("changed variant = %v", got[1])
	}
	if got[0]["version"] != float64(1) {
		t.Errorf("an unchanged variant was bumped to version %v", got[0]["version"])
	}
	if res.data()["variant_count"] != float64(3) {
		t.Errorf("variant_count = %v", res.data()["variant_count"])
	}
	if n := e.count(`select count(*) from product_variants where id = $1`, c.ID); n != 0 {
		t.Error("the absent variant was not deleted")
	}
	// A price difference is left as 0 when it is not sent.
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 2, "variants": []map[string]any{{"id": b.ID, "sku": "SET-B2", "name": "B changed"}}})
	if res.status != 200 || len(res.variants()) != 1 || res.variants()[0]["price_delta"] != float64(0) {
		t.Errorf("replace by one: %d %s", res.status, res.body)
	}
	// An empty set is refused.
	if res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 3, "variants": []map[string]any{}}); res.status != 422 || res.fieldErrors("variants")[0] != "must have at least one variant" {
		t.Errorf("empty set: %d %s", res.status, res.body)
	}
}

func TestUpdateRefusesAVariantOfAnotherProduct(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot(pBelt)
	other := e.snapshot(pTshirt)
	res := e.do(http.MethodPatch, base+"/"+pBelt, map[string]any{"version": 1, "name": "Should not stick", "variants": []map[string]any{
		{"id": vBeltBrn, "sku": "BELT-LEATHER-BRN", "name": "Leather Belt Brown"},
		{"id": vTshirtS, "sku": "STOLEN-1", "name": "Stolen"},
	}})
	if res.status != 422 || !equal(res.errorKeys(), []string{"variants.1.id"}) || res.fieldErrors("variants.1.id")[0] != "does not belong to this product" {
		t.Fatalf("foreign variant: %d %s", res.status, res.body)
	}
	if got := e.snapshot(pBelt); got != before {
		t.Errorf("a refused update changed the product:\n%s\nwas\n%s", got, before)
	}
	if got := e.snapshot(pTshirt); got != other {
		t.Error("a refused update changed another product")
	}
	// An id nobody has is the same refusal; so is the same id twice.
	res = e.do(http.MethodPatch, base+"/"+pBelt, map[string]any{"version": 1, "variants": []map[string]any{{"id": missingID, "sku": "X-1", "name": "x"}}})
	if res.status != 422 || res.fieldErrors("variants.0.id")[0] != "does not belong to this product" {
		t.Errorf("unknown variant id: %d %s", res.status, res.body)
	}
	res = e.do(http.MethodPatch, base+"/"+pBelt, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": vBeltBrn, "sku": "BELT-LEATHER-BRN", "name": "a"}, {"id": vBeltBrn, "sku": "BELT-X", "name": "b"},
	}})
	if res.status != 422 || res.fieldErrors("variants.1.id")[0] != "is repeated" {
		t.Errorf("repeated variant id: %d %s", res.status, res.body)
	}
	res = e.do(http.MethodPatch, base+"/"+pBelt, map[string]any{"version": 1, "variants": []map[string]any{{"id": "nope", "sku": "X-1", "name": "x"}}})
	if res.status != 422 || res.fieldErrors("variants.0.id")[0] != "must be a valid id" {
		t.Errorf("malformed variant id: %d %s", res.status, res.body)
	}
	if got := e.snapshot(pBelt); got != before {
		t.Error("a refused update changed the product")
	}
}

func TestUpdateRemovingAVariantWithHistoryIs409AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot(pTshirt)
	// Drop S (stock and orders refer to it), rename the product, change M and
	// add a new variant: none of it may stick.
	res := e.do(http.MethodPatch, base+"/"+pTshirt, map[string]any{"version": 1, "name": "Should not stick", "variants": []map[string]any{
		{"id": vTshirtM, "sku": "TSHIRT-BASIC-M", "name": "Changed M"},
		{"id": vTshirtL, "sku": "TSHIRT-BASIC-L", "name": "Basic T-Shirt L"},
		{"sku": "TSHIRT-BASIC-XL", "name": "New XL"},
	}})
	if res.status != 409 || res.message() != "record is in use" {
		t.Fatalf("%d %s, want 409 record is in use", res.status, res.body)
	}
	if got := e.snapshot(pTshirt); got != before {
		t.Errorf("a refused update changed the product:\n%s\nwas\n%s", got, before)
	}
	if n := e.count(`select count(*) from product_variants where sku = 'TSHIRT-BASIC-XL'`); n != 0 {
		t.Error("the new variant was kept")
	}
	// The same product can still be saved with all its variants.
	res = e.do(http.MethodPatch, base+"/"+pTshirt, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": vTshirtS, "sku": "TSHIRT-BASIC-S", "name": "Basic T-Shirt S"},
		{"id": vTshirtM, "sku": "TSHIRT-BASIC-M", "name": "Changed M"},
		{"id": vTshirtL, "sku": "TSHIRT-BASIC-L", "name": "Basic T-Shirt L"},
	}})
	if res.status != 200 || res.data()["version"] != float64(2) {
		t.Errorf("save with every variant: %d %s", res.status, res.body)
	}
}

func TestUpdateWithAStaleVersionIs409AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(nil)["id"].(string)
	if res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "name": "First"}); res.status != 200 {
		t.Fatalf("first update: %d %s", res.status, res.body)
	}
	before := e.snapshot(id)
	vid := e.storedVariants(id)[0].ID
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "name": "Second", "price": 1, "status": "active", "variants": []map[string]any{
		{"id": vid, "sku": "NEW-1-A", "name": "Changed by a stale update"}, {"sku": "NEW-1-Z", "name": "Added by a stale update"},
	}})
	if res.status != 409 || res.message() != "record was changed by someone else" {
		t.Fatalf("stale version: %d %s", res.status, res.body)
	}
	if got := e.snapshot(id); got != before {
		t.Errorf("a refused update changed the product or its variants:\n%s\nwas\n%s", got, before)
	}
	// A version from the future is stale too.
	if res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 9, "name": "Third"}); res.status != 409 {
		t.Errorf("future version: %d %s", res.status, res.body)
	}
	// A stale version beats an id that is not this product's: the versioned
	// update decides first.
	if res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{{"id": vTshirtS, "sku": "X-1", "name": "x"}}}); res.status != 409 {
		t.Errorf("stale version with a foreign id: %d %s", res.status, res.body)
	}
}

func TestUpdateOfAMissingProductIs404(t *testing.T) {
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

func TestUpdateKeepsTheResultingVariantPricesNonNegative(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(map[string]any{"price": 1000, "variants": []map[string]any{
		{"sku": "NEG-A", "name": "A", "price_delta": -500}, {"sku": "NEG-B", "name": "B"},
	}})["id"].(string)
	a := findVariant(e.storedVariants(id), "NEG-A")

	// Lowering the price alone below a variant's negative difference.
	before := e.snapshot(id)
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "price": 499})
	if res.status != 422 || res.fieldErrors("price")[0] != "would make a variant price negative" {
		t.Fatalf("lower price: %d %s", res.status, res.body)
	}
	if got := e.snapshot(id); got != before {
		t.Error("a refused update changed the product")
	}
	if res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "price": 500, "name": "ok"}); res.status != 200 {
		t.Errorf("price at the edge: %d %s", res.status, res.body)
	}
	// New differences are checked against the price in effect after the update.
	before = e.snapshot(id)
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 2, "variants": []map[string]any{
		{"id": a.ID, "sku": "NEG-A", "name": "A", "price_delta": -501},
	}})
	if res.status != 422 || res.fieldErrors("variants.0.price_delta")[0] != "would make the variant price negative" {
		t.Fatalf("variant against the stored price: %d %s", res.status, res.body)
	}
	if got := e.snapshot(id); got != before {
		t.Error("a refused update changed the product")
	}
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 2, "price": 100, "variants": []map[string]any{
		{"id": a.ID, "sku": "NEG-A", "name": "A", "price_delta": -100},
	}})
	if res.status != 200 || res.data()["price"] != float64(100) {
		t.Errorf("a lower price with matching differences: %d %s", res.status, res.body)
	}
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 3, "price": 50, "variants": []map[string]any{
		{"id": a.ID, "sku": "NEG-A", "name": "A", "price_delta": -100},
	}})
	if res.status != 422 || res.fieldErrors("variants.0.price_delta") == nil {
		t.Errorf("a lower price that the sent differences do not fit: %d %s", res.status, res.body)
	}
}

func TestUpdateDuplicateSKUs(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(nil)["id"].(string)
	vid := e.storedVariants(id)[0].ID
	before := e.snapshot(id)
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "sku": "tshirt-basic"})
	if res.status != 422 || !equal(res.errorKeys(), []string{"sku"}) || res.fieldErrors("sku")[0] != "already exists" {
		t.Errorf("duplicate product sku: %d %s", res.status, res.body)
	}
	// Keeping its own SKU is no collision; a SKU of another product's variant is.
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": vid, "sku": "NEW-1-A", "name": "kept"}, {"sku": "TSHIRT-BASIC-M", "name": "collides"},
	}})
	if res.status != 422 || !equal(res.errorKeys(), []string{"variants.1.sku"}) || res.fieldErrors("variants.1.sku")[0] != "already exists" {
		t.Errorf("duplicate variant sku: %d %s", res.status, res.body)
	}
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": vid, "sku": "TSHIRT-BASIC-L", "name": "taken by an update"},
	}})
	if res.status != 422 || !equal(res.errorKeys(), []string{"variants.0.sku"}) {
		t.Errorf("duplicate variant sku on an existing variant: %d %s", res.status, res.body)
	}
	if got := e.snapshot(id); got != before {
		t.Error("a refused update changed the product")
	}
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "category_id": noCategory})
	if res.status != 422 || res.fieldErrors("category_id")[0] != "does not exist" {
		t.Errorf("missing category: %d %s", res.status, res.body)
	}
}

func TestUpdateCanRenameVariantSKUsWithinTheSet(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(map[string]any{"variants": []map[string]any{
		{"sku": "CH-X", "name": "X"}, {"sku": "CH-Y", "name": "Y"},
	}})["id"].(string)
	stored := e.storedVariants(id)
	x, y := findVariant(stored, "CH-X"), findVariant(stored, "CH-Y")

	// A swap.
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": x.ID, "sku": "CH-Y", "name": "X"}, {"id": y.ID, "sku": "CH-X", "name": "Y"},
	}})
	if res.status != 200 {
		t.Fatalf("swap: %d %s", res.status, res.body)
	}
	if got := findVariant(e.storedVariants(id), "CH-Y"); got.ID != x.ID {
		t.Errorf("after the swap CH-Y belongs to %s, want %s", got.ID, x.ID)
	}
	if got := findVariant(e.storedVariants(id), "CH-X"); got.ID != y.ID {
		t.Errorf("after the swap CH-X belongs to %s, want %s", got.ID, y.ID)
	}

	// A chain: X (now CH-Y) -> CH-Z, Y (now CH-X) -> CH-Y.
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 2, "variants": []map[string]any{
		{"id": x.ID, "sku": "CH-Z", "name": "X"}, {"id": y.ID, "sku": "CH-Y", "name": "Y"},
	}})
	if res.status != 200 {
		t.Fatalf("chain: %d %s", res.status, res.body)
	}
	if got := findVariant(e.storedVariants(id), "CH-Z"); got.ID != x.ID {
		t.Errorf("after the chain CH-Z belongs to %s, want %s", got.ID, x.ID)
	}
	if n := e.count(`select count(*) from product_variants where sku like '~%'`); n != 0 {
		t.Errorf("%d placeholders survive a successful request", n)
	}
}

func TestUpdateRefusedVariantSKUsLeaveNoPlaceholder(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(map[string]any{"variants": []map[string]any{
		{"sku": "PH-X", "name": "X"}, {"sku": "PH-Y", "name": "Y"},
	}})["id"].(string)
	stored := e.storedVariants(id)
	x, y := findVariant(stored, "PH-X"), findVariant(stored, "PH-Y")
	before := e.snapshot(id)

	// A real collision with another product's variant, after a rename that
	// parks the row.
	res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": x.ID, "sku": "PH-Y", "name": "X"}, {"id": y.ID, "sku": "TSHIRT-BASIC-M", "name": "Y"},
	}})
	if res.status != 422 || !equal(res.errorKeys(), []string{"variants.1.sku"}) || res.fieldErrors("variants.1.sku")[0] != "already exists" {
		t.Errorf("collision with another product: %d %s", res.status, res.body)
	}
	// The same SKU twice in one request.
	res = e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "variants": []map[string]any{
		{"id": x.ID, "sku": "PH-Z", "name": "X"}, {"id": y.ID, "sku": "PH-Z", "name": "Y"},
	}})
	if res.status != 422 {
		t.Errorf("duplicate inside the request: %d %s", res.status, res.body)
	}
	if n := e.count(`select count(*) from product_variants where sku like '~%'`); n != 0 {
		t.Errorf("%d placeholders survive a failed request", n)
	}
	if got := e.snapshot(id); got != before {
		t.Error("a refused update changed the product")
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
		{"sku null", map[string]any{"version": 1, "sku": nil}, 422, "sku", "is required"},
		{"sku empty", map[string]any{"version": 1, "sku": " "}, 422, "sku", "is required"},
		{"sku pattern", map[string]any{"version": 1, "sku": "a b"}, 422, "sku", "may contain only letters, digits and hyphens"},
		{"sku 65 characters", map[string]any{"version": 1, "sku": strings.Repeat("a", 65)}, 422, "sku", "must be at most 64 characters"},
		{"name null", map[string]any{"version": 1, "name": nil}, 422, "name", "is required"},
		{"name blank", map[string]any{"version": 1, "name": "   "}, 422, "name", "is required"},
		{"name 201 characters", map[string]any{"version": 1, "name": strings.Repeat("a", 201)}, 422, "name", "must be at most 200 characters"},
		{"name with NUL", map[string]any{"version": 1, "name": "a\x00b"}, 422, "name", "contains an invalid character"},
		{"category null", map[string]any{"version": 1, "category_id": nil}, 422, "category_id", "is required"},
		{"category empty", map[string]any{"version": 1, "category_id": ""}, 422, "category_id", "is required"},
		{"category not an id", map[string]any{"version": 1, "category_id": "x"}, 422, "category_id", "must be a valid id"},
		{"status null", map[string]any{"version": 1, "status": nil}, 422, "status", "must be draft, active or archived"},
		{"status unknown", map[string]any{"version": 1, "status": "sold"}, 422, "status", "must be draft, active or archived"},
		{"price null", map[string]any{"version": 1, "price": nil}, 422, "price", "is required"},
		{"price negative", map[string]any{"version": 1, "price": -1}, 422, "price", "must be 0 or more"},
		{"price too large", map[string]any{"version": 1, "price": 100_000_000_000}, 422, "price", "is too large"},
		{"cost price null", map[string]any{"version": 1, "cost_price": nil}, 422, "cost_price", "is required"},
		{"cost price negative", map[string]any{"version": 1, "cost_price": -1}, 422, "cost_price", "must be 0 or more"},
		{"cost price too large", map[string]any{"version": 1, "cost_price": 100_000_000_000}, 422, "cost_price", "is too large"},
		{"variants null", map[string]any{"version": 1, "variants": nil}, 422, "variants", "must have at least one variant"},
		{"variants 51", map[string]any{"version": 1, "variants": func() []map[string]any {
			out := make([]map[string]any, 51)
			for i := range out {
				out[i] = map[string]any{"sku": fmt.Sprintf("V-%d", i), "name": "v"}
			}
			return out
		}()}, 422, "variants", "must have at most 50 variants"},
		{"variant name missing", map[string]any{"version": 1, "variants": []map[string]any{{"sku": "A"}}}, 422, "variants.0.name", "is required"},
		{"variant sku repeated", map[string]any{"version": 1, "variants": []map[string]any{{"sku": "A", "name": "a"}, {"sku": "a", "name": "b"}}}, 422, "variants.1.sku", "is repeated"},
		{"variant delta too large", map[string]any{"version": 1, "variants": []map[string]any{{"sku": "A", "name": "a", "price_delta": 100_000_000_000}}}, 422, "variants.0.price_delta", "is too large"},
		{"unknown field", map[string]any{"version": 1, "colour": "red"}, 400, "", ""},
		{"unknown field in a variant", map[string]any{"version": 1, "variants": []map[string]any{{"sku": "A", "name": "a", "colour": "red"}}}, 400, "", ""},
		{"image", map[string]any{"version": 1, "image": missingID}, 400, "", ""},
		{"id in the body", map[string]any{"version": 1, "id": missingID}, 400, "", ""},
		{"name of wrong type", map[string]any{"version": 1, "name": 5}, 400, "", ""},
		{"price a string", map[string]any{"version": 1, "price": "5"}, 400, "", ""},
		{"variants not an array", map[string]any{"version": 1, "variants": "x"}, 400, "", ""},
	}
	before := e.snapshot(pCap)
	for _, c := range cases {
		res := e.do(http.MethodPatch, base+"/"+pCap, c.body)
		if res.status != c.status {
			t.Errorf("%s: %d %s, want %d", c.name, res.status, res.body, c.status)
			continue
		}
		if c.field != "" {
			if errs := res.fieldErrors(c.field); !slices.Contains(errs, any(c.want)) {
				t.Errorf("%s: %s, want %q on %q", c.name, res.body, c.want, c.field)
			}
		}
	}
	// A refused update changes nothing, not even the version.
	if got := e.snapshot(pCap); got != before {
		t.Errorf("a refused update changed the product:\n%s\nwas\n%s", got, before)
	}
}

// Two requests that read the same version at the same moment: exactly one
// wins, and the loser changes nothing.
func TestConcurrentUpdatesWithTheSameVersion(t *testing.T) {
	e := newEnv(t)
	ids := []string{e.createProduct(map[string]any{"sku": "RACE-1", "variants": []map[string]any{{"sku": "RACE-1-A", "name": "a"}}})["id"].(string),
		e.createProduct(map[string]any{"sku": "RACE-2", "variants": []map[string]any{{"sku": "RACE-2-A", "name": "a"}}})["id"].(string)}
	const rounds = 8
	for i := range rounds {
		id := ids[i%2]
		version := e.version(id)
		start := make(chan struct{})
		results := make(chan int, 2)
		for _, name := range []string{"Left", "Right"} {
			go func() {
				<-start
				results <- e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": version, "name": name, "variants": []map[string]any{
					{"sku": "RACE-" + name, "name": name},
				}}).status
			}()
		}
		close(start)
		a, b := <-results, <-results
		if !(a == 200 && b == 409) && !(a == 409 && b == 200) {
			t.Fatalf("round %d: statuses %d and %d, want one 200 and one 409", i, a, b)
		}
		if after := e.version(id); after != version+1 {
			t.Fatalf("round %d: version %d, want %d: both writes took effect or none did", i, after, version+1)
		}
		if n := e.count(`select count(*) from product_variants where product_id = $1`, id); n != 1 {
			t.Fatalf("round %d: %d variants, want 1: the loser's variants were written", i, n)
		}
		// The next round's variants take the winner's SKU away again.
		e.exec(`update product_variants set sku = $2 where product_id = $1`, id, fmt.Sprintf("RACE-RESET-%d", i))
	}
}

func TestDelete(t *testing.T) {
	e := newEnv(t)
	id := e.createProduct(map[string]any{"variants": []map[string]any{{"sku": "GONE-A", "name": "a"}, {"sku": "GONE-B", "name": "b"}}})["id"].(string)
	res := e.do(http.MethodDelete, base+"/"+id, nil)
	if res.status != 200 || res.data()["id"] != id || res.data()["name"] != "New Product" || len(res.variants()) != 2 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := e.get(base + "/" + id); got.status != 404 {
		t.Errorf("get after delete: %d, want 404", got.status)
	}
	if n := e.count(`select count(*) from product_variants where sku like 'GONE-%'`); n != 0 {
		t.Errorf("%d variants left after deleting their product", n)
	}
	if again := e.do(http.MethodDelete, base+"/"+id, nil); again.status != 404 {
		t.Errorf("second delete: %d, want 404", again.status)
	}
}

func TestOnlyADraftCanBeDeleted(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{pTshirt, pBelt} { // active and archived
		before := e.snapshot(id)
		res := e.do(http.MethodDelete, base+"/"+id, nil)
		if res.status != 409 || res.message() != "only draft products can be deleted" {
			t.Errorf("%s: %d %s, want 409 only draft products can be deleted", id, res.status, res.body)
		}
		if got := e.snapshot(id); got != before {
			t.Errorf("%s changed or went after a refused delete", id)
		}
	}
	// A product made active through PATCH is no longer deletable either.
	id := e.createProduct(nil)["id"].(string)
	e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "status": "active"})
	if res := e.do(http.MethodDelete, base+"/"+id, nil); res.status != 409 {
		t.Errorf("active product: %d %s", res.status, res.body)
	}
}

func TestDeleteOfADraftWithHistoryIs409AndKeepsEverything(t *testing.T) {
	e := newEnv(t)
	before := e.snapshot(pCap)
	res := e.do(http.MethodDelete, base+"/"+pCap, nil)
	if res.status != 409 || res.message() != "record is in use" {
		t.Fatalf("%d %s, want 409 record is in use", res.status, res.body)
	}
	if got := e.snapshot(pCap); got != before {
		t.Errorf("a refused delete changed the product:\n%s\nwas\n%s", got, before)
	}
	if n := e.count(`select count(*) from product_variants where product_id = $1`, pCap); n != 2 {
		t.Errorf("variants = %d, want 2", n)
	}
}

func TestDeleteOfAMissingProductIs404(t *testing.T) {
	e := newEnv(t)
	for name, id := range map[string]string{"missing": missingID, "malformed": "nope"} {
		if res := e.do(http.MethodDelete, base+"/"+id, nil); res.status != 404 {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
}

func TestWrongMethodIs405(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodPut, base+"/"+pCap, map[string]any{"name": "x"})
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
	if _, err := e.pool.Exec(context.Background(), `alter table products rename column cost_price to cost_price_renamed`); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, base, nil},
		{http.MethodGet, base + "?ids=" + pCap, nil},
		{http.MethodGet, base + "/" + pCap, nil},
		{http.MethodPost, base, newBody(nil)},
		{http.MethodPatch, base + "/" + pCap, map[string]any{"version": 1, "name": "x"}},
		{http.MethodPatch, base + "/" + pCap, map[string]any{"version": 1, "variants": []map[string]any{{"sku": "X-1", "name": "x"}}}},
		{http.MethodDelete, base + "/" + pCap, nil},
		{http.MethodPost, bulk, map[string]any{"items": []map[string]any{bulkItem("ECHO-1")}}},
		{http.MethodPatch, bulk, map[string]any{"ids": []string{pCap}, "variables": map[string]any{"status": "active"}}},
		{http.MethodDelete, bulk, map[string]any{"ids": []string{pCap}}},
	} {
		res := e.do(r.method, r.path, r.body)
		want := `{"statusCode":500,"message":"internal server error"}` + "\n"
		if res.status != 500 || string(res.body) != want {
			t.Errorf("%s %s: %d %s, want the fixed 500", r.method, r.path, res.status, res.body)
		}
		if body := strings.ToLower(string(res.body)); strings.Contains(body, "cost_price") || strings.Contains(body, "column") || strings.Contains(body, "products") || strings.Contains(body, "sqlstate") {
			t.Errorf("%s %s: the body names the database: %s", r.method, r.path, res.body)
		}
	}
	// The cause is in the log, where it belongs.
	if !strings.Contains(e.logs.String(), "cost_price") {
		t.Error("the real cause was not logged")
	}
}

func TestResourceDefinitionIsValid(t *testing.T) {
	if err := products.Resource().Validate(); err != nil {
		t.Fatal(err)
	}
}

// image is the `image` of a product's data: nil for null, else {id, url}.
func imageOf(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	v, present := data["image"]
	if !present {
		t.Fatalf("no image key in %v", data)
	}
	m, _ := v.(map[string]any)
	return m
}

func TestAProductWithoutAnImageHasANullImage(t *testing.T) {
	e := newEnv(t)
	d := e.createProduct(nil)
	if imageOf(t, d) != nil || e.imageUploadID(d["id"].(string)) != nil {
		t.Errorf("created without an image: %v", d["image"])
	}
	// Every read has the key, null here.
	if imageOf(t, e.get(base+"/"+pCap).data()) != nil {
		t.Error("show: the image is not null")
	}
	for _, row := range e.get(base).rows() {
		if m := row.(map[string]any); m["image"] != nil {
			t.Errorf("list: %v has an image", m["sku"])
		}
	}
	// And `null` on create is the same as absent.
	res := e.send(e.srv, http.MethodPost, base, `{"sku":"NULL-IMG-2","name":"n","category_id":"`+catBags+`","price":1,"image_upload_id":null,"variants":[{"sku":"NULL-IMG-2-A","name":"a"}]}`,
		map[string]string{"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf})
	if res.status != 201 || imageOf(t, res.data()) != nil {
		t.Errorf("create with a null image: %d %s", res.status, res.body)
	}
}

func TestCreateWithAnImage(t *testing.T) {
	e := newEnv(t)
	up := e.uploadImage()
	d := e.createProduct(map[string]any{"image_upload_id": up})
	id := d["id"].(string)
	want := map[string]any{"id": up, "url": "/api/v1/uploads/" + up + "/content"}
	if got := imageOf(t, d); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("created image = %v, want %v", got, want)
	}
	if got := e.imageUploadID(id); got == nil || *got != up {
		t.Errorf("stored image = %v", got)
	}
	if got := imageOf(t, e.get(base+"/"+id).data()); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("show image = %v", got)
	}
	var listed map[string]any
	for _, row := range e.get(query(map[string]string{"filters": `[{"field":"sku","operator":"eq","value":"NEW-1"}]`})).rows() {
		listed = row.(map[string]any)
	}
	if listed == nil || fmt.Sprint(listed["image"]) != fmt.Sprint(want) {
		t.Errorf("list image = %v", listed)
	}
	if many := e.get(base + "?ids=" + id).rows(); len(many) != 1 || fmt.Sprint(many[0].(map[string]any)["image"]) != fmt.Sprint(want) {
		t.Errorf("many image = %v", many)
	}
	// The url serves the image.
	if res := e.get(want["url"].(string)); res.status != 200 || res.header.Get("Content-Type") != "image/png" {
		t.Errorf("the url: %d %s", res.status, res.header.Get("Content-Type"))
	}
}

func TestUpdateSetsChangesAndRemovesTheImage(t *testing.T) {
	e := newEnv(t)
	first, second := e.uploadImage(), e.uploadImage()
	id := e.createProduct(nil)["id"].(string)
	version := 1
	patch := func(body map[string]any) resp {
		e.t.Helper()
		body["version"] = version
		res := e.do(http.MethodPatch, base+"/"+id, body)
		if res.status == 200 {
			version++
		}
		return res
	}
	stored := func() string {
		if got := e.imageUploadID(id); got != nil {
			return *got
		}
		return "none"
	}

	if res := patch(map[string]any{"image_upload_id": first}); res.status != 200 || imageOf(t, res.data())["id"] != first || stored() != first {
		t.Fatalf("set: %d %s (stored %s)", res.status, res.body, stored())
	}
	// Absent leaves it alone.
	if res := patch(map[string]any{"name": "Renamed"}); res.status != 200 || imageOf(t, res.data())["id"] != first || stored() != first {
		t.Errorf("absent: %d %s (stored %s)", res.status, res.body, stored())
	}
	if res := patch(map[string]any{"image_upload_id": second}); res.status != 200 || imageOf(t, res.data())["id"] != second || stored() != second {
		t.Errorf("change: %d %s (stored %s)", res.status, res.body, stored())
	}
	// null removes it, and leaves the row of the upload alone.
	res := patch(map[string]any{"image_upload_id": nil})
	if res.status != 200 || res.data()["image"] != nil || stored() != "none" {
		t.Errorf("null: %d %s (stored %s)", res.status, res.body, stored())
	}
	if n := e.count(`select count(*) from uploads`); n != 2 {
		t.Errorf("uploads = %d, want 2: removing an image deletes no upload", n)
	}
	if res := patch(map[string]any{"image_upload_id": first, "name": "Again"}); res.status != 200 || stored() != first {
		t.Errorf("set again: %d %s", res.status, res.body)
	}
}

func TestAnImageThatIsNotValidIs422AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	up := e.uploadImage()
	id := e.createProduct(map[string]any{"image_upload_id": up})["id"].(string)
	before := e.snapshot(id)
	unknown := "01940900-0000-7000-8000-0000000000ff"
	for name, tc := range map[string]struct {
		value any
		want  string
	}{
		"unknown":       {unknown, "does not exist"},
		"not a uuid":    {"not-a-uuid", "is not valid"},
		"empty":         {"", "is not valid"},
		"a number":      {12, ""},
		"not canonical": {strings.ReplaceAll(up, "-", ""), "is not valid"},
	} {
		res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "name": "Changed", "image_upload_id": tc.value})
		if tc.want == "" {
			if res.status != 400 {
				t.Errorf("%s: update %d %s, want 400", name, res.status, res.body)
			}
			continue
		}
		if f := res.fieldErrors("image_upload_id"); res.status != 422 || len(f) != 1 || f[0] != tc.want {
			t.Errorf("%s: update %d %s", name, res.status, res.body)
		}
		before2 := e.count(`select count(*) from products`)
		res = e.do(http.MethodPost, base, newBody(map[string]any{"sku": "IMG-" + strings.ToUpper(strings.ReplaceAll(name, " ", "-")), "image_upload_id": tc.value}))
		if f := res.fieldErrors("image_upload_id"); res.status != 422 || len(f) != 1 || f[0] != tc.want {
			t.Errorf("%s: create %d %s", name, res.status, res.body)
		}
		if after := e.count(`select count(*) from products`); after != before2 {
			t.Errorf("%s: a refused create left a product", name)
		}
	}
	if got := e.snapshot(id); got != before {
		t.Errorf("a refused update changed the product:\n%s\nwas\n%s", got, before)
	}
}

func TestAStaleVersionWithAnImageChangeIs409AndChangesNothing(t *testing.T) {
	e := newEnv(t)
	first, second := e.uploadImage(), e.uploadImage()
	id := e.createProduct(map[string]any{"image_upload_id": first})["id"].(string)
	if res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "name": "First"}); res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	before := e.snapshot(id)
	for _, value := range []any{second, nil} {
		res := e.do(http.MethodPatch, base+"/"+id, map[string]any{"version": 1, "image_upload_id": value})
		if res.status != 409 {
			t.Errorf("stale update with image %v: %d %s", value, res.status, res.body)
		}
	}
	if got := e.snapshot(id); got != before {
		t.Errorf("a stale update changed the product:\n%s\nwas\n%s", got, before)
	}
}
