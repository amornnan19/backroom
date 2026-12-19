package contract

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const categoriesBase = "/api/v1/categories"

// The seeded categories: Clothing > Tops > T-Shirts and Bottoms; Accessories >
// Bags and Hats. Every one but Clothing has a product.
const (
	catClothing = "01940500-0000-7000-8000-000000000001"
	catTops     = "01940500-0000-7000-8000-000000000002"
	catTshirts  = "01940500-0000-7000-8000-000000000003"
	catBags     = "01940500-0000-7000-8000-000000000006"
	catHats     = "01940500-0000-7000-8000-000000000007"
	noCategory  = "01940500-0000-7000-8000-0000000000ff"
)

// notExercisedCategories lists documented categories responses no test here can
// trigger, each with the reason. There are none.
var notExercisedCategories = map[string]string{}

func TestCategoriesResponsesMatchDocument(t *testing.T) {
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
	item := categoriesBase + "/" + catBags
	move := item + "/move"

	// list
	x.do(call{method: "GET", path: categoriesBase, want: 401})
	page := x.do(call{method: "GET", path: categoriesBase + "?page=1&per_page=3&sort=position&filters=" + url.QueryEscape(`[{"field":"parent.id","operator":"null","value":true}]`), session: session, want: 200})
	if _, ok := page.json()["total"]; !ok {
		t.Error("a page-mode list has no total")
	}
	many := x.do(call{method: "GET", path: categoriesBase + "?ids=" + catBags + "," + catHats, session: session, want: 200})
	if _, ok := many.json()["total"]; ok {
		t.Error("a many-mode list has a total")
	}
	x.do(call{method: "GET", path: categoriesBase + "?sort=version", session: session, want: 422, invalid: true})
	x.do(call{method: "GET", path: categoriesBase + "?filters=" + url.QueryEscape(`[{"field":"version","operator":"eq","value":1}]`), session: session, want: 422})

	// tree
	x.do(call{method: "GET", path: categoriesBase + "/tree", want: 401})
	tree := x.do(call{method: "GET", path: categoriesBase + "/tree", session: session, want: 200})
	roots, _ := tree.json()["data"].([]any)
	if len(roots) != 2 {
		t.Errorf("the seeded tree has %d roots, want 2", len(roots))
	}
	x.do(call{method: "PUT", path: categoriesBase + "/tree", body: "{}", session: session, header: hdr, want: 405})

	// get
	x.do(call{method: "GET", path: item, want: 401})
	got := x.do(call{method: "GET", path: item, session: session, want: 200})
	if got.data()["id"] != catBags {
		t.Errorf("get returned %v", got.data())
	}
	x.do(call{method: "GET", path: categoriesBase + "/" + noCategory, session: session, want: 404})
	x.do(call{method: "GET", path: categoriesBase + "/not-a-uuid", session: session, want: 404, invalid: true})
	x.do(call{method: "PUT", path: item, body: "{}", session: session, header: hdr, want: 405})
	x.do(call{method: "PUT", path: categoriesBase, body: "{}", session: session, header: hdr, want: 405})
	x.do(call{method: "PUT", path: move, body: "{}", session: session, header: hdr, want: 405})

	// create
	newBody := map[string]any{"name": "Contract Category", "parent_id": catClothing}
	x.do(call{method: "POST", path: categoriesBase, body: newBody, want: 401})
	x.do(call{method: "POST", path: categoriesBase, body: newBody, session: session, want: 403})
	x.do(call{method: "POST", path: categoriesBase, body: newBody, session: session, header: map[string]string{"X-CSRF-Token": csrf, "Origin": evilOrigin}, want: 403})
	created := x.do(call{method: "POST", path: categoriesBase, body: newBody, session: session, header: hdr, want: 201})
	if created.data()["position"] != float64(2) || created.data()["parent_id"] != catClothing {
		t.Errorf("created %v", created.data())
	}
	x.do(call{method: "POST", path: categoriesBase, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: categoriesBase, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: categoriesBase, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "POST", path: categoriesBase, body: map[string]any{"name": ""}, session: session, header: hdr, want: 422})
	x.do(call{method: "POST", path: categoriesBase, body: map[string]any{"name": "x", "parent_id": noCategory}, session: session, header: hdr, want: 422})

	// rename
	patch := map[string]any{"version": 1, "name": "Renamed"}
	x.do(call{method: "PATCH", path: item, body: patch, want: 401})
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	renamed := x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 200})
	if renamed.data()["version"] != float64(2) {
		t.Errorf("renamed %v", renamed.data())
	}
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 409})
	x.do(call{method: "PATCH", path: categoriesBase + "/" + noCategory, body: patch, session: session, header: hdr, want: 404})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"version": 2, "name": "x", "parent_id": nil}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PATCH", path: item, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PATCH", path: item, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"name": "No version"}, session: session, header: hdr, want: 422, invalid: true})

	// move
	moveBody := map[string]any{"parent_id": catClothing, "position": 0, "version": 2}
	x.do(call{method: "POST", path: move, body: moveBody, want: 401})
	x.do(call{method: "POST", path: move, body: moveBody, session: session, want: 403})
	moved := x.do(call{method: "POST", path: move, body: moveBody, session: session, header: hdr, want: 200})
	if moved.data()["parent_id"] != catClothing || moved.data()["position"] != float64(0) || moved.data()["version"] != float64(3) {
		t.Errorf("moved %v", moved.data())
	}
	x.do(call{method: "POST", path: move, body: moveBody, session: session, header: hdr, want: 409})
	x.do(call{method: "POST", path: categoriesBase + "/" + noCategory + "/move", body: moveBody, session: session, header: hdr, want: 404})
	x.do(call{method: "POST", path: categoriesBase + "/" + catClothing + "/move", body: map[string]any{"parent_id": catTshirts, "position": 0, "version": 1}, session: session, header: hdr, want: 422})
	x.do(call{method: "POST", path: move, body: map[string]any{"parent_id": nil, "position": 0, "version": 3, "name": "x"}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: move, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: move, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "POST", path: move, body: map[string]any{"parent_id": nil, "position": 0}, session: session, header: hdr, want: 422, invalid: true})

	// delete
	leaf := created.data()["id"].(string)
	x.do(call{method: "DELETE", path: categoriesBase + "/" + leaf, want: 401})
	x.do(call{method: "DELETE", path: categoriesBase + "/" + leaf, session: session, want: 403})
	x.do(call{method: "DELETE", path: categoriesBase + "/" + catClothing, session: session, header: hdr, want: 409})
	x.do(call{method: "DELETE", path: categoriesBase + "/" + catTshirts, session: session, header: hdr, want: 409})
	x.do(call{method: "DELETE", path: categoriesBase + "/" + noCategory, session: session, header: hdr, want: 404})
	x.do(call{method: "DELETE", path: categoriesBase + "/" + leaf, session: session, header: hdr, want: 200})

	// 503: every operation, while a table lock holds each statement past the
	// pool's statement timeout.
	short := slowPool(t, pool)
	busy := newServer(t, short, mailer.None{Logger: quietLog()})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table categories in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	bx := x.at(busy.URL)
	other := categoriesBase + "/" + catHats
	for _, c := range []call{
		{method: "GET", path: categoriesBase},
		{method: "GET", path: categoriesBase + "/tree"},
		{method: "GET", path: other},
		{method: "POST", path: categoriesBase, body: map[string]any{"name": "Slow"}},
		{method: "PATCH", path: other, body: map[string]any{"version": 1, "name": "Slow"}},
		{method: "POST", path: other + "/move", body: map[string]any{"parent_id": nil, "position": 0, "version": 1}},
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

	forbidWithoutPermissions(t, x, srv, pool, categoriesBase)
	x.requireExercised([]string{categoriesBase}, notExercisedCategories)
}
