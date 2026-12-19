package products_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
)

const bulk = base + "/bulk"

// bulkItem is a valid create body for the bulk route, with one variant.
func bulkItem(sku string) map[string]any {
	return newBody(map[string]any{
		"sku": sku, "name": "Item " + sku,
		"variants": []map[string]any{{"sku": sku + "-A", "name": "A"}},
	})
}

// insertProduct stores a product with one variant and returns its id.
func (e *env) insertProduct(sku, status string, price int64) string {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(context.Background(),
		`insert into products (id, sku, name, category_id, status, price) values (uuidv7(), $1, $2, $3, $4, $5) returning id::text`,
		sku, "Stored "+sku, catBags, status, price).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	e.exec(`insert into product_variants (id, product_id, sku, name, price_delta) values (uuidv7(), $1, $2, 'v', 0)`, id, sku+"-A")
	return id
}

func (e *env) snapshots(ids ...string) string {
	e.t.Helper()
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = e.snapshot(id)
	}
	return strings.Join(parts, "\n--\n")
}

func (e *env) productCount() int { return e.count(`select count(*) from products`) }

func ids(rows []any) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i], _ = r.(map[string]any)["id"].(string)
	}
	return out
}

// firstError is the first message on a field, or nil when there is none.
func firstError(r resp, field string) any {
	if list := r.fieldErrors(field); len(list) > 0 {
		return list[0]
	}
	return nil
}

func wantFields(t *testing.T, res resp, status int, keys ...string) {
	t.Helper()
	if res.status != status || !equal(res.errorKeys(), keys) {
		t.Fatalf("%d %s, want %d on %v", res.status, res.body, status, keys)
	}
}

