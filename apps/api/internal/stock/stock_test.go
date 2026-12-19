package stock_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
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
	"github.com/amornnan19/backroom/apps/api/internal/stock"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	bkk = "01940100-0000-7000-8000-000000000001"
	cnx = "01940100-0000-7000-8000-000000000002"
)

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool // the test's own statements, untraced
	srv   *httptest.Server
	token string
	sql   *recorder // every statement the server sent
}

// applyPath is a route that exists only in these tests: it calls Apply with
// the Scope of a real request, so the ledger writer can be driven directly.
const applyPath = "/api/v1/stock-test/apply"

// serverStatementTimeout makes a lock wait that never ends fail the test.
const serverStatementTimeout = "5000"

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Every test ends by checking rule 1 of the spec on whatever it left.
	t.Cleanup(func() { assertLedger(t, pool) })
	rec := &recorder{}
	cfg := pool.Config().Copy()
	cfg.ConnConfig.Tracer = rec
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = serverStatementTimeout
	traced, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	authn := auth.New(traced, log, mailer.None{Logger: log}, auth.Options{PublicURL: "http://localhost:5173"})
	t.Cleanup(func() { _ = authn.Close(context.Background()) })
	srv, _ := httpserver.Build(config.Config{}, log, traced, func(r *httpx.Router) {
		authn.Register(r)
		r = r.WithGuard(access.New(traced, log, authn, tenant.New(traced, log)))
		products.New(traced, log).Register(r)
		stock.New(traced, log).Register(r)
		r.HandleTenant(http.MethodPost, applyPath, httpx.Require("stock:adjust"), httpx.Handle(log, applyHandler(traced)))
	})
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	e := &env{t: t, pool: pool, srv: ts, sql: rec}

	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/auth/login", strings.NewReader(`{"email":"owner@backroom.test","password":"`+seed.DevPassword+`"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == auth.CookieName {
			e.token = c.Value
		}
	}
	if res.StatusCode != 200 || e.token == "" {
		t.Fatalf("sign in: %d", res.StatusCode)
	}
	return e
}

type level struct {
	ID      string `json:"id"`
	Variant struct {
		ID, SKU, Name string
	} `json:"variant"`
	Product struct {
		ID, SKU, Name string
	} `json:"product"`
	OnHand    int `json:"on_hand"`
	Reserved  int `json:"reserved"`
	Available int `json:"available"`
	Version   int `json:"version"`
}

type page struct {
	Data       []level `json:"data"`
	Total      *int    `json:"total"`
	NextCursor *string `json:"next_cursor"`
}

// get sends a GET as the owner with the given X-Branch-Id (none when empty).
func (e *env) get(path, branch string) (int, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: e.token})
	if branch != "" {
		req.Header.Set("X-Branch-Id", branch)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (e *env) list(path, branch string) page {
	e.t.Helper()
	status, body := e.get(path, branch)
	if status != 200 {
		e.t.Fatalf("GET %s: %d %s", path, status, body)
	}
	var p page
	if err := json.Unmarshal(body, &p); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// ids returns the ids of the stock levels of a branch, straight from the table.
func (e *env) ids(branch string) []string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `select id::text from stock_levels where branch_id = $1 order by id`, branch)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// applyHandler calls stock.Apply for the entries in the body, in the order
// given, with the request's Scope. An *Insufficient is a 409 and a *TooLarge
// a 422.
func applyHandler(pool *pgxpool.Pool) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		sc, _ := tenant.FromContext(r.Context())
		var body struct {
			Entries []struct {
				VariantID uuid.UUID `json:"variant_id"`
				Delta     int32     `json:"delta"`
			} `json:"entries"`
		}
		if err := httpx.DecodeJSON(w, r, &body); err != nil {
			return err
		}
		entries := make([]stock.Entry, len(body.Entries))
		for i, e := range body.Entries {
			entries[i] = stock.Entry{VariantID: e.VariantID, Delta: e.Delta, Reason: "adjustment", Note: "test"}
		}
		var levels []stock.Level
		err := pgx.BeginFunc(r.Context(), pool, func(tx pgx.Tx) error {
			var err error
			levels, err = stock.Apply(r.Context(), tx, sc, entries)
			return err
		})
		var short *stock.Insufficient
		if errors.As(err, &short) {
			return httpx.Conflict("insufficient")
		}
		var large *stock.TooLarge
		if errors.As(err, &large) {
			return httpx.Validation(map[string][]string{"entries": {"too large"}})
		}
		if err != nil {
			return err
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": levels})
		return nil
	}
}

