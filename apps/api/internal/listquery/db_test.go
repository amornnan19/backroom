package listquery_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/listquery"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// These tests run the generated SQL against PostgreSQL and compare it with
// statements written by hand.

const productsFrom = `products p join categories c on c.id = p.category_id
	left join uploads u on u.id = p.image_upload_id`

var products = listquery.Resource{
	Fields: map[string]listquery.Field{
		"sku":             {Column: "p.sku", Type: listquery.Text, Sortable: true},
		"name":            {Column: "p.name", Type: listquery.Text, Sortable: true},
		"status":          {Column: "p.status", Type: listquery.Enum, Enum: []string{"draft", "active", "archived"}, Sortable: true},
		"price":           {Column: "p.price", Type: listquery.Money, Sortable: true},
		"version":         {Column: "p.version", Type: listquery.Int},
		"created_at":      {Column: "p.created_at", Type: listquery.Time, Sortable: true},
		"category.id":     {Column: "p.category_id", Type: listquery.UUID},
		"category.name":   {Column: "c.name", Type: listquery.Text, Sortable: true},
		"image_upload_id": {Column: "p.image_upload_id", Type: listquery.UUID},
		"image.path":      {Column: "u.path", Type: listquery.Text},
		"image.size":      {Column: "u.size", Type: listquery.Money},
		"has_image":       {Column: "(p.image_upload_id is not null)", Type: listquery.Bool},
	},
	DefaultSort: []listquery.Sort{{Field: "name"}},
	IDColumn:    "p.id",
	AllowPage:   true,
}

var movements = listquery.Resource{
	Fields: map[string]listquery.Field{
		"reason":     {Column: "m.reason", Type: listquery.Enum, Enum: []string{"purchase", "sale", "return", "adjustment", "transfer"}},
		"branch_id":  {Column: "m.branch_id", Type: listquery.UUID},
		"delta":      {Column: "m.delta", Type: listquery.Int},
		"created_at": {Column: "m.created_at", Type: listquery.Time},
	},
	IDColumn:    "m.id",
	AllowCursor: true,
}

