package contract

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const suppliersBase = "/api/v1/suppliers"

// The seeded suppliers: the first is used by purchase orders, the rest are not.
const (
	usedSupplier = "01940800-0000-7000-8000-000000000001"
	freeSupplier = "01940800-0000-7000-8000-000000000003"
	otherFree    = "01940800-0000-7000-8000-000000000004"
	noSupplier   = "01940800-0000-7000-8000-0000000000ff"
)

// notExercisedSuppliers lists documented suppliers responses no test here can
// trigger, each with the reason. There are none.
var notExercisedSuppliers = map[string]string{}

func TestSuppliersResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)

	login := x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": "owner@backroom.test", "password": seed.DevPassword}, want: 200})
	var session string
	for _, c := range login.cookies {
		if c.Name == "backroom_session" {
			session = c.Value
		}
	}
	me := x.do(call{method: "GET", path: authBase + "/me", session: session, want: 200})
	csrf, _ := me.data()["csrf_token"].(string)
	if session == "" || csrf == "" {
		t.Fatal("sign-in gave no session or csrf token")
	}
	hdr := map[string]string{"X-CSRF-Token": csrf}
	item := suppliersBase + "/" + usedSupplier

	// list
	x.do(call{method: "GET", path: suppliersBase, want: 401})
	page := x.do(call{method: "GET", path: suppliersBase + "?page=1&per_page=2&sort=-updated_at&filters=" + url.QueryEscape(`[{"field":"name","operator":"contains","value":"e"}]`), session: session, want: 200})
	if _, ok := page.json()["total"]; !ok {
		t.Error("a page-mode list has no total")
	}
	many := x.do(call{method: "GET", path: suppliersBase + "?ids=" + usedSupplier + "," + freeSupplier, session: session, want: 200})
	if _, ok := many.json()["total"]; ok {
		t.Error("a many-mode list has a total")
	}
	x.do(call{method: "GET", path: suppliersBase + "?sort=phone", session: session, want: 422, invalid: true})
	x.do(call{method: "GET", path: suppliersBase + "?filters=" + url.QueryEscape(`[{"field":"version","operator":"eq","value":1}]`), session: session, want: 422})

	// get
	x.do(call{method: "GET", path: item, want: 401})
	got := x.do(call{method: "GET", path: item, session: session, want: 200})
	if got.data()["id"] != usedSupplier {
		t.Errorf("get returned %v", got.data())
	}
	x.do(call{method: "GET", path: suppliersBase + "/" + noSupplier, session: session, want: 404})
	x.do(call{method: "GET", path: suppliersBase + "/not-a-uuid", session: session, want: 404, invalid: true})
	x.do(call{method: "PUT", path: item, body: "{}", session: session, header: hdr, want: 405})
	x.do(call{method: "PUT", path: suppliersBase, body: "{}", session: session, header: hdr, want: 405})

	// create
	newBody := map[string]any{"name": "Contract Supplier", "phone": "+66 2 000 0000", "email": "Contract@Example.test"}
	x.do(call{method: "POST", path: suppliersBase, body: newBody, want: 401})
	x.do(call{method: "POST", path: suppliersBase, body: newBody, session: session, want: 403})
	x.do(call{method: "POST", path: suppliersBase, body: newBody, session: session, header: map[string]string{"X-CSRF-Token": csrf, "Origin": evilOrigin}, want: 403})
	created := x.do(call{method: "POST", path: suppliersBase, body: newBody, session: session, header: hdr, want: 201})
	if created.data()["email"] != "contract@example.test" {
		t.Errorf("created %v", created.data())
	}
	x.do(call{method: "POST", path: suppliersBase, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: suppliersBase, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: suppliersBase, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "POST", path: suppliersBase, body: map[string]any{"name": ""}, session: session, header: hdr, want: 422})

	// update
	patch := map[string]any{"version": 1, "name": "Renamed"}
	x.do(call{method: "PATCH", path: item, body: patch, want: 401})
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	updated := x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 200})
	if updated.data()["version"] != float64(2) {
		t.Errorf("updated %v", updated.data())
	}
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 409})
	x.do(call{method: "PATCH", path: suppliersBase + "/" + noSupplier, body: patch, session: session, header: hdr, want: 404})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PATCH", path: item, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PATCH", path: item, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"name": "No version"}, session: session, header: hdr, want: 422, invalid: true})

	// delete
	x.do(call{method: "DELETE", path: suppliersBase + "/" + freeSupplier, want: 401})
	x.do(call{method: "DELETE", path: suppliersBase + "/" + freeSupplier, session: session, want: 403})
	x.do(call{method: "DELETE", path: item, session: session, header: hdr, want: 409})
	x.do(call{method: "DELETE", path: suppliersBase + "/" + noSupplier, session: session, header: hdr, want: 404})
	x.do(call{method: "DELETE", path: suppliersBase + "/" + freeSupplier, session: session, header: hdr, want: 200})

	// 503: every operation, while a table lock holds each statement past the
	// pool's statement timeout.
	short := slowPool(t, pool)
	busy := newServer(t, short, mailer.None{Logger: quietLog()})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table suppliers in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	bx := x.at(busy.URL)
	other := suppliersBase + "/" + otherFree
	for _, c := range []call{
		{method: "GET", path: suppliersBase},
		{method: "GET", path: other},
		{method: "POST", path: suppliersBase, body: newBody},
		{method: "PATCH", path: other, body: map[string]any{"version": 1, "name": "Slow"}},
		{method: "DELETE", path: other},
	} {
		c.session, c.want = session, 503
		if c.method != "GET" {
			c.header = hdr
		}
		res := bx.do(c)
		if res.header.Get("Retry-After") == "" {
			t.Errorf("%s %s: 503 without Retry-After", c.method, c.path)
		}
	}

	forbidWithoutPermissions(t, x, srv, pool, suppliersBase)
	x.requireExercised([]string{suppliersBase}, notExercisedSuppliers)
}

// slowPool opens a pool on the same database with a 300 ms statement timeout and a 4 s lock timeout.
func slowPool(t *testing.T, pool *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config().Copy()
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "300"
	// A regression that loses the statement timeout must fail in seconds
	// (55P03, a 500), not hang on the table lock until the test binary times out.
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "4000"
	short, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(short.Close)
	return short
}