// statements counts the statements the server runs for one request.
func statements(e *env, method, path string, body any) (int64, resp) {
	e.t.Helper()
	cfg := e.pool.Config().Copy()
	counter := &queryCounter{}
	cfg.ConnConfig.Tracer = counter
	counted, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(counted.Close)
	srv := e.serve(counted)
	headers := map[string]string{"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf}
	e.send(srv, http.MethodGet, base+"?per_page=1", nil, headers) // warm the pool
	before := counter.n.Load()
	res := e.send(srv, method, path, body, headers)
	return counter.n.Load() - before, res
}

func TestBulkCreate(t *testing.T) {
	e := newEnv(t)
	items := []map[string]any{bulkItem("BULK-1"), bulkItem("BULK-2"), bulkItem("BULK-3")}
	items[1]["status"] = "active"
	res := e.do(http.MethodPost, bulk, map[string]any{"items": items})
	if res.status != 201 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	if got := skus(res.rows()); !equal(got, []string{"BULK-1", "BULK-2", "BULK-3"}) {
		t.Errorf("skus = %v, want the order of the request", got)
	}
	if n := e.productCount(); n != 9 {
		t.Errorf("products = %d, want 9", n)
	}
	for i, row := range res.rows() {
		m := row.(map[string]any)
		vs, _ := m["variants"].([]any)
		if len(vs) != 1 || m["variant_count"] != float64(1) || m["version"] != float64(1) {
			t.Errorf("item %d: %v", i, m)
		}
	}
	if status := res.rows()[1].(map[string]any)["status"]; status != "active" {
		t.Errorf("status = %v, want active", status)
	}
	if n := e.count(`select count(*) from product_variants where sku like 'BULK-%-A'`); n != 3 {
		t.Errorf("variants = %d, want 3", n)
	}
}

func TestBulkCreateWithOneInvalidItemCreatesNothing(t *testing.T) {
	e := newEnv(t)
	bad := bulkItem("BULK-2")
	bad["name"] = ""
	res := e.do(http.MethodPost, bulk, map[string]any{"items": []map[string]any{bulkItem("BULK-1"), bad, bulkItem("BULK-3")}})
	wantFields(t, res, 422, "items.1.name")
	if n := e.count(`select count(*) from products where sku like 'BULK-%'`); n != 0 {
		t.Errorf("%d products of a refused batch exist", n)
	}
}

func TestBulkCreateReportsEveryOffendingItem(t *testing.T) {
	e := newEnv(t)
	noPrice := bulkItem("BULK-1")
	delete(noPrice, "price")
	badVariant := bulkItem("BULK-2")
	badVariant["variants"] = []map[string]any{{"sku": "BULK-2-A", "name": "A"}, {"sku": "bad sku!", "name": "B"}}
	badStatus := bulkItem("BULK-3")
	badStatus["status"] = "gone"
	res := e.do(http.MethodPost, bulk, map[string]any{"items": []map[string]any{noPrice, badVariant, bulkItem("BULK-4"), badStatus}})
	wantFields(t, res, 422, "items.0.price", "items.1.variants.1.sku", "items.3.status")
	if n := e.count(`select count(*) from products where sku like 'BULK-%'`); n != 0 {
		t.Errorf("%d products of a refused batch exist", n)
	}
}

func TestBulkCreateRefusesASKUUsedTwiceInTheBatch(t *testing.T) {
	e := newEnv(t)
	dupProduct := bulkItem("BULK-1")
	dupProduct["variants"] = []map[string]any{{"sku": "OTHER-1", "name": "A"}}
	dupVariant := bulkItem("BULK-3")
	dupVariant["variants"] = []map[string]any{{"sku": "BULK-2-A", "name": "A"}, {"sku": "BULK-3-A", "name": "B"}}
	res := e.do(http.MethodPost, bulk, map[string]any{"items": []map[string]any{
		bulkItem("BULK-1"), bulkItem("BULK-2"), dupProduct, dupVariant,
	}})
	// The product SKU repeats on item 2 and the variant SKU on item 3.
	wantFields(t, res, 422, "items.2.sku", "items.3.variants.0.sku")
	if got := res.fieldErrors("items.2.sku"); len(got) != 1 || got[0] != "already exists" {
		t.Errorf("items.2.sku: %v", got)
	}
	// A product SKU and a variant SKU are separate namespaces.
	ok := e.do(http.MethodPost, bulk, map[string]any{"items": []map[string]any{
		newBody(map[string]any{"sku": "SAME-1", "variants": []map[string]any{{"sku": "SAME-1", "name": "A"}}}),
	}})
	if ok.status != 201 {
		t.Errorf("same SKU as product and variant: %d %s", ok.status, ok.body)
	}
}

func TestBulkCreateMapsStoredSKUsToTheirItems(t *testing.T) {
	e := newEnv(t)
	var productSKU, variantSKU string
	if err := e.pool.QueryRow(context.Background(), `select sku from products where id = $1`, pCap).Scan(&productSKU); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(context.Background(), `select sku from product_variants where product_id = $1 order by sku limit 1`, pCap).Scan(&variantSKU); err != nil {
		t.Fatal(err)
	}
	takenProduct := bulkItem("BULK-2")
	takenProduct["sku"] = productSKU
	takenVariant := bulkItem("BULK-3")
	takenVariant["variants"] = []map[string]any{{"sku": "BULK-3-X", "name": "A"}, {"sku": variantSKU, "name": "B"}}
	before := e.productCount()
	res := e.do(http.MethodPost, bulk, map[string]any{"items": []map[string]any{bulkItem("BULK-1"), takenProduct, takenVariant}})
	// Both holders are reported in one answer, and nothing is created.
	wantFields(t, res, 422, "items.1.sku", "items.2.variants.1.sku")
	if got := res.fieldErrors("items.1.sku"); len(got) != 1 || got[0] != "already exists" {
		t.Errorf("items.1.sku: %v", got)
	}
	if n := e.productCount(); n != before {
		t.Errorf("products = %d, want %d", n, before)
	}
}

func TestBulkCreateMapsAMissingCategoryAndImageToTheirItems(t *testing.T) {
	e := newEnv(t)
	noCat := bulkItem("BULK-2")
	noCat["category_id"] = noCategory
	noImage := bulkItem("BULK-3")
	noImage["image_upload_id"] = missingID
	res := e.do(http.MethodPost, bulk, map[string]any{"items": []map[string]any{bulkItem("BULK-1"), noCat, noImage}})
	wantFields(t, res, 422, "items.1.category_id", "items.2.image_upload_id")
	if n := e.count(`select count(*) from products where sku like 'BULK-%'`); n != 0 {
		t.Errorf("%d products of a refused batch exist", n)
	}
}

func TestBulkCreateLimits(t *testing.T) {
	e := newEnv(t)
	many := func(n int) map[string]any {
		items := make([]map[string]any, n)
		for i := range items {
			items[i] = map[string]any{"sku": fmt.Sprintf("M-%d", i), "name": "m", "category_id": catBags, "price": 1,
				"variants": []map[string]any{{"sku": fmt.Sprintf("M-%d-A", i), "name": "a"}}}
		}
		return map[string]any{"items": items}
	}
	before := e.productCount()
	if res := e.do(http.MethodPost, bulk, many(500)); res.status != 201 || len(res.rows()) != 500 {
		t.Fatalf("500 items: %d %.200s", res.status, res.body)
	}
	if n := e.productCount(); n != before+500 {
		t.Errorf("products = %d, want %d", n, before+500)
	}

	// Past the limit nothing reaches the database but the session lookup,
	// which an empty list also costs.
	refusedSQL, res := statements(e, http.MethodPost, bulk, many(501))
	if res.status != 422 || firstError(res, "items") != "must have at most 500 items" {
		t.Fatalf("501 items: %d %.200s", res.status, res.body)
	}
	emptySQL, res := statements(e, http.MethodPost, bulk, map[string]any{"items": []any{}})
	if res.status != 422 || firstError(res, "items") != "is required" {
		t.Fatalf("no items: %d %s", res.status, res.body)
	}
	if refusedSQL != emptySQL {
		t.Errorf("501 items ran %d statements, an empty list %d: the limit is checked after SQL", refusedSQL, emptySQL)
	}
	if n := e.productCount(); n != before+500 {
		t.Errorf("a refused batch changed the products: %d", n)
	}
	for name, body := range map[string]any{"missing": map[string]any{}, "null": `{"items":null}`} {
		if res := e.do(http.MethodPost, bulk, body); res.status != 422 || firstError(res, "items") != "is required" {
			t.Errorf("%s items: %d %s", name, res.status, res.body)
		}
	}
}

func TestBulkBodyLimitIs4MiB(t *testing.T) {
	e := newEnv(t)
	// More than the 1 MiB of the other routes, so it is read and validated.
	items := make([]map[string]any, 250)
	for i := range items {
		item := bulkItem(fmt.Sprintf("BIG-%d", i))
		item["name"] = strings.Repeat("n", 5000) // too long: 422 on every item
		items[i] = item
	}
	res := e.do(http.MethodPost, bulk, map[string]any{"items": items})
	if res.status != 422 || len(res.errorKeys()) != 250 {
		t.Errorf("a 1.2 MiB body: %d %.200s", res.status, res.body)
	}
	over := `{"ids":[],"pad":"` + strings.Repeat("a", 4<<20) + `"}`
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		if res := e.do(method, bulk, over); res.status != 413 {
			t.Errorf("%s over 4 MiB: %d, want 413", method, res.status)
		}
	}
}

