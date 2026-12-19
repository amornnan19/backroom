package listquery

import (
	"strconv"
	"strings"
	"testing"
)

var hostile = []string{
	`'`, `''`, `"`, `;`, `;--`, `--`, `/*`, `*/`, `$1`, `$`, `\`, `\\`, `%`, `_`, "\x00",
	`" or 1=1--`, `") or 1=1--`, `') or 1=1--`, `'; drop table products; --`,
	"’", "ʼ", "＇", "“", "\n", "\r\n", " ", "\t",
	`p.sku`, `p.id`, `sku; select 1`, `1 or 1=1`, `name desc; --`, `$1; select`,
	strings.Repeat("a", 10000), strings.Repeat("'", 500),
}

// Names the client controls are looked up in the allowlist, so a hostile one
// is rejected before any SQL exists.
func TestHostileNamesAreRejected(t *testing.T) {
	for i, h := range hostile {
		for name, v := range map[string]map[string][]string{
			"field":         filters(`[` + f(h, "eq", `"a"`) + `]`),
			"field (json)":  filters(`[{"field":` + strconv.Quote(h) + `,"operator":"eq","value":"a"}]`),
			"operator":      filters(`[{"field":"sku","operator":` + strconv.Quote(h) + `,"value":"a"}]`),
			"group op":      filters(`[{"operator":` + strconv.Quote(h) + `,"value":[` + f("sku", "eq", `"a"`) + `]}]`),
			"sort":          vals("sort", h),
			"sort minus":    vals("sort", "-"+h),
			"sort second":   vals("sort", "name,"+h),
			"cursor":        vals("cursor", h),
			"ids":           vals("ids", h),
			"ids second":    vals("ids", uuidA+","+h),
			"page":          vals("page", h),
			"per_page":      vals("per_page", h),
			"filters":       filters(h),
			"filters in []": filters(`[` + h + `]`),
		} {
			if name == "filters in []" && strings.TrimSpace(h) == "" {
				continue // "[ ]" is an empty array, which is valid
			}
			q, err := Parse(v, productResource)
			if err == nil {
				t.Errorf("hostile #%d as %s accepted: %s", i, name, q.orderBy())
			}
		}
	}
}

// A hostile value never changes the SQL: it is identical to the SQL for a
// harmless value, and the value reaches PostgreSQL only as an argument.
func TestHostileValuesStayInArguments(t *testing.T) {
	for _, op := range []Operator{OpEq, OpEqs, OpNe, OpNes, OpContains, OpNcontains, OpContainss,
		OpNcontainss, OpStartswith, OpNstartswith, OpStartswiths, OpNstartswiths,
		OpEndswith, OpNendswith, OpEndswiths, OpNendswiths} {
		base := mustParse(t, filters(`[`+f("name", string(op), `"x"`)+`]`))
		baseSQL, _ := base.whereClause(1)
		for i, h := range hostile {
			if strings.ContainsRune(h, 0) || len(h) > 200 {
				continue // rejected by the value rules, see TestFilterErrors
			}
			q, err := Parse(filters(`[`+f("name", string(op), strconv.Quote(h))+`]`), productResource)
			if err != nil {
				t.Errorf("%s hostile #%d: %v", op, i, err)
				continue
			}
			sql, args := q.whereClause(1)
			if sql != baseSQL {
				t.Errorf("%s hostile #%d changed the SQL: %q", op, i, sql)
			}
			if len(args) != 1 || !strings.Contains(args[0].(string), likeEscaper.Replace(h)) && args[0] != h {
				t.Errorf("%s hostile #%d is not in the arguments: %#v", op, i, args)
			}
			checkSQL(t, q)
		}
	}
	// list values and enum/text in
	for i, h := range hostile {
		if strings.ContainsRune(h, 0) || len(h) > 200 {
			continue
		}
		q, err := Parse(filters(`[`+f("sku", "in", `[`+strconv.Quote(h)+`]`)+`]`), productResource)
		if err != nil {
			t.Fatalf("in hostile #%d: %v", i, err)
		}
		sql, args := q.whereClause(1)
		if sql != "where p.sku = any($1)" || args[0].([]string)[0] != h {
			t.Errorf("in hostile #%d: %q %v", i, sql, args)
		}
	}
}

// The values rules reject what PostgreSQL could not take, with a 422 rather
// than a 500 later.
func TestHostileValueLimits(t *testing.T) {
	for name, v := range map[string]string{
		"NUL":  `"a\u0000"`,
		"long": strconv.Quote(strings.Repeat("a", 201)),
	} {
		if _, err := Parse(filters(`[`+f("name", "eq", v)+`]`), productResource); failedKey(t, err) != "filters" {
			t.Errorf("%s: %v", name, err)
		}
	}
}
