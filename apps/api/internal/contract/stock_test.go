package contract

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	stockBase  = "/api/v1/stock-levels"
	bkkBranch  = "01940100-0000-7000-8000-000000000001"
	cnxBranch  = "01940100-0000-7000-8000-000000000002"
	noBranch   = "01940100-0000-7000-8000-0000000000ff"
	noStockLvl = "01940800-0000-7000-8000-0000000000ee"
)

// notExercisedStock lists documented stock level responses no test here can
// trigger, each with the reason. There are none.
var notExercisedStock = map[string]string{}

// signIn logs in with the development password and returns the session cookie
// and the CSRF token.
func signIn(t *testing.T, x *exerciser, email string) (session, csrf string) {
	t.Helper()
	login := x.do(call{method: "POST", path: authBase + "/login", body: map[string]any{"email": email, "password": seed.DevPassword}, want: 200})
	for _, c := range login.cookies {
		if c.Name == "backroom_session" {
			session = c.Value
		}
	}
	me := x.do(call{method: "GET", path: authBase + "/me", session: session, want: 200})
	csrf, _ = me.data()["csrf_token"].(string)
	if session == "" || csrf == "" {
		t.Fatalf("sign-in as %s gave no session or csrf token", email)
	}
	return session, csrf
}

func TestStockLevelsResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)
	owner, _ := signIn(t, x, "owner@backroom.test")
	cashier, _ := signIn(t, x, "cashier.bkk@backroom.test") // BKK only

	var bkkLevel, cnxLevel string
	for branch, dst := range map[string]*string{bkkBranch: &bkkLevel, cnxBranch: &cnxLevel} {
		if err := pool.QueryRow(context.Background(), `select id::text from stock_levels where branch_id = $1 order by id limit 1`, branch).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	inBKK := map[string]string{"X-Branch-Id": bkkBranch}
	item := stockBase + "/" + bkkLevel

	// list
	x.do(call{method: "GET", path: stockBase, header: inBKK, want: 401})
	page := x.do(call{method: "GET", path: stockBase + "?page=1&per_page=3&sort=-on_hand&filters=" + url.QueryEscape(`[{"field":"on_hand","operator":"gte","value":0}]`), session: owner, header: inBKK, want: 200})
	if _, ok := page.json()["total"]; !ok {
		t.Error("a page-mode list has no total")
	}
	cursor := x.do(call{method: "GET", path: stockBase + "?cursor=&per_page=2", session: owner, header: inBKK, want: 200})
	if _, ok := cursor.json()["next_cursor"]; !ok {
		t.Error("a cursor-mode list has no next_cursor")
	}
	many := x.do(call{method: "GET", path: stockBase + "?ids=" + bkkLevel + "," + cnxLevel, session: owner, header: inBKK, want: 200})
	if _, ok := many.json()["total"]; ok {
		t.Error("a many-mode list has a total")
	}
	x.do(call{method: "GET", path: stockBase, session: owner, want: 400, invalid: true})
	x.do(call{method: "GET", path: stockBase, session: owner, header: map[string]string{"X-Branch-Id": "not-a-uuid"}, want: 400, invalid: true})
	x.do(call{method: "GET", path: stockBase, session: cashier, header: map[string]string{"X-Branch-Id": cnxBranch}, want: 403})
	x.do(call{method: "GET", path: stockBase, session: owner, header: map[string]string{"X-Branch-Id": noBranch}, want: 403})
	x.do(call{method: "GET", path: stockBase + "?sort=version", session: owner, header: inBKK, want: 422, invalid: true})

	// get
	x.do(call{method: "GET", path: item, header: inBKK, want: 401})
	got := x.do(call{method: "GET", path: item, session: owner, header: inBKK, want: 200})
	if got.data()["id"] != bkkLevel {
		t.Errorf("get returned %v", got.data())
	}
	x.do(call{method: "GET", path: item, session: owner, want: 400, invalid: true})
	x.do(call{method: "GET", path: item, session: cashier, header: map[string]string{"X-Branch-Id": cnxBranch}, want: 403})
	x.do(call{method: "GET", path: stockBase + "/" + noStockLvl, session: owner, header: inBKK, want: 404})
	x.do(call{method: "GET", path: stockBase + "/" + cnxLevel, session: owner, header: inBKK, want: 404}) // another branch's record
	x.do(call{method: "GET", path: stockBase + "/not-a-uuid", session: owner, header: inBKK, want: 404, invalid: true})
	x.do(call{method: "PUT", path: item, body: "{}", session: owner, header: map[string]string{"X-Branch-Id": bkkBranch, "X-CSRF-Token": "x"}, want: 405})
	x.do(call{method: "PUT", path: stockBase, body: "{}", session: owner, header: map[string]string{"X-Branch-Id": bkkBranch, "X-CSRF-Token": "x"}, want: 405})

	// 503: both operations, while a table lock holds the statement past the
	// pool's statement timeout. The branch check reads other tables and passes.
	short := slowPool(t, pool)
	busy := newServer(t, short, mailer.None{Logger: quietLog()})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table stock_levels in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	bx := x.at(busy.URL)
	for _, c := range []call{{method: "GET", path: stockBase}, {method: "GET", path: item}} {
		c.session, c.header, c.want = owner, inBKK, 503
		if res := bx.do(c); res.header.Get("Retry-After") == "" {
			t.Errorf("%s %s: 503 without Retry-After", c.method, c.path)
		}
	}

	x.requireExercised([]string{stockBase}, notExercisedStock)
}