func TestBulkRefusesUnknownFieldsAndWrongTypes(t *testing.T) {
	e := newEnv(t)
	item := bulkItem("BULK-1")
	item["zzz"] = 1
	for name, c := range map[string]struct {
		method string
		body   any
	}{
		"unknown item field": {http.MethodPost, map[string]any{"items": []map[string]any{item}}},
		"unknown top field":  {http.MethodPost, map[string]any{"items": []map[string]any{bulkItem("BULK-2")}, "zzz": 1}},
		"unknown variable":   {http.MethodPatch, map[string]any{"ids": []string{pCap}, "variables": map[string]any{"name": "x"}}},
		"unknown ids field":  {http.MethodDelete, map[string]any{"ids": []string{pCap}, "version": 1}},
		"ids of numbers":     {http.MethodDelete, map[string]any{"ids": []int{1}}},
	} {
		if res := e.do(c.method, bulk, c.body); res.status != 400 {
			t.Errorf("%s: %d %s, want 400", name, res.status, res.body)
		}
	}
	if n := e.count(`select count(*) from products where sku = 'BULK-1' or sku = 'BULK-2'`); n != 0 {
		t.Error("a refused request created a product")
	}
}

func TestBulkUpdateStatus(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.insertProduct("U-1", "draft", 1000), e.insertProduct("U-2", "active", 2000), e.insertProduct("U-3", "draft", 3000)
	variantsBefore := e.count(`select count(*) from product_variants where version = 1`)
	// The ids are not in the order of the rows' ids.
	res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{c, a, b}, "variables": map[string]any{"status": "archived"}})
	if res.status != 200 || !equal(ids(res.rows()), []string{c, a, b}) {
		t.Fatalf("%d %s", res.status, res.body)
	}
	for _, row := range res.rows() {
		m := row.(map[string]any)
		if m["status"] != "archived" || m["version"] != float64(2) {
			t.Errorf("row %v", m)
		}
		if vs, _ := m["variants"].([]any); len(vs) != 1 {
			t.Errorf("variants %v", m["variants"])
		}
	}
	if n := e.count(`select count(*) from products where status = 'archived' and sku like 'U-%'`); n != 3 {
		t.Errorf("archived = %d, want 3", n)
	}
	// Only products change: the variants are as they were.
	if n := e.count(`select count(*) from product_variants where version = 1`); n != variantsBefore {
		t.Errorf("variants with version 1: %d, want %d", n, variantsBefore)
	}
}