func idsOf(p page) []string {
	out := make([]string, len(p.Data))
	for i, l := range p.Data {
		out[i] = l.ID
	}
	slices.Sort(out)
	return out
}

// everything is a filter that matches every row of every branch, written as an
// or group: a branch predicate placed inside it would be widened by it.
var everything = url.QueryEscape(`[{"operator":"or","value":[{"field":"on_hand","operator":"gte","value":0},{"field":"reserved","operator":"gte","value":0}]}]`)

func TestListIsLimitedToTheActiveBranch(t *testing.T) {
	e := newEnv(t)
	a, b := e.ids(bkk), e.ids(cnx)
	if len(a) == 0 || len(b) == 0 || len(a) == len(b) {
		t.Fatalf("the seed should give the branches different, non-empty stock: %d and %d levels", len(a), len(b))
	}
	for branch, want := range map[string][]string{bkk: a, cnx: b} {
		p := e.list("/api/v1/stock-levels?per_page=100", branch)
		if p.Total == nil || *p.Total != len(want) || !slices.Equal(idsOf(p), want) {
			t.Errorf("branch %s: total %v, ids %v, want %d levels %v", branch, p.Total, idsOf(p), len(want), want)
		}
	}
}

func TestAFilterGroupCannotReachAnotherBranch(t *testing.T) {
	e := newEnv(t)
	a := e.ids(bkk)
	p := e.list("/api/v1/stock-levels?per_page=100&filters="+everything, bkk)
	if p.Total == nil || *p.Total != len(a) || !slices.Equal(idsOf(p), a) {
		t.Errorf("or group: total %v, ids %v, want %v", p.Total, idsOf(p), a)
	}
}

func TestIdsOfAnotherBranchReturnNothing(t *testing.T) {
	e := newEnv(t)
	b := e.ids(cnx)
	status, body := e.get("/api/v1/stock-levels?ids="+b[0]+","+b[1], bkk)
	var p page
	_ = json.Unmarshal(body, &p)
	if status != 200 || len(p.Data) != 0 {
		t.Errorf("ids of branch B under A: %d %s", status, body)
	}
	if p := e.list("/api/v1/stock-levels?ids="+b[0], cnx); len(p.Data) != 1 {
		t.Errorf("the same id under its own branch: %d rows", len(p.Data))
	}
}

func TestOneLevelOfAnotherBranchIsA404(t *testing.T) {
	e := newEnv(t)
	b := e.ids(cnx)[0]
	if status, body := e.get("/api/v1/stock-levels/"+b, bkk); status != 404 {
		t.Errorf("a level of branch B under A: %d %s, want 404", status, body)
	}
	status, body := e.get("/api/v1/stock-levels/"+b, cnx)
	if status != 200 {
		t.Fatalf("under B: %d %s", status, body)
	}
	if status, _ := e.get("/api/v1/stock-levels/not-a-uuid", cnx); status != 404 {
		t.Errorf("malformed id: %d, want 404", status)
	}
}

func TestRowShapeAndAvailable(t *testing.T) {
	e := newEnv(t)
	id := e.ids(bkk)[0]
	if _, err := e.pool.Exec(context.Background(), `update stock_levels set reserved = 2 where id = $1 and on_hand >= 2`, id); err != nil {
		t.Fatal(err)
	}
	var want struct{ on, res int }
	_ = e.pool.QueryRow(context.Background(), `select on_hand, reserved from stock_levels where id = $1`, id).Scan(&want.on, &want.res)
	status, body := e.get("/api/v1/stock-levels/"+id, bkk)
	var one struct{ Data level }
	if err := json.Unmarshal(body, &one); err != nil || status != 200 {
		t.Fatalf("%d %s %v", status, body, err)
	}
	l := one.Data
	if l.OnHand != want.on || l.Reserved != want.res || l.Available != want.on-want.res {
		t.Errorf("on_hand %d reserved %d available %d, want %d %d %d", l.OnHand, l.Reserved, l.Available, want.on, want.res, want.on-want.res)
	}
	if l.Variant.ID == "" || l.Variant.SKU == "" || l.Variant.Name == "" || l.Product.ID == "" || l.Product.SKU == "" || l.Product.Name == "" || l.Version < 1 {
		t.Errorf("incomplete row: %+v", l)
	}
	// The list gives the same row.
	p := e.list("/api/v1/stock-levels?ids="+id, bkk)
	if len(p.Data) != 1 || p.Data[0] != l {
		t.Errorf("list row %+v differs from %+v", p.Data, l)
	}
}

