package listquery

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The grammar every generated statement must match. It is built from the test
// resource's columns and the fixed tokens of the templates, so a client string
// that reached the SQL text would not match.
var (
	reWhere, reOrder, reLimit *regexp.Regexp
	rePlaceholder             = regexp.MustCompile(`\$\d+`)
)

func init() {
	cols := []string{productResource.IDColumn}
	for _, f := range productResource.Fields {
		cols = append(cols, f.Column)
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = regexp.QuoteMeta(c)
	}
	col := "(?:" + strings.Join(quoted, "|") + ")"
	ph := `\$[0-9]+`
	like := `(?:i?like)`
	esc := regexp.QuoteMeta(` escape '\'`)
	leaf := "(?:" + strings.Join([]string{
		col + ` (?:=|<|>|<=|>=) ` + ph,
		col + ` is distinct from ` + ph,
		col + ` = any\(` + ph + `\)`,
		`\(` + col + ` is null or ` + col + ` <> all\(` + ph + `\)\)`,
		col + ` between ` + ph + ` and ` + ph,
		`\(` + col + ` is null or ` + col + ` not between ` + ph + ` and ` + ph + `\)`,
		col + ` is (?:not )?null`,
		col + ` ` + like + ` ` + ph + esc,
		`\(` + col + ` is null or ` + col + ` not ` + like + ` ` + ph + esc + `\)`,
	}, "|") + ")"
	item := leaf
	for depth := 0; depth < maxGroupDepth; depth++ {
		item = "(?:" + leaf + `|\(` + item + `(?: (?:and|or) ` + item + `)*\))`
	}
	reWhere = regexp.MustCompile(`^(?:|where ` + item + `(?: and ` + item + `)*)$`)
	order := col + ` (?:asc|desc)`
	reOrder = regexp.MustCompile(`^order by ` + order + `(?:, ` + order + `)*$`)
	reLimit = regexp.MustCompile(`^(?:|limit ` + ph + `(?: offset ` + ph + `)?)$`)
}

// checkSQL fails when the statements of q are outside the grammar, or when
// their placeholders are not numbered 1..n in order with one argument each.
func checkSQL(t testing.TB, q Query) {
	t.Helper()
	where, wargs := q.whereClause(1)
	limit, largs := q.limitOffset(len(wargs) + 1)
	if !reWhere.MatchString(where) {
		t.Fatalf("where outside the grammar: %q", where)
	}
	if o := q.orderBy(); !reOrder.MatchString(o) {
		t.Fatalf("order by outside the grammar: %q", o)
	}
	if !reLimit.MatchString(limit) {
		t.Fatalf("limit outside the grammar: %q", limit)
	}
	var got []string
	for _, p := range rePlaceholder.FindAllString(where+" "+limit, -1) {
		got = append(got, p)
	}
	var want []string
	for i := 1; i <= len(wargs)+len(largs); i++ {
		want = append(want, "$"+strconv.Itoa(i))
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("placeholders %v for %d arguments: %q %q", got, len(want), where, limit)
	}
}