func TestBulkUpdateIncrementsTheVersionByExactlyOneEvenWhenNothingChanges(t *testing.T) {
	e := newEnv(t)
	a := e.insertProduct("V-1", "active", 1000)
	for want := 2; want <= 3; want++ {
		res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{a}, "variables": map[string]any{"status": "active", "price": 1000}})
		if res.status != 200 || res.rows()[0].(map[string]any)["version"] != float64(want) {
			t.Fatalf("%d %s, want version %d", res.status, res.body, want)
		}
		if got := e.version(a); got != want {
			t.Errorf("stored version = %d, want %d", got, want)
		}
	}
	// The open edit page held version 1: its save is now a conflict.
	if res := e.do(http.MethodPatch, base+"/"+a, map[string]any{"version": 1, "name": "Late"}); res.status != 409 {
		t.Errorf("a save with the old version: %d", res.status)
	}
}

func TestBulkUpdatePrice(t *testing.T) {
	e := newEnv(t)
	a, b := e.insertProduct("P-1", "active", 1000), e.insertProduct("P-2", "draft", 2500)
	res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{a, b}, "variables": map[string]any{"price": 777}})
	if res.status != 200 {
		t.Fatalf("%d %s", res.status, res.body)
	}
	for _, row := range res.rows() {
		if row.(map[string]any)["price"] != float64(777) {
			t.Errorf("row %v", row)
		}
	}
	res = e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{a}, "variables": map[string]any{"price": 0, "status": "draft"}})
	if res.status != 200 || res.rows()[0].(map[string]any)["price"] != float64(0) || res.rows()[0].(map[string]any)["status"] != "draft" {
		t.Errorf("%d %s", res.status, res.body)
	}
}

func TestBulkUpdatePricePercentRoundsHalfAwayFromZero(t *testing.T) {
	e := newEnv(t)
	// 1005 less 10 % is 904.5; 4 plus 12.5 % is 4.5; 12 plus 12.5 % is 13.5;
	// 10 less 5 % is 9.5: every one ends in .5 and goes up.
	cases := []struct {
		price   int64
		percent any
		want    float64
	}{
		{1005, -10, 905},
		{4, 12.5, 5},
		{12, 12.5, 14},
		{10, -5, 10},
		{1000, 12.5, 1125},
		{999, -99, 10},
		{1000, 1000, 11000},
		{1000, 0, 1000},
		{3, 33.33, 4},
	}
	for i, c := range cases {
		id := e.insertProduct(fmt.Sprintf("R-%d", i), "active", c.price)
		res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{id}, "variables": map[string]any{"price_percent": c.percent}})
		if res.status != 200 {
			t.Fatalf("%v %v: %d %s", c.price, c.percent, res.status, res.body)
		}
		if got := res.rows()[0].(map[string]any)["price"]; got != c.want {
			t.Errorf("%d %v %%: price = %v, want %v", c.price, c.percent, got, c.want)
		}
	}
}

