package stock_test

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

type movementPage struct {
	Data       []movement          `json:"data"`
	NextCursor *string             `json:"next_cursor"`
	Total      *int                `json:"total"`
	Fields     map[string][]string `json:"errors"`
}

func (e *env) movements(query, branch string) (int, movementPage) {
	e.t.Helper()
	status, b := e.get("/api/v1/stock-movements"+query, branch)
	var p movementPage
	if err := json.Unmarshal(b, &p); err != nil {
		e.t.Fatalf("%s: %d %s", query, status, b)
	}
	return status, p
}

// walk follows next_cursor from the first page and returns the ids in the
// order they came, failing if a page is longer than perPage.
func (e *env) walk(filters string, perPage int, branch string) []string {
	e.t.Helper()
	var got []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 100 {
			e.t.Fatal("the cursor never ends")
		}
		q := "?per_page=" + itoa(perPage) + "&cursor=" + url.QueryEscape(cursor)
		if filters != "" {
			q += "&filters=" + url.QueryEscape(filters)
		}
		status, p := e.movements(q, branch)
		if status != 200 {
			e.t.Fatalf("%s: %d %v", q, status, p.Fields)
		}
		if len(p.Data) > perPage {
			e.t.Fatalf("a page of %d rows, per_page is %d", len(p.Data), perPage)
		}
		for _, m := range p.Data {
			got = append(got, m.ID)
		}
		if p.NextCursor == nil {
			return got
		}
		cursor = *p.NextCursor
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func (e *env) idsWhere(where string, args ...any) []string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `select m.id::text from stock_movements m
		join product_variants v on v.id = m.variant_id join products p on p.id = v.product_id
		where m.branch_id = $1 and `+where+` order by m.id desc`, append([]any{bkk}, args...)...)
	if err != nil {
		e.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

// addMovements writes n adjustments of +1 to a variant of bkk, in one statement.
func (e *env) addMovements(variant string, n int) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `insert into stock_movements (branch_id, variant_id, delta, reason, note)
		select $1, $2, 1, 'adjustment', 'bulk ' || g from generate_series(1, $3) g`, bkk, variant, n); err != nil {
		e.t.Fatal(err)
	}
}

func TestMovementsCursorWalkHasNoGapsOrRepeats(t *testing.T) {
	e := newEnv(t)
	e.addMovements(e.freeVariants(bkk, 1)[0], 45)
	want := e.idsWhere("true")
	if len(want) < 60 {
		t.Fatalf("only %d movements; the walk would prove little", len(want))
	}
	for _, perPage := range []int{7, 10, len(want), 100} {
		got := e.walk("", perPage, bkk)
		if !slices.Equal(got, want) {
			t.Errorf("per_page %d: walked %d rows, want %d in descending id order", perPage, len(got), len(want))
		}
	}
	// A page that is exactly full and the last one ends with no cursor.
	if _, p := e.movements("?cursor=&per_page="+itoa(len(want)), bkk); p.NextCursor != nil {
		t.Errorf("the last page has a next_cursor %q", *p.NextCursor)
	}
	// Another branch's rows are not in it.
	other := e.walk("", 100, cnx)
	for _, id := range other {
		if slices.Contains(want, id) {
			t.Errorf("movement %s of cnx is in the list of bkk", id)
		}
	}
	if len(other) == 0 {
		t.Error("cnx has no movements, the check above proves nothing")
	}
}

func TestMovementsFilters(t *testing.T) {
	e := newEnv(t)
	e.addMovements(e.freeVariants(bkk, 1)[0], 12)
	var variant, sku, product string
	if err := e.pool.QueryRow(context.Background(), `select v.id::text, v.sku, p.name from stock_movements m
		join product_variants v on v.id = m.variant_id join products p on p.id = v.product_id
		where m.branch_id = $1 and m.reason = 'sale' limit 1`, bkk).Scan(&variant, &sku, &product); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, filters, where string
		args                 []any
	}{
		{"variant id", `[{"field":"variant.id","operator":"eq","value":"` + variant + `"}]`, "m.variant_id = $2", []any{variant}},
		{"variant sku", `[{"field":"variant.sku","operator":"contains","value":"` + sku[:3] + `"}]`, "v.sku ilike '%' || $2 || '%'", []any{sku[:3]}},
		{"product name", `[{"field":"product.name","operator":"contains","value":"` + product[:3] + `"}]`, "p.name ilike '%' || $2 || '%'", []any{product[:3]}},
		{"reason in", `[{"field":"reason","operator":"in","value":["sale","return"]}]`, "m.reason in ('sale', 'return')", nil},
		{"created at between", `[{"field":"created_at","operator":"between","value":["2020-01-01T00:00:00Z","2999-01-01T00:00:00Z"]}]`, "true", nil},
		{"created at in the past", `[{"field":"created_at","operator":"between","value":["2000-01-01T00:00:00Z","2001-01-01T00:00:00Z"]}]`, "false", nil},
		{"delta lt", `[{"field":"delta","operator":"lt","value":0}]`, "m.delta < 0", nil},
		{"delta gt", `[{"field":"delta","operator":"gt","value":1}]`, "m.delta > 1", nil},
		{"two filters", `[{"field":"reason","operator":"in","value":["adjustment"]},{"field":"delta","operator":"gt","value":0}]`, "m.reason = 'adjustment' and m.delta > 0", nil},
	}
	for _, c := range cases {
		want := e.idsWhere(c.where, c.args...)
		got := e.walk(c.filters, 5, bkk)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %d rows, want %d", c.name, len(got), len(want))
		}
		if c.where != "false" && len(want) == 0 {
			t.Errorf("%s: the filter matches nothing, the check proves little", c.name)
		}
	}
	// A filter the resource does not offer is a 422, not an ignored one.
	for _, f := range []string{
		`[{"field":"branch_id","operator":"eq","value":"` + cnx + `"}]`,
		`[{"field":"delta","operator":"eq","value":1}]`,
		`[{"field":"reason","operator":"eq","value":"sale"}]`,
		`[{"field":"note","operator":"contains","value":"x"}]`,
	} {
		if status, p := e.movements("?cursor=&filters="+url.QueryEscape(f), bkk); status != 422 {
			t.Errorf("filter %s: %d %v, want 422", f, status, p.Fields)
		}
	}
}

