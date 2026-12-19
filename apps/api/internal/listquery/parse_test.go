package listquery

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseModes(t *testing.T) {
	q := mustParse(t, vals())
	if q.Mode != ModePage || q.Page != 1 || q.PerPage != 20 {
		t.Fatalf("defaults: %+v", q)
	}
	q = mustParse(t, vals("page", "3", "per_page", "50"))
	if q.Page != 3 || q.PerPage != 50 {
		t.Fatalf("page: %+v", q)
	}
	q = mustParse(t, vals("cursor", ""))
	if q.Mode != ModeCursor || q.PerPage != 20 || q.hasCursor {
		t.Fatalf("first cursor page: %+v", q)
	}
	q = mustParse(t, vals("ids", uuidA+","+uuidB+","+uuidA))
	if q.Mode != ModeMany || len(q.ids) != 2 {
		t.Fatalf("many: %+v", q)
	}
}

func TestParseErrors(t *testing.T) {
	long := strings.Repeat("a", 129)
	manyIDs := make([]string, 101)
	for i := range manyIDs {
		manyIDs[i] = fmt.Sprintf("01940600-0000-7000-8000-%012d", i)
	}
	cursor := EncodeCursor(mustUUID(uuidA))
	cases := []struct {
		name string
		v    map[string][]string
		key  string
	}{
		{"page zero", vals("page", "0"), "page"},
		{"page negative", vals("page", "-1"), "page"},
		{"page text", vals("page", "x"), "page"},
		{"page empty", vals("page", ""), "page"},
		{"page plus", vals("page", "+1"), "page"},
		{"page huge", vals("page", "99999999999999999999"), "page"},
		{"page twice", map[string][]string{"page": {"1", "2"}}, "page"},
		{"per_page zero", vals("per_page", "0"), "per_page"},
		{"per_page 101", vals("per_page", "101"), "per_page"},
		{"per_page text", vals("per_page", "1.5"), "per_page"},
		{"offset over limit", vals("page", "5002", "per_page", "20"), "page"},
		{"offset at limit ok", vals("page", "5001", "per_page", "20"), ""},
		{"per_page 100 ok", vals("per_page", "100"), ""},
		{"sort unknown", vals("sort", "nope"), "sort"},
		{"sort empty", vals("sort", ""), "sort"},
		{"sort empty key", vals("sort", "name,"), "sort"},
		{"sort not sortable", vals("sort", "category.id"), "sort"},
		{"sort duplicate", vals("sort", "name,-name"), "sort"},
		{"sort four keys", vals("sort", "name,sku,price,status"), "sort"},
		{"sort three keys ok", vals("sort", "-name,sku,price"), ""},
		{"sort double minus", vals("sort", "--name"), "sort"},
		{"cursor garbage", vals("cursor", "!!!"), "cursor"},
		{"cursor not json", vals("cursor", "aGVsbG8"), "cursor"},
		{"cursor too long", vals("cursor", long), "cursor"},
		{"cursor ok", vals("cursor", cursor), ""},
		{"cursor with sort", vals("cursor", "", "sort", "name"), "sort"},
		{"cursor with page", vals("cursor", "", "page", "1"), "page"},
		{"cursor per_page zero", vals("cursor", "", "per_page", "0"), "per_page"},
		{"ids empty", vals("ids", ""), "ids"},
		{"ids bad", vals("ids", "x"), "ids"},
		{"ids trailing comma", vals("ids", uuidA+","), "ids"},
		{"ids 101", vals("ids", strings.Join(manyIDs, ",")), "ids"},
		{"ids 100 ok", vals("ids", strings.Join(manyIDs[:100], ",")), ""},
		{"ids with page", vals("ids", uuidA, "page", "1"), "page"},
		{"ids with filters", vals("ids", uuidA, "filters", "[]"), "filters"},
		{"ids with per_page", vals("ids", uuidA, "per_page", "5"), "per_page"},
		{"ids with cursor", vals("ids", uuidA, "cursor", ""), "cursor"},
		{"ids urn uuid", vals("ids", "urn:uuid:"+uuidA), "ids"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(c.v, productResource)
			if got := failedKey(t, err); got != c.key {
				t.Fatalf("failed key %q, want %q (%v)", got, c.key, err)
			}
		})
	}
}

func TestParseModeNeedsAllow(t *testing.T) {
	r := productResource
	r.AllowCursor = false
	if _, err := Parse(vals("cursor", ""), r); failedKey(t, err) != "cursor" {
		t.Fatalf("cursor without AllowCursor: %v", err)
	}
	r = productResource
	r.AllowPage = false
	if _, err := Parse(vals(), r); failedKey(t, err) != "cursor" {
		t.Fatalf("page without AllowPage: %v", err)
	}
	if _, err := Parse(vals("ids", uuidA), r); err != nil {
		t.Fatalf("many needs neither: %v", err)
	}
}

func TestUnknownParametersAreLeftAlone(t *testing.T) {
	mustParse(t, vals("resource", "orders", "record_id", "x"))
}

