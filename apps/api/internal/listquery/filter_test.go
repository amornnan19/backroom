package listquery

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func f(field, op, value string) string {
	return fmt.Sprintf(`{"field":%q,"operator":%q,"value":%s}`, field, op, value)
}

func TestOperatorTemplates(t *testing.T) {
	const esc = ` escape '\'`
	cases := []struct {
		name string
		json string
		sql  string
		args []any
	}{
		{"eq", f("sku", "eq", `"A"`), "p.sku = $1", []any{"A"}},
		{"eqs", f("sku", "eqs", `"A"`), "p.sku = $1", []any{"A"}},
		{"ne", f("sku", "ne", `"A"`), "p.sku is distinct from $1", []any{"A"}},
		{"nes", f("sku", "nes", `"A"`), "p.sku is distinct from $1", []any{"A"}},
		{"lt", f("price", "lt", `5`), "p.price < $1", []any{int64(5)}},
		{"gt", f("price", "gt", `5`), "p.price > $1", []any{int64(5)}},
		{"lte", f("price", "lte", `"5"`), "p.price <= $1", []any{int64(5)}},
		{"gte", f("price", "gte", `-5`), "p.price >= $1", []any{int64(-5)}},
		{"in", f("sku", "in", `["a","b"]`), "p.sku = any($1)", []any{[]string{"a", "b"}}},
		{"nin", f("sku", "nin", `["a"]`), "(p.sku is null or p.sku <> all($1))", []any{[]string{"a"}}},
		{"in enum", f("status", "in", `["draft","active"]`), "p.status = any($1)", []any{[]string{"draft", "active"}}},
		{"in int", f("price", "in", `[1,"2"]`), "p.price = any($1)", []any{[]int64{1, 2}}},
		{"in uuid", f("category.id", "in", `["`+uuidA+`"]`), "p.category_id = any($1)", []any{[]string{uuidA}}},
		{"between", f("price", "between", `[1,2]`), "p.price between $1 and $2", []any{int64(1), int64(2)}},
		{"nbetween", f("price", "nbetween", `[1,2]`), "(p.price is null or p.price not between $1 and $2)", []any{int64(1), int64(2)}},
		{"null", f("image_upload_id", "null", `null`), "p.image_upload_id is null", nil},
		{"nnull", f("image_upload_id", "nnull", `1`), "p.image_upload_id is not null", nil},
		{"null without value", `{"field":"image_upload_id","operator":"null"}`, "p.image_upload_id is null", nil},
		{"contains", f("name", "contains", `"a%b_c\\d"`), "p.name ilike $1" + esc, []any{`%a\%b\_c\\d%`}},
		{"ncontains", f("name", "ncontains", `"x"`), `(p.name is null or p.name not ilike $1` + esc + `)`, []any{`%x%`}},
		{"containss", f("name", "containss", `"x"`), "p.name like $1" + esc, []any{`%x%`}},
		{"ncontainss", f("name", "ncontainss", `"x"`), `(p.name is null or p.name not like $1` + esc + `)`, []any{`%x%`}},
		{"startswith", f("name", "startswith", `"x"`), "p.name ilike $1" + esc, []any{`x%`}},
		{"nstartswith", f("name", "nstartswith", `"x"`), `(p.name is null or p.name not ilike $1` + esc + `)`, []any{`x%`}},
		{"startswiths", f("name", "startswiths", `"x"`), "p.name like $1" + esc, []any{`x%`}},
		{"nstartswiths", f("name", "nstartswiths", `"x"`), `(p.name is null or p.name not like $1` + esc + `)`, []any{`x%`}},
		{"endswith", f("name", "endswith", `"x"`), "p.name ilike $1" + esc, []any{`%x`}},
		{"nendswith", f("name", "nendswith", `"x"`), `(p.name is null or p.name not ilike $1` + esc + `)`, []any{`%x`}},
		{"endswiths", f("name", "endswiths", `"x"`), "p.name like $1" + esc, []any{`%x`}},
		{"nendswiths", f("name", "nendswiths", `"x"`), `(p.name is null or p.name not like $1` + esc + `)`, []any{`%x`}},
		{"bool", f("has_image", "eq", `true`), "(p.image_upload_id is not null) = $1", []any{true}},
		{"bool string", f("has_image", "ne", `"false"`), "(p.image_upload_id is not null) is distinct from $1", []any{false}},
		{"int", f("version", "gte", `3`), "p.version >= $1", []any{int32(3)}},
		{"uuid normalised", f("category.id", "eq", `"`+strings.ToUpper(uuidHex)+`"`), "p.category_id = $1", []any{uuidHex}},
		{"time", f("created_at", "gte", `"2026-12-17T08:00:00Z"`), "p.created_at >= $1",
			[]any{time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)}},
		{"date", f("created_at", "lt", `"2026-12-17T00:00:00Z"`), "p.created_at < $1", []any{time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)}},
		{"time between", f("created_at", "between", `["2026-01-01T00:00:00Z","2026-12-31T00:00:00Z"]`), "p.created_at between $1 and $2",
			[]any{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := c.json
			if !strings.HasPrefix(raw, "[") {
				raw = "[" + raw + "]"
			}
			q := mustParse(t, filters(raw))
			sql, args := q.whereClause(1)
			if sql != "where "+c.sql {
				t.Fatalf("sql %q, want %q", sql, "where "+c.sql)
			}
			if !reflect.DeepEqual(args, c.args) {
				t.Fatalf("args %#v, want %#v", args, c.args)
			}
		})
	}
}