func TestBulkUpdateRefusesBadVariables(t *testing.T) {
	e := newEnv(t)
	a := e.insertProduct("B-1", "active", 1000)
	one := []string{a}
	for name, c := range map[string]struct {
		body any
		key  string
		msg  string
	}{
		"price and percent": {map[string]any{"ids": one, "variables": map[string]any{"price": 5, "price_percent": 10}}, "variables.price_percent", "cannot be combined with price"},
		"no variables":      {map[string]any{"ids": one}, "variables", "is required"},
		"empty variables":   {map[string]any{"ids": one, "variables": map[string]any{}}, "variables", "is required"},
		"bad status":        {map[string]any{"ids": one, "variables": map[string]any{"status": "gone"}}, "variables.status", "must be draft, active or archived"},
		"null status":       {map[string]any{"ids": one, "variables": map[string]any{"status": nil}}, "variables.status", "must be draft, active or archived"},
		"negative price":    {map[string]any{"ids": one, "variables": map[string]any{"price": -1}}, "variables.price", "must be 0 or more"},
		"too large price":   {map[string]any{"ids": one, "variables": map[string]any{"price": 100_000_000_000}}, "variables.price", "is too large"},
		"percent below":     {map[string]any{"ids": one, "variables": map[string]any{"price_percent": -99.01}}, "variables.price_percent", "must be between -99 and 1000"},
		"percent above":     {map[string]any{"ids": one, "variables": map[string]any{"price_percent": 1000.01}}, "variables.price_percent", "must be between -99 and 1000"},
		"percent huge":      {map[string]any{"ids": one, "variables": map[string]any{"price_percent": 99999999999999999}}, "variables.price_percent", "must be between -99 and 1000"},
		"three decimals":    {map[string]any{"ids": one, "variables": map[string]any{"price_percent": 1.125}}, "variables.price_percent", "must be a number with at most two decimals"},
		"exponent":          {`{"ids":["` + a + `"],"variables":{"price_percent":1e1}}`, "variables.price_percent", "must be a number with at most two decimals"},
		"a string":          {`{"ids":["` + a + `"],"variables":{"price_percent":"10"}}`, "variables.price_percent", "must be a number with at most two decimals"},
		"id not valid":      {map[string]any{"ids": []string{"nope"}, "variables": map[string]any{"status": "draft"}}, "ids.0", "is not valid"},
		"id repeated":       {map[string]any{"ids": []string{a, a}, "variables": map[string]any{"status": "draft"}}, "ids.1", "is repeated"},
		"no ids":            {map[string]any{"ids": []string{}, "variables": map[string]any{"status": "draft"}}, "ids", "is required"},
		"ids missing":       {map[string]any{"variables": map[string]any{"status": "draft"}}, "ids", "is required"},
		"a 37 character id": {map[string]any{"ids": []string{"{" + a + "}"}, "variables": map[string]any{"status": "draft"}}, "ids.0", "is not valid"},
	} {
		before := e.snapshot(a)
		res := e.do(http.MethodPatch, bulk, c.body)
		if res.status != 422 || len(res.fieldErrors(c.key)) == 0 || res.fieldErrors(c.key)[0] != c.msg {
			t.Errorf("%s: %d %s, want 422 %s: %s", name, res.status, res.body, c.key, c.msg)
		}
		if e.snapshot(a) != before {
			t.Errorf("%s: a refused request changed the product", name)
		}
	}
	// The ends of the range are accepted.
	for _, p := range []any{-99, 1000, 0.01} {
		if res := e.do(http.MethodPatch, bulk, map[string]any{"ids": one, "variables": map[string]any{"price_percent": p}}); res.status != 200 {
			t.Errorf("%v %%: %d %s", p, res.status, res.body)
		}
	}
}

func TestBulkUpdateWithAnUnknownIDChangesNothing(t *testing.T) {
	e := newEnv(t)
	a, b := e.insertProduct("N-1", "draft", 1000), e.insertProduct("N-2", "draft", 2000)
	before := e.snapshots(a, b)
	for name, variables := range map[string]map[string]any{
		"status": {"status": "archived"}, "price": {"price": 5}, "percent": {"price_percent": 10},
	} {
		res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{a, missingID, b}, "variables": variables})
		wantFields(t, res, 422, "ids.1")
		if got := res.fieldErrors("ids.1"); got[0] != "does not exist" {
			t.Errorf("%s: %v", name, got)
		}
		if got := e.snapshots(a, b); got != before {
			t.Errorf("%s: a refused request changed the products:\n%s\nwas\n%s", name, got, before)
		}
	}
}

func TestBulkUpdateRefusesAPriceThatMakesAVariantNegative(t *testing.T) {
	e := newEnv(t)
	cheap := e.insertProduct("D-1", "active", 1000)
	e.exec(`update product_variants set price_delta = -500 where product_id = $1`, cheap)
	fine := e.insertProduct("D-2", "active", 1000)
	other := e.insertProduct("D-3", "active", 1000)
	before := e.snapshots(cheap, fine, other)
	// -90 % leaves 100: the variant of the first would sell for -400.
	res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{fine, cheap, other}, "variables": map[string]any{"price_percent": -90}})
	wantFields(t, res, 422, "ids.1")
	if got := res.fieldErrors("ids.1"); got[0] != "would make a variant price negative" {
		t.Errorf("ids.1: %v", got)
	}
	if got := e.snapshots(cheap, fine, other); got != before {
		t.Error("a refused request changed the products")
	}
	// The same through an explicit price.
	res = e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{cheap}, "variables": map[string]any{"price": 499}})
	wantFields(t, res, 422, "ids.0")
	// 500 is the edge: the variant sells for 0.
	if res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{cheap}, "variables": map[string]any{"price": 500}}); res.status != 200 {
		t.Errorf("price 500: %d %s", res.status, res.body)
	}
}