func TestSortOrder(t *testing.T) {
	cases := []struct {
		v    string
		want string
	}{
		{"", "order by p.name asc, p.id desc"}, // default sort, then id desc
		{"-created_at,name", "order by p.created_at desc, p.name asc, p.id desc"},
		{"name", "order by p.name asc, p.id asc"}, // id follows the first key
		{"price,-name", "order by p.price asc, p.name desc, p.id asc"},
	}
	for _, c := range cases {
		v := vals()
		if c.v != "" {
			v = vals("sort", c.v)
		}
		if got := mustParse(t, v).orderBy(); got != c.want {
			t.Errorf("sort %q: %s, want %s", c.v, got, c.want)
		}
	}
	r := productResource
	r.DefaultSort = nil
	q, _ := Parse(vals(), r)
	if got := q.orderBy(); got != "order by p.id desc" {
		t.Errorf("no default sort: %s", got)
	}
	if got := mustParse(t, vals("cursor", "")).orderBy(); got != "order by p.id desc" {
		t.Errorf("cursor order: %s", got)
	}
	if got := mustParse(t, vals("ids", uuidA)).orderBy(); got != "order by p.id asc" {
		t.Errorf("many order: %s", got)
	}
}

func TestSortByIDColumnIsNotRepeated(t *testing.T) {
	r := productResource
	r.Fields = map[string]Field{"id": {Column: "p.id", Type: UUID, Sortable: true}}
	r.DefaultSort = nil
	q, err := Parse(vals("sort", "-id"), r)
	if err != nil {
		t.Fatal(err)
	}
	if got := q.orderBy(); got != "order by p.id desc" {
		t.Fatalf("%s", got)
	}
}

func TestLimitOffset(t *testing.T) {
	sql, args := mustParse(t, vals("page", "3", "per_page", "10")).limitOffset(4)
	if sql != "limit $4 offset $5" || fmt.Sprint(args) != "[10 20]" {
		t.Fatalf("%s %v", sql, args)
	}
	sql, args = mustParse(t, vals("cursor", "", "per_page", "10")).limitOffset(1)
	if sql != "limit $1" || fmt.Sprint(args) != "[11]" { // per_page + 1
		t.Fatalf("%s %v", sql, args)
	}
	if sql, args = mustParse(t, vals("ids", uuidA)).limitOffset(1); sql != "" || args != nil {
		t.Fatalf("many: %s %v", sql, args)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	id := mustUUID(uuidA)
	got, ok := decodeCursor(EncodeCursor(id))
	if !ok || got != id {
		t.Fatalf("round trip: %v %v", got, ok)
	}
	q := mustParse(t, vals("cursor", EncodeCursor(id)))
	where, args := q.whereClause(1)
	if where != "where p.id < $1" || fmt.Sprint(args) != "["+uuidA+"]" {
		t.Fatalf("%s %v", where, args)
	}
}

func TestTamperedCursors(t *testing.T) {
	good := EncodeCursor(mustUUID(uuidA))
	for name, c := range map[string]string{
		"padded":        good + "=",
		"flipped":       good[:len(good)-1] + "A",
		"truncated":     good[:len(good)-4],
		"other key":     b64(`{"x":"` + uuidA + `"}`),
		"extra key":     b64(`{"id":"` + uuidA + `","x":1}`),
		"not a uuid":    b64(`{"id":"1"}`),
		"urn uuid":      b64(`{"id":"urn:uuid:` + uuidA + `"}`),
		"upper case":    b64(`{"id":"` + strings.ToUpper(uuidHex) + `"}`),
		"spaced json":   b64(`{ "id": "` + uuidA + `" }`),
		"trailing data": b64(`{"id":"` + uuidA + `"}x`),
		"number id":     b64(`{"id":1}`),
		"null":          b64(`null`),
		"standard b64":  strings.NewReplacer("-", "+", "_", "/").Replace(good) + "==",
	} {
		if _, ok := decodeCursor(c); ok {
			t.Errorf("%s: cursor accepted", name)
		}
		if _, err := Parse(vals("cursor", c), productResource); failedKey(t, err) != "cursor" {
			t.Errorf("%s: Parse did not fail on cursor: %v", name, err)
		}
	}
}

func TestPage(t *testing.T) {
	ids := []string{uuidA, uuidB, "01940600-0000-7000-8000-000000000003"}
	id := func(s string) _uuid { return mustUUID(s) }
	data, next := Page(ids, 2, id)
	if len(data) != 2 || next != EncodeCursor(mustUUID(uuidB)) {
		t.Fatalf("with extra row: %v %q", data, next)
	}
	data, next = Page(ids[:2], 2, id)
	if len(data) != 2 || next != "" {
		t.Fatalf("exact fit: %v %q", data, next)
	}
	data, next = Page(nil, 2, id)
	if len(data) != 0 || next != "" {
		t.Fatalf("empty: %v %q", data, next)
	}
}