func TestDefaultSortIsVariantSKU(t *testing.T) {
	e := newEnv(t)
	p := e.list("/api/v1/stock-levels?per_page=100", bkk)
	skus := make([]string, len(p.Data))
	for i, l := range p.Data {
		skus[i] = l.Variant.SKU
	}
	if !slices.IsSorted(skus) || len(skus) < 2 {
		t.Errorf("skus %v are not in order", skus)
	}
}

func TestFilterByVariantIDStaysInTheActiveBranch(t *testing.T) {
	e := newEnv(t)
	all := e.list("/api/v1/stock-levels?per_page=100", bkk)
	if len(all.Data) == 0 {
		t.Fatal("the seed should give the branch some stock")
	}
	want := all.Data[0]
	filter := func(id string) string {
		return "/api/v1/stock-levels?per_page=1&filters=" + url.QueryEscape(`[{"field":"variant.id","operator":"eq","value":"`+id+`"}]`)
	}
	p := e.list(filter(want.Variant.ID), bkk)
	if len(p.Data) != 1 || p.Data[0].ID != want.ID || p.Data[0].Variant.SKU != want.Variant.SKU {
		t.Errorf("filter by variant.id: %+v, want level %s", p.Data, want.ID)
	}
	// The seed gives both branches a level of every variant: each branch
	// still answers only with its own level of it.
	in := e.list(filter(want.Variant.ID), cnx)
	if len(in.Data) != 1 || in.Data[0].ID == want.ID || in.Data[0].Variant.ID != want.Variant.ID {
		t.Errorf("the same variant under the other branch: %+v, want that branch's own level, not %s", in.Data, want.ID)
	}
	for _, f := range []string{
		`[{"field":"variant.id","operator":"in","value":["` + want.Variant.ID + `"]}]`,
		`[{"field":"variant.id","operator":"contains","value":"` + want.Variant.ID + `"}]`,
	} {
		if status, body := e.get("/api/v1/stock-levels?filters="+url.QueryEscape(f), bkk); status != 422 {
			t.Errorf("%s: %d %s, want 422", f, status, body)
		}
	}
	if status, body := e.get("/api/v1/stock-levels?sort=variant.id", bkk); status != 422 {
		t.Errorf("sort=variant.id: %d %s, want 422", status, body)
	}
}

func TestCursorModeStaysInTheBranch(t *testing.T) {
	e := newEnv(t)
	a := e.ids(bkk)
	var got []string
	next, pages := "", 0
	for {
		pages++
		p := e.list("/api/v1/stock-levels?per_page=2&cursor="+next, bkk)
		if p.Total != nil {
			t.Fatal("a cursor page has a total")
		}
		got = append(got, idsOf(p)...)
		if p.NextCursor == nil {
			break
		}
		next = *p.NextCursor
		if pages > 50 {
			t.Fatal("the cursor never ends")
		}
	}
	slices.Sort(got)
	if pages < 2 || !slices.Equal(got, a) {
		t.Errorf("%d pages gave %v, want every level of the branch, %v", pages, got, a)
	}
}

func TestInvalidListParametersAre422(t *testing.T) {
	e := newEnv(t)
	for _, q := range []string{"sort=version", "sort=-nothing", "per_page=0", "filters=" + url.QueryEscape(`[{"field":"branch_id","operator":"eq","value":"`+cnx+`"}]`)} {
		if status, body := e.get("/api/v1/stock-levels?"+q, bkk); status != 422 {
			t.Errorf("%s: %d %s, want 422", q, status, body)
		}
	}
}

func TestGlobalRoutesIgnoreTheBranchHeader(t *testing.T) {
	e := newEnv(t)
	for _, branch := range []string{"garbage", "01940100-0000-7000-8000-0000000000ff", cnx} {
		if status, body := e.get("/api/v1/products", branch); status != 200 {
			t.Errorf("products with X-Branch-Id %q: %d %s", branch, status, body)
		}
	}
	if status, _ := e.get("/api/v1/products", ""); status != 200 {
		t.Errorf("products without the header: %d", status)
	}
}