func TestMovementsByIds(t *testing.T) {
	e := newEnv(t)
	mine := e.idsWhere("true")[:3]
	var other string
	if err := e.pool.QueryRow(context.Background(), `select id::text from stock_movements where branch_id = $1 limit 1`, cnx).Scan(&other); err != nil {
		t.Fatal(err)
	}
	status, p := e.movements("?ids="+mine[0]+","+mine[1]+","+mine[2]+","+other, bkk)
	got := make([]string, len(p.Data))
	for i, m := range p.Data {
		got[i] = m.ID
	}
	want := slices.Clone(mine)
	slices.Sort(want)
	if status != 200 || !slices.Equal(got, want) || p.Total != nil || p.NextCursor != nil {
		t.Errorf("ids: %d %v, want %v without the other branch's %s", status, got, want, other)
	}
}

func TestMovementsAreReadOnlyAndCursorOnly(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	id := e.idsWhere("true")[0]
	for _, c := range []struct{ method, path string }{
		{"PATCH", "/api/v1/stock-movements/" + id}, {"PUT", "/api/v1/stock-movements/" + id}, {"DELETE", "/api/v1/stock-movements/" + id},
		{"PATCH", "/api/v1/stock-movements"}, {"PUT", "/api/v1/stock-movements"}, {"DELETE", "/api/v1/stock-movements"},
		{"POST", "/api/v1/stock-movements"}, {"GET", "/api/v1/stock-adjustments"},
	} {
		if status, b := e.call(c.method, c.path, bkk, s, map[string]any{"delta": 1}); status != 405 {
			t.Errorf("%s %s: %d %s, want 405", c.method, c.path, status, b)
		}
	}
	for _, q := range []string{"", "?page=1&per_page=5", "?cursor=&sort=delta", "?cursor=&page=2", "?cursor=%20bad", "?cursor=&per_page=0"} {
		if status, p := e.movements(q, bkk); status != 422 {
			t.Errorf("%q: %d %v, want 422", q, status, p.Fields)
		}
	}
	if n := e.count(`select count(*) from stock_movements where id = $1`, id); n != 1 {
		t.Errorf("the movement is gone: %d rows", n)
	}
}

func TestMovementRowShape(t *testing.T) {
	e := newEnv(t)
	var sale, adjustment, purchase string
	for reason, dst := range map[string]*string{"sale": &sale, "adjustment": &adjustment, "purchase": &purchase} {
		if err := e.pool.QueryRow(context.Background(), `select id::text from stock_movements where branch_id = $1 and reason = $2 order by id limit 1`, bkk, reason).Scan(dst); err != nil {
			t.Fatal(reason, err)
		}
	}
	get := func(id string) movement {
		status, b := e.get("/api/v1/stock-movements/"+id, bkk)
		var one struct{ Data movement }
		if err := json.Unmarshal(b, &one); err != nil || status != 200 {
			t.Fatalf("%d %s %v", status, b, err)
		}
		return one.Data
	}
	s, a, p := get(sale), get(adjustment), get(purchase)
	if s.Reason != "sale" || s.Delta >= 0 || s.OrderID == nil || s.PurchaseOrderID != nil || s.Staff == nil || s.Note != nil {
		t.Errorf("sale %+v", s)
	}
	if p.Reason != "purchase" || p.Delta <= 0 || p.PurchaseOrderID == nil || p.OrderID != nil {
		t.Errorf("purchase %+v", p)
	}
	if a.Reason != "adjustment" || a.Note == nil || a.OrderID != nil || a.PurchaseOrderID != nil {
		t.Errorf("adjustment %+v", a)
	}
	if a.Variant.ID == "" || a.Variant.SKU == "" || a.Product.Name == "" || a.CreatedAt == "" {
		t.Errorf("refs %+v", a)
	}
	// The list gives the same row.
	if _, list := e.movements("?ids="+adjustment, bkk); len(list.Data) != 1 || list.Data[0].ID != a.ID || *list.Data[0].Note != *a.Note {
		t.Errorf("list row %+v differs from %+v", list.Data, a)
	}
	// A movement of another branch is a 404; a malformed id too.
	var other string
	if err := e.pool.QueryRow(context.Background(), `select id::text from stock_movements where branch_id = $1 limit 1`, cnx).Scan(&other); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{other, "not-a-uuid"} {
		if status, _ := e.get("/api/v1/stock-movements/"+id, bkk); status != 404 {
			t.Errorf("get %s: %d, want 404", id, status)
		}
	}
}