func TestResourcesAreValid(t *testing.T) {
	for name, r := range map[string]listquery.Resource{"products": products, "movements": movements} {
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// fixture is a seeded database plus two rows whose names hold LIKE
// metacharacters, two product images, and distinct creation times.
func fixture(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	if err := seed.Run(ctx, pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, sql := range []string{
		`insert into products (sku, name, category_id, status, price)
		   select 'EXTRA-1', '50%_off\now', id, 'draft', 10000 from categories where name = 'Hats'`,
		`insert into products (sku, name, category_id, status, price)
		   select 'EXTRA-2', '50xxoff\now', id, 'draft', 20000 from categories where name = 'Hats'`,
		`insert into uploads (path, mime, size, staff_id)
		   select 'img/a.png', 'image/png', 500, id from staff order by id limit 1`,
		`insert into uploads (path, mime, size, staff_id)
		   select 'img/b.png', 'image/png', 5000, id from staff order by id limit 1`,
		`update products set version = 2 where sku in ('CAP-DAD', 'EXTRA-1')`,
		`update products set image_upload_id = (select id from uploads where path = 'img/a.png') where sku = 'CAP-DAD'`,
		`update products set image_upload_id = (select id from uploads where path = 'img/b.png') where sku = 'JEANS-SLIM'`,
		`update products p set created_at = timestamptz '2026-01-01' + (r.n - 1) * interval '1 day'
		   from (select id, row_number() over (order by sku) n from products) r where r.id = p.id`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	return pool
}

func idsOf(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func parse(t *testing.T, r listquery.Resource, kv ...string) listquery.Query {
	t.Helper()
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	q, err := listquery.Parse(v, r)
	if err != nil {
		t.Fatalf("Parse(%v): %v", kv, err)
	}
	return q
}

// listed runs the filters through Select and returns the sorted ids.
func listed(t *testing.T, pool *pgxpool.Pool, filters string) []string {
	t.Helper()
	q := parse(t, products, "filters", filters, "per_page", "100")
	sql, args, _ := q.Select("p.id::text", productsFrom, listquery.Cond{})
	got := idsOf(t, pool, sql, args...)
	slices.Sort(got)
	return got
}

func byHand(t *testing.T, pool *pgxpool.Pool, cond string) []string {
	t.Helper()
	got := idsOf(t, pool, "select p.id::text from "+productsFrom+" where "+cond)
	slices.Sort(got)
	return got
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func f(field, op, value string) string {
	return fmt.Sprintf(`{"field":%q,"operator":%q,"value":%s}`, field, op, value)
}

func TestOperatorsMatchHandWrittenSQL(t *testing.T) {
	pool := fixture(t)
	total := len(byHand(t, pool, "true"))
	if total != 8 {
		t.Fatalf("fixture has %d products, want 8", total)
	}
	var catT, catB string
	if err := pool.QueryRow(context.Background(),
		`select (select id::text from categories where name = 'T-Shirts'), (select id::text from categories where name = 'Bags')`).
		Scan(&catT, &catB); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		json  string
		hand  string
		empty bool // zero rows is the expected answer
	}{
		{"eq", f("sku", "eq", `"CAP-DAD"`), `p.sku = 'CAP-DAD'`, false},
		{"eq is case sensitive", f("sku", "eq", `"cap-dad"`), `p.sku = 'cap-dad'`, true},
		{"eqs", f("sku", "eqs", `"CAP-DAD"`), `p.sku = 'CAP-DAD'`, false},
		{"ne", f("status", "ne", `"active"`), `p.status <> 'active'`, false},
		{"nes", f("sku", "nes", `"CAP-DAD"`), `p.sku <> 'CAP-DAD'`, false},
		{"lt", f("price", "lt", `45000`), `p.price < 45000`, false},
		{"gt", f("price", "gt", `45000`), `p.price > 45000`, false},
		{"lte", f("price", "lte", `"45000"`), `p.price <= 45000`, false},
		{"gte", f("price", "gte", `45000`), `p.price >= 45000`, false},
		{"in", f("status", "in", `["draft","archived"]`), `p.status in ('draft','archived')`, false},
		{"nin", f("status", "nin", `["draft"]`), `p.status not in ('draft')`, false},
		{"in money", f("price", "in", `[29000,"79000"]`), `p.price in (29000, 79000)`, false},
		{"in uuid", f("category.id", "in", `["`+catT+`","`+catB+`"]`), `p.category_id in ('` + catT + `','` + catB + `')`, false},
		{"eq uuid", f("category.id", "eq", `"`+catT+`"`), `p.category_id = '` + catT + `'`, false},
		{"ne uuid", f("category.id", "ne", `"`+catT+`"`), `p.category_id <> '` + catT + `'`, false},
		{"between", f("price", "between", `[25000,59000]`), `p.price >= 25000 and p.price <= 59000`, false},
		{"nbetween", f("price", "nbetween", `[25000,59000]`), `not (p.price >= 25000 and p.price <= 59000)`, false},
		{"null", f("image_upload_id", "null", `null`), `p.image_upload_id is null`, false},
		{"nnull", f("image_upload_id", "nnull", `null`), `p.image_upload_id is not null`, false},
		{"contains", f("name", "contains", `"SHIRT"`), `lower(p.name) like '%shirt%'`, false},
		{"containss", f("name", "containss", `"Shirt"`), `p.name like '%Shirt%'`, false},
		{"containss is case sensitive", f("name", "containss", `"SHIRT"`), `p.name like '%SHIRT%'`, true},
		{"ncontains", f("name", "ncontains", `"shirt"`), `lower(p.name) not like '%shirt%'`, false},
		{"ncontainss", f("name", "ncontainss", `"Shirt"`), `p.name not like '%Shirt%'`, false},
		{"startswith", f("name", "startswith", `"DAD"`), `lower(p.name) like 'dad%'`, false},
		{"startswiths", f("name", "startswiths", `"Dad"`), `p.name like 'Dad%'`, false},
		{"nstartswith", f("name", "nstartswith", `"dad"`), `lower(p.name) not like 'dad%'`, false},
		{"nstartswiths", f("name", "nstartswiths", `"Dad"`), `p.name not like 'Dad%'`, false},
		{"endswith", f("name", "endswith", `"CAP"`), `lower(p.name) like '%cap'`, false},
		{"endswiths", f("name", "endswiths", `"Cap"`), `p.name like '%Cap'`, false},
		{"nendswith", f("name", "nendswith", `"cap"`), `lower(p.name) not like '%cap'`, false},
		{"nendswiths", f("name", "nendswiths", `"Cap"`), `p.name not like '%Cap'`, false},
		{"bool true", f("has_image", "eq", `true`), `p.image_upload_id is not null`, false},
		{"bool false", f("has_image", "eq", `"false"`), `p.image_upload_id is null`, false},
		{"bool ne", f("has_image", "ne", `true`), `p.image_upload_id is null`, false},
		{"int", f("version", "eq", `2`), `p.version = 2`, false},
		{"time gte", f("created_at", "gte", `"2026-01-04T00:00:00Z"`), `p.created_at >= '2026-01-04'`, false},
		{"time lt", f("created_at", "lt", `"2026-01-04T00:00:00Z"`), `p.created_at < '2026-01-04'`, false},
		{"time between", f("created_at", "between", `["2026-01-02T00:00:00Z","2026-01-03T00:00:00Z"]`),
			`p.created_at between '2026-01-02' and '2026-01-03'`, false},
		{"joined column", f("category.name", "contains", `"SHIRT"`), `lower(c.name) like '%shirt%'`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, want := listed(t, pool, `[`+c.json+`]`), byHand(t, pool, c.hand)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %d rows, hand-written SQL returns %d", len(got), len(want))
			}
			if c.empty != (len(got) == 0) {
				t.Fatalf("%d rows; the case would prove nothing", len(got))
			}
			if len(got) == total {
				t.Fatalf("every row matches; the case would prove nothing")
			}
		})
	}
}

func TestNestedGroupsMatchHandWrittenSQL(t *testing.T) {
	pool := fixture(t)
	filters := `[
	  {"operator":"or","value":[
	    ` + f("name", "contains", `"shirt"`) + `,
	    {"operator":"and","value":[` + f("status", "eq", `"draft"`) + `,` + f("price", "lt", `15000`) + `]}
	  ]},
	  ` + f("price", "gt", `10000`) + `,
	  {"operator":"or","value":[{"operator":"and","value":[{"operator":"or","value":[
	    ` + f("sku", "startswith", `"TS"`) + `,` + f("sku", "startswith", `"SH"`) + `]}]}]}
	]`
	got := listed(t, pool, filters)
	want := byHand(t, pool, `(lower(p.name) like '%shirt%' or (p.status = 'draft' and p.price < 15000))
	  and p.price > 10000 and (p.sku like 'TS%' or p.sku like 'SH%')`)
	if !reflect.DeepEqual(got, want) || len(got) != 2 {
		t.Fatalf("got %d rows, hand-written SQL returns %d (want 2)", len(got), len(want))
	}
	// "or" really is or: dropping the group changes the answer
	if n := len(listed(t, pool, `[`+f("name", "contains", `"shirt"`)+`,`+f("status", "eq", `"draft"`)+`]`)); n != 0 {
		t.Fatalf("and of two disjoint conditions returned %d rows", n)
	}
}

func TestLikeMetacharactersMatchLiterally(t *testing.T) {
	pool := fixture(t)
	for name, c := range map[string]struct{ op, value, wantSKU string }{
		"all three":        {"contains", `50%_off\\now`, "EXTRA-1"},
		"percent":          {"contains", `%`, "EXTRA-1"},
		"underscore":       {"contains", `_`, "EXTRA-1"},
		"backslash":        {"contains", `\\`, ""},
		"startswith":       {"startswith", `50%_`, "EXTRA-1"},
		"endswith":         {"endswith", `_off\\now`, "EXTRA-1"},
		"case sensitive s": {"containss", `50%_off\\now`, "EXTRA-1"},
	} {
		got := idsOf(t, pool, "select p.sku from "+productsFrom+" where p.id::text = any($1) order by 1",
			listed(t, pool, `[`+f("name", c.op, `"`+c.value+`"`)+`]`))
		if c.wantSKU == "" { // a backslash is in both extra names
			if !reflect.DeepEqual(got, []string{"EXTRA-1", "EXTRA-2"}) {
				t.Errorf("%s: %v", name, got)
			}
			continue
		}
		if !reflect.DeepEqual(got, []string{c.wantSKU}) {
			t.Errorf("%s: %v, want only %s", name, got, c.wantSKU)
		}
	}
}

func TestHostileValueIsOnlyData(t *testing.T) {
	pool := fixture(t)
	for _, v := range []string{`'; drop table products; --`, `") or 1=1--`, `' or '1'='1`} {
		for _, op := range []string{"eq", "contains", "ne"} {
			got := listed(t, pool, `[`+f("name", op, jsonString(v))+`]`)
			want := 0
			if op == "ne" {
				want = 8 // not equal to a name nobody has: every row
			}
			if len(got) != want {
				t.Errorf("%s %q: %d rows, want %d", op, v, len(got), want)
			}
		}
	}
	var exists bool
	if err := pool.QueryRow(context.Background(),
		`select to_regclass('public.products') is not null and (select count(*) from products) = 8`).Scan(&exists); err != nil || !exists {
		t.Fatalf("products table damaged: %v %v", exists, err)
	}
}

func TestNullSemantics(t *testing.T) {
	pool := fixture(t)
	// two products have an image; six have none, so u.path and u.size are NULL
	for name, c := range map[string]struct {
		json string
		want int
	}{
		"ne":        {f("image.path", "ne", `"img/a.png"`), 7},
		"nin":       {f("image.path", "nin", `["img/a.png"]`), 7},
		"ncontains": {f("image.path", "ncontains", `"a.png"`), 7},
		"nbetween":  {f("image.size", "nbetween", `[1,1000]`), 7},
		"ne uuid":   {f("image_upload_id", "ne", `"`+uuid.Nil.String()+`"`), 8},
		"eq":        {f("image.path", "eq", `"img/a.png"`), 1},
		"between":   {f("image.size", "between", `[1,1000]`), 1},
	} {
		got := listed(t, pool, `[`+c.json+`]`)
		if len(got) != c.want {
			t.Errorf("%s: %d rows, want %d", name, len(got), c.want)
		}
	}
	// the NULL rows are among them
	got := listed(t, pool, `[`+f("image.path", "ne", `"img/a.png"`)+`]`)
	nulls := byHand(t, pool, `p.image_upload_id is null`)
	for _, id := range nulls {
		if !slices.Contains(got, id) {
			t.Fatalf("a row without an image is missing from ne")
		}
	}
}

func TestPageModeCoversEveryRowOnce(t *testing.T) {
	pool := fixture(t)
	for _, sortParam := range []string{"status", "-status", "price,-name", "-category.name", ""} {
		for _, filters := range []string{`[]`, `[` + f("price", "gt", `15000`) + `]`} {
			t.Run(sortParam+filters, func(t *testing.T) {
				base := listquery.Cond{SQL: "p.status <> $1", Args: []any{"archived"}}
				kv := []string{"filters", filters}
				if sortParam != "" {
					kv = append(kv, "sort", sortParam)
				}
				var walked []string
				all := parse(t, products, append(kv, "page", "1", "per_page", "3")...)
				countSQL, countArgs, _ := all.Count(productsFrom, base)
				var total int
				if err := pool.QueryRow(context.Background(), countSQL, countArgs...).Scan(&total); err != nil {
					t.Fatal(err)
				}
				for page := 1; page <= (total+2)/3+1; page++ {
					q := parse(t, products, append(kv, "page", fmt.Sprint(page), "per_page", "3")...)
					sql, args, _ := q.Select("p.id::text", productsFrom, base)
					walked = append(walked, idsOf(t, pool, sql, args...)...)
				}
				// the same statement without paging, in the same order
				q := parse(t, products, append(kv, "per_page", "100")...)
				sql, args, _ := q.Select("p.id::text", productsFrom, base)
				if want := idsOf(t, pool, sql, args...); !reflect.DeepEqual(walked, want) || len(walked) != total {
					t.Fatalf("pages walked %d rows, one big page %d, count %d; equal order: %v",
						len(walked), len(want), total, reflect.DeepEqual(walked, want))
				}
				seen := map[string]bool{}
				for _, id := range walked {
					if seen[id] {
						t.Fatalf("row %s on two pages", id)
					}
					seen[id] = true
				}
			})
		}
	}
}

func TestSortWithTiesIsStableAndTotal(t *testing.T) {
	pool := fixture(t)
	// status has ties (five active-or-draft rows); the id column decides them
	for sortParam, order := range map[string]string{
		"status":  "p.status asc, p.id asc",
		"-status": "p.status desc, p.id desc",
	} {
		q := parse(t, products, "sort", sortParam, "per_page", "100")
		sql, args, _ := q.Select("p.id::text", productsFrom, listquery.Cond{})
		got := idsOf(t, pool, sql, args...)
		want := idsOf(t, pool, "select p.id::text from "+productsFrom+" order by "+order)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("sort %s: order differs from %s", sortParam, order)
		}
	}
}

func TestCursorModeVisitsEveryRowOnce(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	if err := seed.Run(ctx, pool); err != nil {
		t.Fatal(err)
	}
	type row struct{ ID uuid.UUID }
	for name, filters := range map[string]string{
		"all":    "",
		"filter": `[` + f("reason", "in", `["sale","purchase"]`) + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			where := "true"
			if filters != "" {
				where = "m.reason in ('sale','purchase')"
			}
			want := idsOf(t, pool, "select m.id::text from stock_movements m where "+where+" order by m.id desc")
			if len(want) < 15 {
				t.Fatalf("seed has %d movements; the walk would prove little", len(want))
			}
			var walked []string
			cursor, pages := "", 0
			for {
				kv := []string{"cursor", cursor, "per_page", "7"}
				if filters != "" {
					kv = append(kv, "filters", filters)
				}
				q := parse(t, movements, kv...)
				sql, args, _ := q.Select("m.id", "stock_movements m", listquery.Cond{})
				rows, err := pool.Query(ctx, sql, args...)
				if err != nil {
					t.Fatalf("%s: %v", sql, err)
				}
				var got []row
				for rows.Next() {
					var r row
					if err := rows.Scan(&r.ID); err != nil {
						t.Fatal(err)
					}
					got = append(got, r)
				}
				rows.Close()
				data, next := listquery.Page(got, q.PerPage, func(r row) uuid.UUID { return r.ID })
				if len(data) > 7 {
					t.Fatalf("page has %d rows", len(data))
				}
				for _, r := range data {
					walked = append(walked, r.ID.String())
				}
				pages++
				if next == "" {
					break
				}
				if pages > 100 {
					t.Fatal("the cursor never ends")
				}
				cursor = next
			}
			if !reflect.DeepEqual(walked, want) {
				t.Fatalf("walked %d rows in %d pages, want %d in descending id order", len(walked), pages, len(want))
			}
			if wantPages := (len(want) + 6) / 7; pages != wantPages {
				t.Fatalf("%d pages, want %d", pages, wantPages)
			}
		})
	}
}