func TestBulkUpdateRefusesAPriceAboveTheBound(t *testing.T) {
	e := newEnv(t)
	big := e.insertProduct("L-1", "active", 99_999_999_999)
	small := e.insertProduct("L-2", "active", 1000)
	before := e.snapshots(big, small)
	res := e.do(http.MethodPatch, bulk, map[string]any{"ids": []string{small, big}, "variables": map[string]any{"price_percent": 10}})
	wantFields(t, res, 422, "ids.1")
	if got := res.fieldErrors("ids.1"); got[0] != "price is too large" {
		t.Errorf("ids.1: %v", got)
	}
	if got := e.snapshots(big, small); got != before {
		t.Error("a refused request changed the products")
	}
}

func TestBulkUpdateAndDeleteRefuseMoreThan500IDsBeforeAnySQL(t *testing.T) {
	e := newEnv(t)
	many := make([]string, 501)
	for i := range many {
		many[i] = missingID
	}
	emptySQL, _ := statements(e, http.MethodDelete, bulk, map[string]any{"ids": []string{}})
	for name, c := range map[string]struct {
		method string
		body   any
	}{
		"update": {http.MethodPatch, map[string]any{"ids": many, "variables": map[string]any{"status": "draft"}}},
		"delete": {http.MethodDelete, map[string]any{"ids": many}},
	} {
		n, res := statements(e, c.method, bulk, c.body)
		if res.status != 422 || firstError(res, "ids") != "must have at most 500 items" {
			t.Errorf("%s: %d %.200s", name, res.status, res.body)
		}
		if n != emptySQL {
			t.Errorf("%s: 501 ids ran %d statements, an empty list %d", name, n, emptySQL)
		}
	}
}

func TestBulkUpdateInOppositeOrdersDoesNotDeadlock(t *testing.T) {
	e := newEnv(t)
	const n = 30
	var asc []string
	for i := 0; i < n; i++ {
		asc = append(asc, e.insertProduct(fmt.Sprintf("K-%02d", i), "active", 1000))
	}
	rows, err := e.pool.Query(context.Background(), `select id::text from products where sku like 'K-%' order by id`)
	if err != nil {
		t.Fatal(err)
	}
	asc = asc[:0]
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		asc = append(asc, id)
	}
	rows.Close()
	desc := make([]string, n)
	for i, id := range asc {
		desc[n-1-i] = id
	}
	for round := 0; round < 20; round++ {
		var wg sync.WaitGroup
		results := make([]resp, 2)
		for k, list := range [][]string{asc, desc} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				status := []string{"draft", "archived"}[k]
				results[k] = e.do(http.MethodPatch, bulk, map[string]any{"ids": list, "variables": map[string]any{"status": status}})
			}()
		}
		wg.Wait()
		for k, res := range results {
			if res.status != 200 {
				t.Fatalf("round %d, request %d: %d %s", round, k, res.status, res.body)
			}
		}
	}
	if got := e.count(`select min(version) from products where sku like 'K-%'`); got != 41 {
		t.Errorf("min version = %d, want 41: every request counts once", got)
	}
}

func TestBulkDelete(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.insertProduct("X-1", "draft", 1000), e.insertProduct("X-2", "draft", 2000), e.insertProduct("X-3", "draft", 3000)
	res := e.do(http.MethodDelete, bulk, map[string]any{"ids": []string{c, a, b}})
	if res.status != 200 || !equal(ids(res.rows()), []string{c, a, b}) {
		t.Fatalf("%d %s", res.status, res.body)
	}
	for _, row := range res.rows() {
		m := row.(map[string]any)
		if vs, _ := m["variants"].([]any); len(vs) != 1 || m["status"] != "draft" {
			t.Errorf("deleted row %v", m)
		}
	}
	if n := e.count(`select count(*) from products where sku like 'X-%'`); n != 0 {
		t.Errorf("%d products left", n)
	}
	if n := e.count(`select count(*) from product_variants where sku like 'X-%'`); n != 0 {
		t.Errorf("%d variants left", n)
	}
}

