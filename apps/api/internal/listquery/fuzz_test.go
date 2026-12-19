package listquery

import (
	"net/url"
	"testing"
)

// FuzzParse feeds arbitrary parameter strings to Parse. It must never panic,
// and whatever it accepts must build SQL inside the grammar.
func FuzzParse(f *testing.F) {
	a := `{"field":"sku","operator":"eq","value":"a"}`
	for _, s := range []struct{ filters, sort, page, perPage, cursor, ids string }{
		{`[` + a + `]`, "-created_at,name", "2", "10", "", ""},
		{`[{"operator":"or","value":[` + a + `,{"operator":"and","value":[` + a + `]}]}]`, "", "", "", "", ""},
		{`[{"field":"price","operator":"between","value":[1,2]}]`, "price", "1", "100", "", ""},
		{`[{"field":"name","operator":"ncontains","value":"50%_\\"}]`, "", "", "", "", ""},
		{`[{"field":"status","operator":"in","value":["draft"]}]`, "", "", "", "", ""},
		{`[{"field":"image_upload_id","operator":"null"}]`, "", "", "", "", ""},
		{`[{"field":"created_at","operator":"gte","value":"2026-12-17T00:00:00Z"}]`, "", "", "", "", ""},
		{``, "", "", "5", EncodeCursor(mustUUID(uuidA)), ""},
		{``, "", "", "", "", uuidA + "," + uuidB},
		{`[]`, "name,-sku,price", "5001", "20", "", ""},
	} {
		f.Add(s.filters, s.sort, s.page, s.perPage, s.cursor, s.ids, uint8(0x3f))
	}
	f.Fuzz(func(t *testing.T, filtersV, sortV, page, perPage, cursor, ids string, mask uint8) {
		v := url.Values{}
		for i, p := range []struct{ k, v string }{
			{"filters", filtersV}, {"sort", sortV}, {"page", page},
			{"per_page", perPage}, {"cursor", cursor}, {"ids", ids},
		} {
			if mask&(1<<i) != 0 {
				v.Set(p.k, p.v)
			}
		}
		q, err := Parse(v, productResource)
		if err != nil {
			return
		}
		checkSQL(t, q)
		if q.Mode != ModeCursor {
			if sql, args, _ := q.Count("products p", Cond{SQL: "p.x = $1", Args: []any{1}}); sql == "" || len(args) < 1 {
				t.Fatalf("count: %q %v", sql, args)
			}
		}
	})
}