func TestGroups(t *testing.T) {
	a, b, c := f("sku", "eq", `"a"`), f("price", "gt", `1`), f("name", "eq", `"n"`)
	cases := []struct {
		name, json, sql string
		nargs           int
	}{
		{"top level is and", "[" + a + "," + b + "]", "where p.sku = $1 and p.price > $2", 2},
		{"or group", `[{"operator":"or","value":[` + a + "," + b + `]}]`, "where (p.sku = $1 or p.price > $2)", 2},
		{"nested", `[` + c + `,{"operator":"or","value":[` + a + `,{"operator":"and","value":[` + b + `,` + c + `]}]}]`,
			"where p.name = $1 and (p.sku = $2 or (p.price > $3 and p.name = $4))", 4},
		{"between inside or", `[{"operator":"or","value":[` + f("price", "between", `[1,2]`) + `,` + a + `]}]`,
			"where (p.price between $1 and $2 or p.sku = $3)", 3},
		{"empty", `[]`, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sql, args := mustParse(t, filters(tc.json)).whereClause(1)
			if sql != tc.sql || len(args) != tc.nargs {
				t.Fatalf("%q %v, want %q with %d args", sql, args, tc.sql, tc.nargs)
			}
		})
	}
}

func TestFilterErrors(t *testing.T) {
	a := f("sku", "eq", `"a"`)
	group := func(inner string) string { return `{"operator":"or","value":[` + inner + `]}` }
	nested := func(depth int) string { // depth groups around one leaf
		s := a
		for i := 0; i < depth; i++ {
			s = group(s)
		}
		return "[" + s + "]"
	}
	leaves := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat(a+",", n), ",") + "]" }
	cases := []struct{ name, json string }{
		{"not json", `x`},
		{"object", `{"field":"sku"}`},
		{"null", `null`},
		{"string", `"x"`},
		{"trailing data", `[] []`},
		{"trailing garbage", `[]x`},
		{"element not object", `["x"]`},
		{"element null", `[null]`},
		{"unknown key", `[{"field":"sku","operator":"eq","value":"a","key":"x"}]`},
		{"unknown field", `[` + f("secret", "eq", `"a"`) + `]`},
		{"column name as field", `[` + f("p.sku", "eq", `"a"`) + `]`},
		{"unknown operator", `[` + f("sku", "regex", `"a"`) + `]`},
		{"ina unsupported", `[` + f("sku", "ina", `["a"]`) + `]`},
		{"missing operator", `[{"field":"sku","value":"a"}]`},
		{"operator not a string", `[{"field":"sku","operator":1,"value":"a"}]`},
		{"field not a string", `[{"field":1,"operator":"eq","value":"a"}]`},
		{"missing field", `[{"operator":"eq","value":"a"}]`},
		{"missing value", `[{"field":"sku","operator":"eq"}]`},
		{"null value", `[` + f("sku", "eq", `null`) + `]`},
		{"empty group", `[` + group("") + `]`},
		{"group value not array", `[{"operator":"or","value":"x"}]`},
		{"group without value", `[{"operator":"or"}]`},
		{"group with field", `[{"field":"sku","operator":"or","value":[` + a + `]}]`},
		{"depth 4", nested(4)},
		{"21 conditions", leaves(21)},
		{"too long", `[` + strings.Repeat(" ", maxFiltersBytes) + `]`},
		// operators not valid for the type
		{"contains on int", `[` + f("price", "contains", `"1"`) + `]`},
		{"lt on uuid", `[` + f("category.id", "lt", `"`+uuidA+`"`) + `]`},
		{"contains on enum", `[` + f("status", "contains", `"a"`) + `]`},
		{"between on text", `[` + f("sku", "between", `["a","b"]`) + `]`},
		{"lt on bool", `[` + f("has_image", "lt", `true`) + `]`},
		{"op outside Field.Ops", `[` + f("version", "lt", `1`) + `]`},
		// values
		{"text got number", `[` + f("sku", "eq", `1`) + `]`},
		{"text too long", `[` + f("sku", "eq", `"`+strings.Repeat("a", 201)+`"`) + `]`},
		{"text with NUL", `[` + f("sku", "eq", `"a\u0000b"`) + `]`},
		{"enum outside values", `[` + f("status", "eq", `"gone"`) + `]`},
		{"enum in outside values", `[` + f("status", "in", `["draft","gone"]`) + `]`},
		{"uuid no hyphens", `[` + f("category.id", "eq", `"0194060000007000800000000000000"`) + `]`},
		{"uuid 32 hex", `[` + f("category.id", "eq", `"01940600000070008000000000000001"`) + `]`},
		{"uuid urn", `[` + f("category.id", "eq", `"urn:uuid:`+uuidA+`"`) + `]`},
		{"uuid braces", `[` + f("category.id", "eq", `"{`+uuidA+`}"`) + `]`},
		{"uuid number", `[` + f("category.id", "eq", `1`) + `]`},
		{"int float", `[` + f("price", "eq", `1.5`) + `]`},
		{"int exponent", `[` + f("price", "eq", `1e3`) + `]`},
		{"int spaced string", `[` + f("price", "eq", `" 1"`) + `]`},
		{"int plus", `[` + f("price", "eq", `"+1"`) + `]`},
		{"int hex", `[` + f("price", "eq", `"0x1"`) + `]`},
		{"int bool", `[` + f("price", "eq", `true`) + `]`},
		{"money overflow", `[` + f("price", "eq", `9223372036854775808`) + `]`},
		{"int32 overflow", `[` + f("version", "eq", `2147483648`) + `]`},
		{"bool word", `[` + f("has_image", "eq", `"yes"`) + `]`},
		{"bool number", `[` + f("has_image", "eq", `1`) + `]`},
		{"time garbage", `[` + f("created_at", "gt", `"yesterday"`) + `]`},
		{"time year zero", `[` + f("created_at", "gt", `"0000-01-01"`) + `]`},
		{"time number", `[` + f("created_at", "gt", `1`) + `]`},
		{"in empty", `[` + f("sku", "in", `[]`) + `]`},
		{"in not array", `[` + f("sku", "in", `"a"`) + `]`},
		{"in 101 items", `[` + f("price", "in", "["+strings.TrimSuffix(strings.Repeat("1,", 101), ",")+"]") + `]`},
		{"between one item", `[` + f("price", "between", `[1]`) + `]`},
		{"between three items", `[` + f("price", "between", `[1,2,3]`) + `]`},
		{"between reversed", `[` + f("price", "between", `[2,1]`) + `]`},
		{"between time reversed", `[` + f("created_at", "between", `["2026-02-01T00:00:00Z","2026-01-01T00:00:00Z"]`) + `]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(filters(c.json), productResource)
			if failedKey(t, err) != "filters" {
				t.Fatalf("not rejected as filters: %v", err)
			}
		})
	}
}

func TestFilterLimitsAtTheEdge(t *testing.T) {
	a := f("sku", "eq", `"a"`)
	nested := a
	for i := 0; i < 3; i++ {
		nested = `{"operator":"and","value":[` + nested + `]}`
	}
	for name, raw := range map[string]string{
		"depth 3":         "[" + nested + "]",
		"20 conditions":   "[" + strings.TrimSuffix(strings.Repeat(a+",", 20), ",") + "]",
		"200 characters":  `[` + f("sku", "eq", `"`+strings.Repeat("é", 200)+`"`) + `]`,
		"100 in items":    `[` + f("price", "in", "["+strings.TrimSuffix(strings.Repeat("1,", 100), ",")+"]") + `]`,
		"surrounding ws":  " [ ] \n",
		"upper-case uuid": `[` + f("category.id", "eq", `"`+strings.ToUpper(uuidHex)+`"`) + `]`,
	} {
		if len(raw) > maxFiltersBytes {
			t.Fatalf("%s: test input is longer than the limit", name)
		}
		if _, err := Parse(filters(raw), productResource); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestErrorsDoNotEchoInput(t *testing.T) {
	const hostile = "zz_hostile_zz"
	for name, v := range map[string]map[string][]string{
		"field":    filters(`[` + f(hostile, "eq", `"a"`) + `]`),
		"operator": filters(`[` + f("sku", hostile, `"a"`) + `]`),
		"value":    filters(`[` + f("price", "eq", `"`+hostile+`"`) + `]`),
		"enum":     filters(`[` + f("status", "eq", `"`+hostile+`"`) + `]`),
		"sort":     vals("sort", hostile),
		"cursor":   vals("cursor", hostile),
		"ids":      vals("ids", hostile),
		"page":     vals("page", hostile),
		"per_page": vals("per_page", hostile),
	} {
		_, err := Parse(v, productResource)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), hostile) || strings.Contains(failedMessage(err), hostile) {
			t.Errorf("%s: error echoes the input: %v", name, err)
		}
	}
}

func TestErrorMessageNamesAllowlistedFieldAndOperator(t *testing.T) {
	_, err := Parse(filters(`[`+f("price", "contains", `"1"`)+`]`), productResource)
	msg := failedMessage(err)
	if !strings.Contains(msg, "contains") || !strings.Contains(msg, "price") {
		t.Fatalf("message %q should name the operator and the field", msg)
	}
}

func TestSelectAndCount(t *testing.T) {
	q := mustParse(t, vals(
		"page", "2", "per_page", "10", "sort", "-price",
		"filters", `[`+f("sku", "startswith", `"TS"`)+`,`+f("price", "between", `[1,9]`)+`]`))
	base := Cond{SQL: "p.status <> $1 and p.price > $2", Args: []any{"archived", int64(0)}}
	sql, args, _ := q.Select("p.id, p.sku", "products p join categories c on c.id = p.category_id", base)
	want := "select p.id, p.sku from products p join categories c on c.id = p.category_id" +
		" where (p.status <> $1 and p.price > $2) and p.sku ilike $3 escape '\\' and p.price between $4 and $5" +
		" order by p.price desc, p.id desc limit $6 offset $7"
	if sql != want {
		t.Fatalf("select:\n%s\nwant:\n%s", sql, want)
	}
	if fmt.Sprint(args) != "[archived 0 TS% 1 9 10 10]" {
		t.Fatalf("args %v", args)
	}
	sql, args, _ = q.Count("products p", base)
	want = "select count(*) from products p where (p.status <> $1 and p.price > $2)" +
		" and p.sku ilike $3 escape '\\' and p.price between $4 and $5"
	if sql != want || len(args) != 5 {
		t.Fatalf("count:\n%s %v", sql, args)
	}
	// no base, no filters
	sql, args, _ = mustParse(t, vals()).Select("*", "products p", Cond{})
	if sql != "select * from products p order by p.name asc, p.id desc limit $1 offset $2" || len(args) != 2 {
		t.Fatalf("bare: %s %v", sql, args)
	}
	// base only
	sql, _, _ = mustParse(t, vals()).Count("products p", Cond{SQL: "p.x = $1", Args: []any{1}})
	if sql != "select count(*) from products p where p.x = $1" {
		t.Fatalf("base only: %s", sql)
	}
}

func TestSelectCursorAndMany(t *testing.T) {
	base := Cond{SQL: "p.status <> $1", Args: []any{"x"}}
	q := mustParse(t, vals("cursor", EncodeCursor(mustUUID(uuidA)), "per_page", "5"))
	sql, args, _ := q.Select("*", "products p", base)
	if sql != "select * from products p where (p.status <> $1) and p.id < $2 order by p.id desc limit $3" ||
		fmt.Sprint(args) != "[x "+uuidA+" 6]" {
		t.Fatalf("cursor: %s %v", sql, args)
	}
	sql, args, _ = mustParse(t, vals("cursor", "")).Select("*", "products p", Cond{})
	if sql != "select * from products p order by p.id desc limit $1" || fmt.Sprint(args) != "[21]" {
		t.Fatalf("first cursor page: %s %v", sql, args)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("Count in cursor mode did not panic")
		}
	}()
	q.Count("products p", Cond{})
}

func TestSelectMany(t *testing.T) {
	q := mustParse(t, vals("ids", uuidA+","+uuidB))
	sql, args, _ := q.Select("*", "products p", Cond{})
	if sql != "select * from products p where p.id = any($1) order by p.id asc" ||
		!reflect.DeepEqual(args, []any{[]string{uuidA, uuidB}}) {
		t.Fatalf("%s %v", sql, args)
	}
}

func TestValidate(t *testing.T) {
	if err := productResource.Validate(); err != nil {
		t.Fatalf("test resource: %v", err)
	}
	mod := func(fn func(r *Resource)) Resource {
		r := productResource
		r.Fields = map[string]Field{}
		for k, v := range productResource.Fields {
			r.Fields[k] = v
		}
		fn(&r)
		return r
	}
	bad := map[string]Resource{
		"no IDColumn":         mod(func(r *Resource) { r.IDColumn = "" }),
		"empty column":        mod(func(r *Resource) { r.Fields["sku"] = Field{Type: Text} }),
		"no type":             mod(func(r *Resource) { r.Fields["sku"] = Field{Column: "p.sku"} }),
		"unknown type":        mod(func(r *Resource) { r.Fields["sku"] = Field{Column: "p.sku", Type: 99} }),
		"op not for type":     mod(func(r *Resource) { r.Fields["sku"] = Field{Column: "p.sku", Type: Text, Ops: []Operator{OpLt}} }),
		"unknown op":          mod(func(r *Resource) { r.Fields["sku"] = Field{Column: "p.sku", Type: Text, Ops: []Operator{"x"}} }),
		"enum without values": mod(func(r *Resource) { r.Fields["sku"] = Field{Column: "p.sku", Type: Enum} }),
		"values on text":      mod(func(r *Resource) { r.Fields["sku"] = Field{Column: "p.sku", Type: Text, Enum: []string{"a"}} }),
		"default unknown":     mod(func(r *Resource) { r.DefaultSort = []Sort{{Field: "nope"}} }),
		"default unsortable":  mod(func(r *Resource) { r.DefaultSort = []Sort{{Field: "category.id"}} }),
		"default twice":       mod(func(r *Resource) { r.DefaultSort = []Sort{{Field: "name"}, {Field: "name", Desc: true}} }),
		"default too many": mod(func(r *Resource) {
			r.DefaultSort = []Sort{{Field: "name"}, {Field: "sku"}, {Field: "price"}, {Field: "status"}}
		}),
	}
	for name, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