func TestBulkDeleteRefusesANonDraftAnywhereInTheList(t *testing.T) {
	e := newEnv(t)
	a, b := e.insertProduct("Y-1", "draft", 1000), e.insertProduct("Y-2", "draft", 2000)
	active, archived := e.insertProduct("Y-3", "active", 1), e.insertProduct("Y-4", "archived", 1)
	before := e.snapshots(a, b, active, archived)
	// The non-drafts are last, so a check of the first id alone passes.
	res := e.do(http.MethodDelete, bulk, map[string]any{"ids": []string{a, b, active, archived}})
	wantFields(t, res, 422, "ids.2", "ids.3")
	for _, key := range []string{"ids.2", "ids.3"} {
		if got := res.fieldErrors(key); len(got) != 1 || got[0] != "is not a draft" {
			t.Errorf("%s: %v", key, got)
		}
	}
	if got := e.snapshots(a, b, active, archived); got != before {
		t.Error("a refused delete removed or changed a product")
	}
}

func TestBulkDeleteRefusesADraftWithHistory(t *testing.T) {
	e := newEnv(t)
	a, b := e.insertProduct("H-1", "draft", 1000), e.insertProduct("H-2", "draft", 2000)
	before := e.snapshots(a, pCap, b)
	res := e.do(http.MethodDelete, bulk, map[string]any{"ids": []string{a, pCap, b}})
	wantFields(t, res, 422, "ids.1")
	if got := res.fieldErrors("ids.1"); got[0] != "has stock or order history" {
		t.Errorf("ids.1: %v", got)
	}
	if got := e.snapshots(a, pCap, b); got != before {
		t.Error("a refused delete removed or changed a product")
	}
	if n := e.count(`select count(*) from product_variants where product_id = $1`, pCap); n != 2 {
		t.Errorf("variants of the product with history = %d, want 2", n)
	}
}

func TestBulkDeleteReportsEveryKindOfRefusalTogether(t *testing.T) {
	e := newEnv(t)
	a := e.insertProduct("Z-1", "draft", 1000)
	active := e.insertProduct("Z-2", "active", 1000)
	before := e.snapshots(a, active, pCap)
	res := e.do(http.MethodDelete, bulk, map[string]any{"ids": []string{pCap, a, active, missingID}})
	wantFields(t, res, 422, "ids.0", "ids.2", "ids.3")
	for key, msg := range map[string]string{"ids.0": "has stock or order history", "ids.2": "is not a draft", "ids.3": "does not exist"} {
		if got := res.fieldErrors(key); len(got) != 1 || got[0] != msg {
			t.Errorf("%s: %v, want %s", key, got, msg)
		}
	}
	if got := e.snapshots(a, active, pCap); got != before {
		t.Error("a refused delete removed or changed a product")
	}
}

func TestBulkDeleteRefusesBadIDs(t *testing.T) {
	e := newEnv(t)
	a := e.insertProduct("W-1", "draft", 1000)
	for name, c := range map[string]struct {
		ids []string
		key string
		msg string
	}{
		"not valid": {[]string{"nope"}, "ids.0", "is not valid"},
		"repeated":  {[]string{a, a}, "ids.1", "is repeated"},
		"empty":     {[]string{}, "ids", "is required"},
	} {
		res := e.do(http.MethodDelete, bulk, map[string]any{"ids": c.ids})
		if res.status != 422 || len(res.fieldErrors(c.key)) == 0 || res.fieldErrors(c.key)[0] != c.msg {
			t.Errorf("%s: %d %s", name, res.status, res.body)
		}
	}
	if n := e.count(`select count(*) from products where id = $1`, a); n != 1 {
		t.Error("a refused delete removed the product")
	}
}

func TestBulkRoutesNeedAMethodAndAnID(t *testing.T) {
	e := newEnv(t)
	res := e.do(http.MethodGet, bulk, nil)
	if res.status != 405 || res.header.Get("Allow") != "DELETE, PATCH, POST" {
		t.Errorf("GET %d Allow=%q", res.status, res.header.Get("Allow"))
	}
	// A product still reads at its own id.
	if res := e.get(base + "/" + pCap); res.status != 200 {
		t.Errorf("get: %d", res.status)
	}
}