func TestCursorModeExactMultipleEndsWithNoCursor(t *testing.T) {
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from stock_movements`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	type row struct{ ID uuid.UUID }
	q := parse(t, movements, "cursor", "", "per_page", fmt.Sprint(n))
	sql, args, _ := q.Select("m.id", "stock_movements m", listquery.Cond{})
	rows, err := pool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.ID); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	rows.Close()
	data, next := listquery.Page(got, q.PerPage, func(r row) uuid.UUID { return r.ID })
	if len(data) != n || next != "" {
		t.Fatalf("%d rows and cursor %q for a table of exactly %d rows", len(data), next, n)
	}
}

func TestManyModeReturnsExactlyTheRequestedIDs(t *testing.T) {
	pool := fixture(t)
	all := byHand(t, pool, "true")
	want := []string{all[0], all[3], all[5]}
	missing := uuid.New().String()
	q := parse(t, products, "ids", strings.Join([]string{want[0], missing, want[1], want[2], want[0]}, ","))
	sql, args, _ := q.Select("p.id::text", productsFrom, listquery.Cond{})
	got := idsOf(t, pool, sql, args...)
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// the caller's own condition still applies
	sql, args, _ = q.Select("p.id::text", productsFrom, listquery.Cond{SQL: "p.id <> $1", Args: []any{want[0]}})
	if got := idsOf(t, pool, sql, args...); len(got) != 2 {
		t.Fatalf("base condition ignored in many mode: %v", got)
	}
}

func TestBaseConditionCombinesWithFilters(t *testing.T) {
	pool := fixture(t)
	q := parse(t, products, "per_page", "100", "sort", "price",
		"filters", `[`+f("price", "gt", `15000`)+`,`+f("name", "contains", `"a"`)+`]`)
	base := listquery.Cond{SQL: "p.status <> $1", Args: []any{"archived"}}
	sql, args, _ := q.Select("p.id::text", productsFrom, base)
	if !strings.Contains(sql, "p.status <> $1") || !strings.Contains(sql, "$2") || !strings.Contains(sql, "$3") {
		t.Fatalf("placeholders: %s", sql)
	}
	got := idsOf(t, pool, sql, args...)
	want := idsOf(t, pool, `select p.id::text from `+productsFrom+
		` where p.status <> 'archived' and p.price > 15000 and lower(p.name) like '%a%' order by p.price, p.id`)
	if !reflect.DeepEqual(got, want) || len(got) == 0 {
		t.Fatalf("got %d rows, hand-written SQL returns %d", len(got), len(want))
	}
	countSQL, countArgs, _ := q.Count(productsFrom, base)
	var n int
	if err := pool.QueryRow(context.Background(), countSQL, countArgs...).Scan(&n); err != nil || n != len(want) {
		t.Fatalf("count %d (%v), want %d", n, err, len(want))
	}
}
