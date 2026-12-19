package contract

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const productsBase = "/api/v1/products"

// The seeded products: an active one with stock history, a draft whose
// variants a purchase order refers to, and an archived one.
const (
	prodTshirt  = "01940600-0000-7000-8000-000000000001"
	prodCap     = "01940600-0000-7000-8000-000000000005"
	prodBelt    = "01940600-0000-7000-8000-000000000006"
	noProduct   = "01940600-0000-7000-8000-0000000000ff"
	varTshirtS  = "01940700-0000-7000-8000-000000000001"
	varTshirtM  = "01940700-0000-7000-8000-000000000002"
	varTshirtL  = "01940700-0000-7000-8000-000000000003"
	varBeltBrn  = "01940700-0000-7000-8000-00000000000b"
	varBeltBlk  = "01940700-0000-7000-8000-00000000000c"
	contractCat = catBags
)

// notExercisedProducts lists documented products responses no test here can
// trigger, each with the reason. There are none.
var notExercisedProducts = map[string]string{}

func TestProductsResponsesMatchDocument(t *testing.T) {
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
	item := productsBase + "/" + prodBelt

	// list
	x.do(call{method: "GET", path: productsBase, want: 401})
	filters := `[{"field":"status","operator":"in","value":["active","draft"]},` +
		`{"operator":"or","value":[{"field":"name","operator":"contains","value":"s"},{"field":"sku","operator":"contains","value":"s"}]}]`
	page := x.do(call{method: "GET", path: productsBase + "?page=1&per_page=3&sort=-price,name&filters=" + url.QueryEscape(filters), session: session, want: 200})
	if _, ok := page.json()["total"]; !ok {
		t.Error("a page-mode list has no total")
	}
	many := x.do(call{method: "GET", path: productsBase + "?ids=" + prodTshirt + "," + prodCap, session: session, want: 200})
	if _, ok := many.json()["total"]; ok {
		t.Error("a many-mode list has a total")
	}
	x.do(call{method: "GET", path: productsBase + "?sort=variant_count", session: session, want: 422, invalid: true})
	x.do(call{method: "GET", path: productsBase + "?filters=" + url.QueryEscape(`[{"field":"version","operator":"eq","value":1}]`), session: session, want: 422})

	// get
	x.do(call{method: "GET", path: item, want: 401})
	got := x.do(call{method: "GET", path: item, session: session, want: 200})
	if got.data()["id"] != prodBelt {
		t.Errorf("get returned %v", got.data())
	}
	x.do(call{method: "GET", path: productsBase + "/" + noProduct, session: session, want: 404})
	x.do(call{method: "GET", path: productsBase + "/not-a-uuid", session: session, want: 404, invalid: true})
	x.do(call{method: "PUT", path: item, body: "{}", session: session, header: hdr, want: 405})
	x.do(call{method: "PUT", path: productsBase, body: "{}", session: session, header: hdr, want: 405})

	// An image to attach.
	uploaded := x.do(call{method: "POST", path: uploadsBase, body: pngMultipart(t), contentType: multipartType, session: session, header: hdr, want: 201})
	image, _ := uploaded.data()["id"].(string)

	// create
	newBody := map[string]any{
		"sku": "contract-1", "name": "Contract Product", "category_id": contractCat, "price": 12900, "image_upload_id": image,
		"variants": []map[string]any{{"sku": "contract-1-a", "name": "Contract A"}, {"sku": "contract-1-b", "name": "Contract B", "price_delta": 500}},
	}
	x.do(call{method: "POST", path: productsBase, body: newBody, want: 401})
	x.do(call{method: "POST", path: productsBase, body: newBody, session: session, want: 403})
	x.do(call{method: "POST", path: productsBase, body: newBody, session: session, header: map[string]string{"X-CSRF-Token": csrf, "Origin": evilOrigin}, want: 403})
	created := x.do(call{method: "POST", path: productsBase, body: newBody, session: session, header: hdr, want: 201})
	if created.data()["sku"] != "CONTRACT-1" {
		t.Errorf("created %v", created.data())
	}
	if img, _ := created.data()["image"].(map[string]any); img["id"] != image {
		t.Errorf("created image %v", created.data()["image"])
	}
	x.do(call{method: "POST", path: productsBase, body: map[string]any{"sku": "contract-2", "name": "No Image", "category_id": contractCat, "price": 1,
		"image_upload_id": noProduct, "variants": []map[string]any{{"sku": "contract-2-a", "name": "A"}}}, session: session, header: hdr, want: 422})
	x.do(call{method: "POST", path: productsBase, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: productsBase, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: productsBase, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "POST", path: productsBase, body: map[string]any{"name": ""}, session: session, header: hdr, want: 422, invalid: true})

	// update
	patch := map[string]any{"version": 1, "name": "Renamed Belt"}
	x.do(call{method: "PATCH", path: item, body: patch, want: 401})
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	updated := x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 200})
	if updated.data()["version"] != float64(2) {
		t.Errorf("updated %v", updated.data())
	}
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 409})
	withImage := x.do(call{method: "PATCH", path: item, body: map[string]any{"version": 2, "image_upload_id": image}, session: session, header: hdr, want: 200})
	if img, _ := withImage.data()["image"].(map[string]any); img["id"] != image {
		t.Errorf("updated image %v", withImage.data()["image"])
	}
	removed := x.do(call{method: "PATCH", path: item, body: map[string]any{"version": 3, "image_upload_id": nil}, session: session, header: hdr, want: 200})
	if removed.data()["image"] != nil {
		t.Errorf("removed image %v", removed.data()["image"])
	}
	// A variant that an order or a purchase order refers to cannot be removed.
	x.do(call{method: "PATCH", path: productsBase + "/" + prodTshirt, body: map[string]any{
		"version": 1, "variants": []map[string]any{{"id": varTshirtS, "sku": "TSHIRT-BASIC-S", "name": "Basic T-Shirt S"}},
	}, session: session, header: hdr, want: 409})
	x.do(call{method: "PATCH", path: productsBase + "/" + noProduct, body: patch, session: session, header: hdr, want: 404})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PATCH", path: item, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PATCH", path: item, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"name": "No version"}, session: session, header: hdr, want: 422, invalid: true})

	// delete
	made := created.data()["id"].(string)
	x.do(call{method: "DELETE", path: productsBase + "/" + made, want: 401})
	x.do(call{method: "DELETE", path: productsBase + "/" + made, session: session, want: 403})
	x.do(call{method: "DELETE", path: item, session: session, header: hdr, want: 409}) // archived
	x.do(call{method: "DELETE", path: productsBase + "/" + noProduct, session: session, header: hdr, want: 404})
	x.do(call{method: "DELETE", path: productsBase + "/" + made, session: session, header: hdr, want: 200})

	// bulk
	bulkPath := productsBase + "/bulk"
	bulkItems := func(skus ...string) map[string]any {
		items := make([]map[string]any, len(skus))
		for i, sku := range skus {
			items[i] = map[string]any{"sku": sku, "name": "Bulk " + sku, "category_id": contractCat, "price": 1000,
				"variants": []map[string]any{{"sku": sku + "-a", "name": "A"}}}
		}
		return map[string]any{"items": items}
	}
	oversized := `{"x":"` + strings.Repeat("a", 4<<20) + `"}`
	x.do(call{method: "POST", path: bulkPath, body: bulkItems("bulk-1"), want: 401})
	x.do(call{method: "POST", path: bulkPath, body: bulkItems("bulk-1"), session: session, want: 403})
	x.do(call{method: "POST", path: bulkPath, body: bulkItems("bulk-1"), session: session, header: map[string]string{"X-CSRF-Token": csrf, "Origin": evilOrigin}, want: 403})
	madeMany := x.do(call{method: "POST", path: bulkPath, body: bulkItems("bulk-1", "bulk-2"), session: session, header: hdr, want: 201})
	var bulkIDs []string
	rows, _ := madeMany.json()["data"].([]any)
	for _, row := range rows {
		id, _ := row.(map[string]any)["id"].(string)
		bulkIDs = append(bulkIDs, id)
	}
	if len(bulkIDs) != 2 {
		t.Fatalf("bulk create returned %d products", len(bulkIDs))
	}
	x.do(call{method: "POST", path: bulkPath, body: bulkItems("bulk-1"), session: session, header: hdr, want: 422}) // taken
	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = "many-" + itoa(i)
	}
	x.do(call{method: "POST", path: bulkPath, body: bulkItems(tooMany...), session: session, header: hdr, want: 422, invalid: true})
	x.do(call{method: "POST", path: bulkPath, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: bulkPath, body: oversized, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: bulkPath, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PUT", path: bulkPath, body: "{}", session: session, header: hdr, want: 405})

	archive := map[string]any{"ids": bulkIDs, "variables": map[string]any{"status": "archived"}}
	x.do(call{method: "PATCH", path: bulkPath, body: archive, want: 401})
	x.do(call{method: "PATCH", path: bulkPath, body: archive, session: session, want: 403})
	changed := x.do(call{method: "PATCH", path: bulkPath, body: map[string]any{"ids": bulkIDs, "variables": map[string]any{"price_percent": -10}}, session: session, header: hdr, want: 200})
	if rows, _ := changed.json()["data"].([]any); len(rows) != 2 || rows[0].(map[string]any)["price"] != float64(900) {
		t.Errorf("bulk update returned %v", changed.json())
	}
	x.do(call{method: "PATCH", path: bulkPath, body: map[string]any{"ids": []string{bulkIDs[0], noProduct}, "variables": map[string]any{"price": 5}}, session: session, header: hdr, want: 422})
	x.do(call{method: "PATCH", path: bulkPath, body: map[string]any{"ids": bulkIDs, "variables": map[string]any{"price": 5, "price_percent": 5}}, session: session, header: hdr, want: 422})
	x.do(call{method: "PATCH", path: bulkPath, body: map[string]any{"ids": bulkIDs, "variables": map[string]any{"zzz_unknown_field": 1}}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PATCH", path: bulkPath, body: oversized, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PATCH", path: bulkPath, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})

	drop := map[string]any{"ids": bulkIDs}
	x.do(call{method: "DELETE", path: bulkPath, body: drop, want: 401})
	x.do(call{method: "DELETE", path: bulkPath, body: drop, session: session, want: 403})
	x.do(call{method: "DELETE", path: bulkPath, body: map[string]any{"ids": []string{prodBelt, prodCap, noProduct}}, session: session, header: hdr, want: 422}) // not a draft, history, missing
	x.do(call{method: "DELETE", path: bulkPath, body: map[string]any{"ids": bulkIDs, "zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "DELETE", path: bulkPath, body: oversized, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "DELETE", path: bulkPath, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	gone := x.do(call{method: "DELETE", path: bulkPath, body: drop, session: session, header: hdr, want: 200})
	if rows, _ := gone.json()["data"].([]any); len(rows) != 2 {
		t.Errorf("bulk delete returned %v", gone.json())
	}

	// 408: a body that is still arriving when the route's read deadline passes.
	slowBody := newServerWith(t, pool, mailer.None{Logger: quietLog()}, 200*time.Millisecond)
	for _, c := range []call{
		{method: "POST", path: bulkPath, body: bulkItems("late-1", "late-2")},
		{method: "PATCH", path: bulkPath, body: archive},
		{method: "DELETE", path: bulkPath, body: drop},
	} {
		c.session, c.header, c.want, c.trickle = session, hdr, 408, 700*time.Millisecond
		x.at(slowBody.URL).do(c)
	}

	// 503: every operation, while a table lock holds each statement past the
	// pool's statement timeout.
	short := slowPool(t, pool)
	busy := newServer(t, short, mailer.None{Logger: quietLog()})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table products in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	bx := x.at(busy.URL)
	other := productsBase + "/" + prodCap
	for _, c := range []call{
		{method: "GET", path: productsBase},
		{method: "GET", path: other},
		{method: "POST", path: productsBase, body: newBody},
		{method: "PATCH", path: other, body: map[string]any{"version": 1, "name": "Slow"}},
		{method: "DELETE", path: other},
		{method: "POST", path: bulkPath, body: bulkItems("slow-1")},
		{method: "PATCH", path: bulkPath, body: archive},
		{method: "DELETE", path: bulkPath, body: drop},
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

	forbidWithoutPermissions(t, x, srv, pool, productsBase)
	x.requireExercised([]string{productsBase}, notExercisedProducts)
}