// waitBlocked waits until a backend of this test's database is waiting for a
// lock, polling pg_stat_activity rather than sleeping.
func (e *env) waitBlocked() {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if e.count(`select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("no request was ever seen waiting for a lock")
}

// bulkAsync sends a bulk request on srv in a goroutine and returns what it
// will answer.
func (e *env) bulkAsync(srv *httptest.Server, method string, body any) func() resp {
	done := make(chan resp, 1)
	headers := map[string]string{"Cookie": auth.CookieName + "=" + e.cookie, "X-CSRF-Token": e.csrf}
	go func() { done <- e.send(srv, method, bulk, body, headers) }()
	return func() resp {
		select {
		case res := <-done:
			return res
		case <-time.After(15 * time.Second):
			e.t.Fatal("the bulk request never answered")
			return resp{}
		}
	}
}

func TestBulkUpdateReadsVariantsAfterWaitingForTheLocks(t *testing.T) {
	e := newEnv(t)
	p := e.insertProduct("W-1", "active", 1000)
	e.exec(`update product_variants set price_delta = -500 where product_id = $1`, p)
	before := e.snapshots(p)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `select id from products where id = $1 for update`, p); err != nil {
		t.Fatal(err)
	}
	// -10 % leaves 900: fine against -500, below zero against -950.
	answer := e.bulkAsync(e.srv, http.MethodPatch, map[string]any{"ids": []string{p}, "variables": map[string]any{"price_percent": -10}})
	e.waitBlocked()
	if _, err := tx.Exec(ctx, `update product_variants set price_delta = -950 where product_id = $1`, p); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	res := answer()
	wantFields(t, res, 422, "ids.0")
	if got := res.fieldErrors("ids.0"); got[0] != "would make a variant price negative" {
		t.Errorf("ids.0: %v", got)
	}
	want := strings.ReplaceAll(before, "-500", "-950")
	if got := e.snapshots(p); got != want {
		t.Errorf("a refused request changed the product:\n%s\nwas\n%s", got, want)
	}
}

// outOfOrderDatabase makes a physical order of the products that differs from
// their id order, and a server whose new connections cannot use an index, so a
// locking statement without `order by id` would lock in physical order. It
// returns the ids in ascending order and that server.
func (e *env) outOfOrderDatabase(status string) ([]string, *httptest.Server) {
	e.t.Helper()
	var asc []string
	for i := 0; i < 3; i++ {
		e.insertProduct(fmt.Sprintf("O-%d", i), status, 1000)
	}
	rows, err := e.pool.Query(context.Background(), `select id::text from products where sku like 'O-%' order by id`)
	if err != nil {
		e.t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			e.t.Fatal(err)
		}
		asc = append(asc, id)
	}
	rows.Close()
	// The new version of the lowest id lands after the others.
	e.exec(`update products set name = name || '!' where id = $1`, asc[0])
	if first := e.count(`select count(*) from (select id from products where sku like 'O-%' limit 1) s where id = $1`, asc[0]); first != 0 {
		e.t.Fatal("the lowest id is still first in the physical order")
	}
	var db string
	if err := e.pool.QueryRow(context.Background(), `select current_database()`).Scan(&db); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`alter database ` + db + ` set enable_indexscan = off`)
	e.exec(`alter database ` + db + ` set enable_bitmapscan = off`)
	cfg := e.pool.Config().Copy()
	fresh, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(fresh.Close)
	return asc, e.serve(fresh)
}

// lockedInIDOrder holds the lowest id from a second connection, runs the bulk
// request, and checks that while it waits it holds no higher id.
func (e *env) lockedInIDOrder(method string, body func(asc []string) any, status string) {
	e.t.Helper()
	asc, srv := e.outOfOrderDatabase(status)
	ctx := context.Background()
	hold, err := e.pool.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer hold.Rollback(ctx)
	if _, err := hold.Exec(ctx, `select id from products where id = $1 for update`, asc[0]); err != nil {
		e.t.Fatal(err)
	}
	answer := e.bulkAsync(srv, method, body(asc))
	e.waitBlocked()
	probe, err := e.pool.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer probe.Rollback(ctx)
	if _, err := probe.Exec(ctx, `select id from products where id = $1 for update nowait`, asc[2]); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "55P03" {
			e.t.Errorf("the request locked the highest id while waiting for the lowest: it locked out of id order")
		} else {
			e.t.Error(err)
		}
	}
	probe.Rollback(ctx)
	hold.Rollback(ctx)
	if res := answer(); res.status != 200 {
		e.t.Errorf("%d %s", res.status, res.body)
	}
}

func TestBulkUpdateLocksInIDOrderWhateverThePhysicalOrder(t *testing.T) {
	e := newEnv(t)
	e.lockedInIDOrder(http.MethodPatch, func(asc []string) any {
		return map[string]any{"ids": []string{asc[2], asc[1], asc[0]}, "variables": map[string]any{"status": "archived"}}
	}, "active")
}

func TestBulkDeleteLocksInIDOrderWhateverThePhysicalOrder(t *testing.T) {
	e := newEnv(t)
	e.lockedInIDOrder(http.MethodDelete, func(asc []string) any {
		return map[string]any{"ids": []string{asc[2], asc[1], asc[0]}}
	}, "draft")
}