// The route table decides which routes are tenant-scoped; the document must
// say the same, and every one of them must refuse a request without a branch
// and a request for a branch the caller cannot use, with no per-route code.
func TestTenantRoutesAgreeWithDocumentAndRefuseWithoutABranch(t *testing.T) {
	doc := loadDoc(t)

	// getPermissions takes the same header but predates tenancy: it reads the
	// header itself and answers a missing one with 422 on X-Branch-Id.
	notTenantRoutes := map[string]string{
		"GET /api/v1/auth/permissions": "answers the branch check itself, with a 422 on the header",
	}
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})

	tenantRoutes := map[string]bool{}
	for _, r := range srv.routes {
		if r.Tenant {
			tenantRoutes[r.Method+" "+r.Path] = true
		}
	}
	if len(tenantRoutes) == 0 {
		t.Fatal("no route is tenant-scoped")
	}
	declares := map[string]bool{}
	for _, o := range operations(doc) {
		for _, p := range o.Op.Parameters {
			if p.Ref == "#/components/parameters/BranchId" {
				declares[o.key()] = true
			}
		}
		for _, p := range doc.Paths.Value(o.Path).Parameters {
			if p.Ref == "#/components/parameters/BranchId" {
				declares[o.key()] = true
			}
		}
	}
	for k := range declares {
		if reason, ok := notTenantRoutes[k]; ok {
			if reason == "" {
				t.Errorf("%s is exempt without a reason", k)
			}
			continue
		}
		if !tenantRoutes[k] {
			t.Errorf("%s declares X-Branch-Id but is not registered as tenant-scoped", k)
		}
	}
	for k := range tenantRoutes {
		if !declares[k] {
			t.Errorf("%s is tenant-scoped but does not declare the BranchId parameter", k)
		}
	}
	for k := range notTenantRoutes {
		if tenantRoutes[k] {
			t.Errorf("%s is on the exemption list but is tenant-scoped", k)
		}
	}

	x := newExerciser(t, doc, srv.URL)
	cashier, csrf := signIn(t, x, "cashier.bkk@backroom.test") // assigned to BKK only
	for _, r := range srv.routes {
		if !r.Tenant {
			continue
		}
		path := strings.ReplaceAll(r.Path, "{id}", uuid.NewString())
		hdr := map[string]string{}
		if unsafeMethod(r.Method) {
			hdr["X-CSRF-Token"] = csrf
		}
		// A body-less call is enough: the branch is checked before the body.
		missing := call{method: r.Method, path: path, session: cashier, header: hdr, want: http.StatusBadRequest, invalid: true}
		x.do(missing)
		other := map[string]string{"X-Branch-Id": cnxBranch}
		for k, v := range hdr {
			other[k] = v
		}
		x.do(call{method: r.Method, path: path, session: cashier, header: other, want: http.StatusForbidden, invalid: true})
	}
}
