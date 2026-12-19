package tenant_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/tenant"
)

// This file reads the sqlc query files and fails for a statement on a table in
// tenant.Tables that is not limited to a branch. It is a parser of this
// project's query style, not of SQL: it removes comments, blanks string
// literals, splits the statement into parenthesised levels and clauses, and
// applies these rules, failing closed.
//
//   - Every tenant table in a statement, under each alias it appears with,
//     needs its own predicate `<alias>.branch_id = <parameter>` (or `= <an
//     already scoped alias>.branch_id`), as a top-level `and` term of a `where`
//     or an inner `join ... on` of the level that introduces the table. A
//     predicate in a select list, in a left, right or full join's `on`, in a
//     subquery of another level or on another table does not count. An
//     unqualified `branch_id = $n` counts only when the statement names exactly
//     one tenant table, once. A top-level `or` in a `where` or `on` of a level
//     that has a tenant table is refused.
//   - An insert satisfies its target table with `branch_id` in its column list;
//     every other tenant table in it (an `insert ... select` source, a
//     subquery) still needs a predicate.
//   - A child table (see children) is satisfied by a join or an
//     `exists (select ... where parent.id = child.fk and parent.branch_id = $n)`
//     that correlates its foreign key to a parent which is scoped.
//
// Anything the rules cannot decide fails with "too complex": a union,
// intersect or except, an insert into a child table, a second `;`, a tenant
// table named where the parser did not place it, unbalanced parentheses, a
// statement without a `-- name: X :kind` line. The fix is to add the query
// name to exempt with the reason it is safe.

// children are the tenant-scoped tables that have no branch_id of their own:
// the parent table and the foreign key to the parent's id.
var children = map[string][2]string{
	"purchase_order_items": {"purchase_orders", "purchase_order_id"},
	"order_items":          {"orders", "order_id"},
}

// exempt names the sqlc queries that touch a tenant-scoped table without a
// branch predicate, or that are too complex for the rules, each with the
// reason. There are none: the queries so far need neither.
var exempt = map[string]string{}

var (
	nameLine = regexp.MustCompile(`(?m)^--[ \t]*name:[ \t]*(\w+)[ \t]+:\w+[ \t]*$`)
	// A line that looks like a name line but is not a well-formed one.
	looseName = regexp.MustCompile(`(?mi)^[ \t]*(--|/\*)[ \t]*name[ \t]*:`)
)

// clean returns sql lower-cased with comments removed and string literals and
// dollar-quoted bodies blanked; a quoted identifier loses its quotes.
func clean(sql string) string {
	var b strings.Builder
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case strings.HasPrefix(sql[i:], "--"):
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case strings.HasPrefix(sql[i:], "/*"):
			depth := 0
			for i < len(sql) {
				if strings.HasPrefix(sql[i:], "/*") {
					depth++
					i += 2
				} else if strings.HasPrefix(sql[i:], "*/") {
					depth--
					i += 2
					if depth == 0 {
						break
					}
				} else {
					i++
				}
			}
			b.WriteByte(' ')
		case c == '\'':
			for i++; i < len(sql); i++ {
				if sql[i] == '\'' {
					if i+1 < len(sql) && sql[i+1] == '\'' {
						i++
						continue
					}
					break
				}
			}
			i++
			b.WriteString("''")
		case c == '"':
			i++
			for i < len(sql) && sql[i] != '"' {
				b.WriteByte(sql[i])
				i++
			}
			i++
		case c == '$' && i+1 < len(sql) && (sql[i+1] == '$' || sql[i+1] == '_' || sql[i+1] >= 'a' && sql[i+1] <= 'z' || sql[i+1] >= 'A' && sql[i+1] <= 'Z'):
			end := strings.IndexByte(sql[i+1:], '$')
			if end < 0 {
				b.WriteByte(c)
				i++
				break
			}
			tag := sql[i : i+end+2]
			if j := strings.Index(sql[i+len(tag):], tag); j >= 0 {
				i += len(tag) + j + len(tag)
			} else {
				i = len(sql)
			}
			b.WriteString("''")
		default:
			b.WriteByte(c)
			i++
		}
	}
	return strings.ToLower(b.String())
}

// node is a token (kind 'w' word, 'p' parameter, 'o' operator or punctuation)
// or, with kind 'g', a parenthesised group of nodes.
type node struct {
	kind byte
	s    string
	kids []*node
}

func (n *node) is(s string) bool { return n != nil && n.kind != 'g' && n.s == s }
func (n *node) word() bool       { return n != nil && n.kind == 'w' }

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

// tokens splits cleaned SQL into a flat token list, "(" and ")" included.
func tokens(sql string) []*node {
	var out []*node
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '$' && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9':
			j := i + 1
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				j++
			}
			out = append(out, &node{kind: 'p', s: sql[i:j]})
			i = j
		case c == '@' && i+1 < len(sql) && isIdent(sql[i+1]):
			j := i + 1
			for j < len(sql) && isIdent(sql[j]) {
				j++
			}
			out = append(out, &node{kind: 'p', s: sql[i:j]})
			i = j
		case isIdent(c):
			j := i
			for j < len(sql) && (isIdent(sql[j]) || sql[j] == '$') {
				j++
			}
			w := sql[i:j]
			if w == "sqlc" && (strings.HasPrefix(sql[j:], ".arg(") || strings.HasPrefix(sql[j:], ".narg(")) {
				if k := strings.IndexByte(sql[j:], ')'); k >= 0 {
					out = append(out, &node{kind: 'p', s: sql[i : j+k+1]})
					i = j + k + 1
					continue
				}
			}
			out = append(out, &node{kind: 'w', s: w})
			i = j
		case strings.IndexByte("=<>!+-*/%|&^~:#?", c) >= 0:
			j := i
			for j < len(sql) && strings.IndexByte("=<>!+-*/%|&^~:#?", sql[j]) >= 0 {
				j++
			}
			out = append(out, &node{kind: 'o', s: sql[i:j]})
			i = j
		default:
			out = append(out, &node{kind: 'o', s: string(c)})
			i++
		}
	}
	return out
}

// tree nests the tokens by parentheses; ok is false when they do not balance.
func tree(flat []*node) (top []*node, ok bool) {
	stack := [][]*node{nil}
	for _, n := range flat {
		switch {
		case n.is("(") && n.kind == 'o':
			stack = append(stack, nil)
		case n.is(")") && n.kind == 'o':
			if len(stack) < 2 {
				return nil, false
			}
			kids := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			stack[len(stack)-1] = append(stack[len(stack)-1], &node{kind: 'g', kids: kids})
		default:
			stack[len(stack)-1] = append(stack[len(stack)-1], n)
		}
	}
	if len(stack) != 1 {
		return nil, false
	}
	return stack[0], true
}

// region is a run of nodes of one level that follows one clause keyword.
type region struct {
	kind  string // from, update, into, where, on, other
	inner bool   // an on of an inner or cross join
	nodes []*node
}

type intro struct {
	alias, table string
	target       bool // the table of an insert
	branchColumn bool // the insert lists branch_id
}

// checker holds what one statement's levels report.
type checker struct {
	mentions, introduced int // tenant table names in the statement, and placed ones
	singleTable          bool
	bad                  []string
}

func (c *checker) fail(reason string) { c.bad = append(c.bad, reason) }

// level analyses the nodes of one parenthesis level. outer maps the aliases of
// child tables of the enclosing level to their table, so an `exists` subquery
// can scope them; the aliases it satisfied are returned.
func (c *checker) level(nodes []*node, outer map[string]string) map[string]bool {
	var regions []*region
	cur := &region{kind: "other"}
	regions = append(regions, cur)
	start := func(kind string) {
		cur = &region{kind: kind}
		regions = append(regions, cur)
	}
	outerJoin, afterDo := false, false
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		var next *node
		if i+1 < len(nodes) {
			next = nodes[i+1]
		}
		if !n.word() {
			cur.nodes = append(cur.nodes, n)
			continue
		}
		switch n.s {
		case "from":
			start("from")
		case "join":
			start("from")
			cur.inner = !outerJoin
			outerJoin = false
		case "left", "right", "full":
			outerJoin = true
			start("other")
		case "inner", "cross", "natural", "outer":
			start("other")
		case "on":
			switch {
			case next.is("conflict"):
				i++
				start("other")
			case i > 0 && nodes[i-1].is("distinct"):
				cur.nodes = append(cur.nodes, n) // select distinct on (...)
			default:
				joinInner := false
				for j := len(regions) - 1; j >= 0; j-- {
					if regions[j].kind == "from" {
						joinInner = regions[j].inner
						break
					}
				}
				start("on")
				cur.inner = joinInner
			}
		case "where":
			if afterDo {
				start("other") // the where of an on conflict do update
			} else {
				start("where")
			}
		case "update":
			if afterDo {
				start("other")
			} else {
				start("update")
			}
		case "into":
			start("into")
		case "using":
			if next != nil && next.kind == 'g' {
				start("other")
			} else {
				start("from")
			}
		case "do":
			afterDo = true
			start("other")
		case "for":
			start("other")
			for i+1 < len(nodes) && nodes[i+1].word() && slices.Contains([]string{"no", "key", "update", "share"}, nodes[i+1].s) {
				i++
			}
		case "union", "intersect", "except":
			c.fail("too complex: " + n.s)
			cur.nodes = append(cur.nodes, n)
		case "select", "set", "values", "group", "order", "having", "limit", "offset", "returning", "window", "with", "insert", "delete", "fetch":
			start("other")
		default:
			cur.nodes = append(cur.nodes, n)
		}
	}

	// Tables this level introduces.
	var intros []intro
	for _, r := range regions {
		if r.kind != "from" && r.kind != "update" && r.kind != "into" {
			continue
		}
		items := [][]*node{r.nodes}
		if r.kind == "from" {
			items = nil
			var item []*node
			for _, n := range r.nodes {
				if n.is(",") && n.kind == 'o' {
					items = append(items, item)
					item = nil
					continue
				}
				item = append(item, n)
			}
			items = append(items, item)
		}
		for _, it := range items {
			for len(it) > 0 && it[0].is("lateral") {
				it = it[1:]
			}
			if len(it) == 0 || !it[0].word() {
				continue // a derived table: its own level is analysed below
			}
			name, rest := it[0].s, it[1:]
			if len(rest) >= 2 && rest[0].is(".") {
				name, rest = rest[1].s, rest[2:]
			}
			if !slices.Contains(tenant.Tables, name) {
				continue
			}
			if len(rest) > 0 && rest[0].kind == 'g' && r.kind != "into" {
				continue // a function call
			}
			in := intro{alias: name, table: name, target: r.kind == "into"}
			if in.target {
				for _, n := range rest {
					if n.kind == 'g' {
						for _, k := range n.kids {
							if k.is("branch_id") {
								in.branchColumn = true
							}
						}
						break
					}
				}
			}
			if len(rest) > 0 && rest[0].is("as") && len(rest) > 1 && rest[1].word() {
				in.alias = rest[1].s
			} else if len(rest) > 0 && rest[0].word() {
				in.alias = rest[0].s
			}
			intros = append(intros, in)
		}
	}
	c.introduced += len(intros)
	tenantHere := len(intros) > 0

	// The terms that may carry a predicate.
	var terms [][]*node
	for _, r := range regions {
		if r.kind != "where" && r.kind != "on" {
			continue
		}
		if tenantHere && slices.ContainsFunc(r.nodes, func(n *node) bool { return n.is("or") }) {
			c.fail("too complex: a top-level or")
		}
		if r.kind == "on" && !r.inner {
			continue
		}
		var term []*node
		for _, n := range r.nodes {
			if n.is("and") {
				terms = append(terms, term)
				term = nil
				continue
			}
			term = append(term, n)
		}
		terms = append(terms, term)
	}

	// Subqueries. Those that are an `exists` term are told which child tables
	// of this level they may scope.
	children2 := map[string]string{}
	for _, in := range intros {
		if _, ok := children[in.table]; ok {
			children2[in.alias] = in.table
		}
	}
	satisfied := map[string]bool{}
	done := map[*node]bool{}
	for _, t := range terms {
		if len(t) == 2 && t[0].is("exists") && t[1].kind == 'g' {
			done[t[1]] = true
			for a := range c.level(t[1].kids, children2) {
				satisfied[a] = true
			}
		}
	}
	for _, n := range nodes {
		if n.kind == 'g' && !done[n] {
			c.level(n.kids, nil)
		}
	}

	// Branch predicates, until no alias is newly scoped.
	scoped := map[string]bool{}
	table := map[string]string{}
	for _, in := range intros {
		table[in.alias] = in.table
	}
	for changed := true; changed; {
		changed = false
		for _, t := range terms {
			qual, rhs, ok := branchTerm(t)
			if !ok {
				continue
			}
			var alias string
			switch {
			case qual != "":
				alias = qual
			case c.singleTable && len(intros) == 1:
				alias = intros[0].alias
			}
			tbl, known := table[alias]
			if !known || scoped[alias] || tbl == "" {
				continue
			}
			if _, child := children[tbl]; child {
				continue
			}
			if rhs == "" || scoped[rhs] {
				scoped[alias] = true
				changed = true
			}
		}
	}

	// Child tables: correlated to a scoped parent of this level or, through
	// an exists subquery, of the level below.
	for _, t := range terms {
		x, y, ok := correlation(t)
		if !ok {
			continue
		}
		for _, p := range [][2][2]string{{x, y}, {y, x}} {
			parent, child := p[0], p[1]
			if parent[1] != "id" || table[parent[0]] == "" || !scoped[parent[0]] {
				continue
			}
			ct, here := children2[child[0]]
			if !here {
				if _, own := table[child[0]]; !own {
					ct, here = outer[child[0]]
				}
			}
			if here && table[parent[0]] == children[ct][0] && child[1] == children[ct][1] {
				satisfied[child[0]] = true
			}
		}
	}

	for _, in := range intros {
		_, child := children[in.table]
		var ok bool
		switch {
		case child && in.target:
			c.fail("too complex: an insert into " + in.table)
			continue
		case child:
			ok = satisfied[in.alias]
		case in.target:
			ok = in.branchColumn
		default:
			ok = scoped[in.alias]
		}
		if !ok {
			c.fail(in.table)
		}
	}
	return satisfied
}

// branchTerm reads `[q.]branch_id = <param>[::type]` or `= <q.>branch_id`.
func branchTerm(t []*node) (qual, rhs string, ok bool) {
	if len(t) >= 3 && t[0].word() && t[1].is(".") && t[2].is("branch_id") {
		qual, t = t[0].s, t[3:]
	} else if len(t) >= 1 && t[0].is("branch_id") && t[0].word() {
		t = t[1:]
	} else {
		return "", "", false
	}
	if len(t) < 2 || !t[0].is("=") || t[0].kind != 'o' {
		return "", "", false
	}
	t = t[1:]
	switch {
	case len(t) == 1 && t[0].kind == 'p':
		return qual, "", true
	case len(t) == 3 && t[0].kind == 'p' && t[1].is("::") && t[2].word():
		return qual, "", true
	case len(t) == 3 && t[0].word() && t[1].is(".") && t[2].is("branch_id"):
		return qual, t[0].s, true
	}
	return "", "", false
}

// correlation reads `a.c1 = b.c2` and returns {a, c1} and {b, c2}.
func correlation(t []*node) (x, y [2]string, ok bool) {
	if len(t) != 7 || !t[0].word() || !t[1].is(".") || !t[2].word() || !t[3].is("=") ||
		!t[4].word() || !t[5].is(".") || !t[6].word() {
		return x, y, false
	}
	return [2]string{t[0].s, t[2].s}, [2]string{t[4].s, t[6].s}, true
}

// check returns why the statement is not provably limited to a branch, or "".
func check(sql string) string {
	flat := tokens(clean(sql))
	mentions := 0
	for i, n := range flat {
		if n.word() && slices.Contains(tenant.Tables, n.s) &&
			!(i > 0 && flat[i-1].is(".")) && !(i+1 < len(flat) && flat[i+1].is(".")) {
			mentions++
		}
	}
	if mentions == 0 {
		return ""
	}
	for len(flat) > 0 && flat[len(flat)-1].is(";") {
		flat = flat[:len(flat)-1]
	}
	if slices.ContainsFunc(flat, func(n *node) bool { return n.is(";") && n.kind == 'o' }) {
		return "too complex: more than one statement"
	}
	top, ok := tree(flat)
	if !ok {
		return "too complex: unbalanced parentheses"
	}
	c := &checker{mentions: mentions, singleTable: mentions == 1}
	c.level(top, nil)
	if c.introduced != mentions {
		c.fail("too complex: a tenant table it cannot place")
	}
	if len(c.bad) == 0 {
		return ""
	}
	return c.bad[0]
}

type violation struct{ name, reason string }

func (v violation) String() string { return v.name + " (" + v.reason + ")" }

// statements splits a query file at its `-- name:` lines. The text before the
// first one, and a name line that is not well formed, are attributed to "?".
func findViolations(file string, allow map[string]string) []violation {
	var bad []violation
	locs := nameLine.FindAllStringSubmatchIndex(file, -1)
	preamble := file
	if len(locs) > 0 {
		preamble = file[:locs[0][0]]
	}
	if strings.TrimSpace(clean(preamble)) != "" {
		bad = append(bad, violation{"?", "too complex: SQL before the first -- name: line"})
	}
	strict := len(locs)
	if n := len(looseName.FindAllString(file, -1)); n != strict {
		bad = append(bad, violation{"?", "too complex: a name line it cannot read"})
	}
	for i, loc := range locs {
		end := len(file)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		name := file[loc[2]:loc[3]]
		if _, ok := allow[name]; ok {
			continue
		}
		if why := check(file[loc[1]:end]); why != "" {
			bad = append(bad, violation{name, why})
		}
	}
	return bad
}

func violations(file string, allow map[string]string) []string {
	var out []string
	for _, v := range findViolations(file, allow) {
		out = append(out, v.String())
	}
	return out
}

func TestQueriesAreScoped(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no query files found: %v", err)
	}
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range violations(string(b), exempt) {
			t.Errorf("%s: %s is not limited to a branch; if the rules cannot decide it, add the query to exempt with a reason", filepath.Base(name), v)
		}
	}
	for name, reason := range exempt {
		if reason == "" {
			t.Errorf("%s is exempt without a reason", name)
		}
	}
}

func TestScopedTableList(t *testing.T) {
	for _, table := range []string{"stock_levels", "stock_movements", "purchase_orders", "purchase_order_items", "orders", "order_items", "document_counters"} {
		if !slices.Contains(tenant.Tables, table) {
			t.Errorf("%s is not in tenant.Tables", table)
		}
	}
}

// fixtures: bad lists the names of the statements that must be refused.
func TestQueryFixtures(t *testing.T) {
	cases := []struct {
		name  string
		sql   string
		allow map[string]string
		bad   []string
	}{
		// Statements that are limited to a branch.
		{"select with branch", "-- name: GetOrder :one\nselect * from orders where id = $1 and branch_id = $2;", nil, nil},
		{"qualified predicate", "-- name: GetOrder :one\nselect o.* from orders o where o.id = $1 and o.branch_id = sqlc.arg(branch_id);", nil, nil},
		{"param with a cast", "-- name: GetOrder :one\nselect o.* from orders o where o.branch_id = $1::uuid and o.id = $2;", nil, nil},
		{"insert with the column", "-- name: AddOrder :one\ninsert into orders (id, branch_id, total)\nvalues ($1, $2, $3);", nil, nil},
		{"update with branch", "-- name: Bump :exec\nupdate stock_levels set on_hand = on_hand + 1 where variant_id = $1 and branch_id = $2;", nil, nil},
		{"counter upsert", "-- name: NextNumber :one\ninsert into document_counters (branch_id, kind, period, last_value) values ($1, $2, $3, 1)\non conflict (branch_id, kind, period) do update set last_value = document_counters.last_value + 1;", nil, nil},
		{"insert select that scopes its source", "-- name: Copy :exec\ninsert into stock_movements (id, branch_id, variant_id) select $1, sl.branch_id, sl.variant_id from stock_levels sl where sl.id = $2 and sl.branch_id = $3;", nil, nil},
		{"child joined to a scoped parent", "-- name: Items :many\nselect i.* from order_items i join orders o on o.id = i.order_id where o.id = $1 and o.branch_id = $2;", nil, nil},
		{"child joined with the predicate in on", "-- name: Items :many\nselect i.* from order_items i join orders o on o.id = i.order_id and o.branch_id = $2 where o.id = $1;", nil, nil},
		{"po child joined to a scoped parent", "-- name: PoItems :many\nselect i.* from purchase_order_items i join purchase_orders o on o.id = i.purchase_order_id where o.id = $1 and o.branch_id = $2;", nil, nil},
		{"child with a correct exists", "-- name: Drop :exec\ndelete from order_items oi where oi.id = $1 and exists (select 1 from orders o where o.id = oi.order_id and o.branch_id = $2);", nil, nil},
		{"two tenant tables, each scoped", "-- name: Both :many\nselect * from orders o join stock_levels sl on sl.branch_id = o.branch_id where o.branch_id = $1;", nil, nil},
		{"branch comparison inside a group", "-- name: Open :many\nselect * from orders where branch_id = $1 and (status = 'a' or status = 'b');", nil, nil},
		{"allowlisted", "-- name: SeedOrders :exec\ninsert into orders (id) values ($1);", map[string]string{"SeedOrders": "seed only"}, nil},
		{"global table", "-- name: GetSupplier :one\nselect * from suppliers where id = $1;", nil, nil},
		{"a name that merely contains a table name", "-- name: Other :one\nselect * from reorders where id = $1;", nil, nil},

		// Statements that are not.
		{"select without branch", "-- name: A :one\nselect * from orders where id = $1;", nil, []string{"A"}},
		{"branch joined, not limited", "-- name: A :many\nselect * from orders o join branches b on b.id = o.branch_id where o.id = $1;", nil, []string{"A"}},
		{"insert without the column", "-- name: A :one\ninsert into orders (id, total)\nvalues ($1, $2);", nil, []string{"A"}},
		{"update without branch", "-- name: A :exec\nupdate stock_levels set on_hand = on_hand + 1 where variant_id = $1;", nil, []string{"A"}},
		{"child alone", "-- name: A :many\nselect * from order_items where order_id = $1;", nil, []string{"A"}},
		{"child without the parent's branch", "-- name: A :many\nselect i.* from order_items i join orders o on o.id = i.order_id where o.id = $1;", nil, []string{"A"}},
		{"child joined to the wrong parent column", "-- name: A :many\nselect i.* from order_items i join orders o on o.id = i.id where o.branch_id = $1;", nil, []string{"A"}},
		{"the predicate is in a line comment", "-- name: A :one\n-- where branch_id = $2\nselect * from orders where id = $1;", nil, []string{"A"}},
		{"trailing line comment", "-- name: A :one\nselect * from orders where id = $1 -- and branch_id = $2\n;", nil, []string{"A"}},
		{"block comment", "-- name: A :one\nselect * from orders where id = $1 /* and branch_id = $2 */;", nil, []string{"A"}},
		{"string literal", "-- name: A :one\nselect * from orders where id = $1 and note = 'branch_id = $2';", nil, []string{"A"}},
		{"or widens", "-- name: A :many\nselect * from orders where id = $1 or branch_id = $2;", nil, []string{"A"}},
		{"or after the branch term", "-- name: A :many\nselect * from orders where branch_id = $1 and status = 'a' or status = 'b';", nil, []string{"A"}},
		{"or widens an update", "-- name: A :exec\nupdate stock_levels set on_hand = 0 where branch_id = $1 or true;", nil, []string{"A"}},
		{"predicate in the select list", "-- name: A :many\nselect branch_id = $1 as mine, * from orders;", nil, []string{"A"}},
		{"predicate on another table", "-- name: A :many\nselect o.* from orders o join stock_levels sl on true where sl.branch_id = $1;", nil, []string{"A"}},
		{"predicate on a left join's on", "-- name: A :many\nselect o.* from orders o left join stock_levels sl on sl.branch_id = $1;", nil, []string{"A"}},
		{"branch not equal", "-- name: A :many\nselect * from orders where branch_id <> $1;", nil, []string{"A"}},
		{"insert select from an unscoped source", "-- name: A :exec\ninsert into stock_movements (id, branch_id, variant_id) select $1, branch_id, variant_id from stock_levels where id = $2;", nil, []string{"A"}},
		{"insert with a cte and a where that does not scope the target", "-- name: A :exec\nwith x as (select 1) insert into orders (id, total) select $1, $2 where branch_id = $3;", nil, []string{"A"}},
		{"upsert whose update reads another branch", "-- name: A :exec\ninsert into stock_levels (id, branch_id, variant_id) values ($1, $2, $3) on conflict (branch_id, variant_id) do update set on_hand = (select on_hand from stock_levels where variant_id = $3);", nil, []string{"A"}},
		{"child with an exists that scopes the parent only", "-- name: A :exec\ndelete from order_items where order_id = $1 and exists (select 1 from orders where branch_id = $2);", nil, []string{"A"}},
		{"child with a correlated exists that does not scope", "-- name: A :exec\ndelete from order_items oi where exists (select 1 from orders o where o.id = oi.order_id);", nil, []string{"A"}},
		{"not exists does not scope a child", "-- name: A :exec\ndelete from order_items oi where not exists (select 1 from orders o where o.id = oi.order_id and o.branch_id = $1);", nil, []string{"A"}},
		{"union is too complex", "-- name: A :many\nselect * from orders where branch_id = $1 union select * from orders where branch_id = $1;", nil, []string{"A"}},
		{"insert into a child is too complex", "-- name: A :exec\ninsert into order_items (id, order_id) select $1, o.id from orders o where o.id = $2 and o.branch_id = $3;", nil, []string{"A"}},
		{"two statements in one", "-- name: A :exec\nselect 1; select * from orders;", nil, []string{"A"}},
		{"block-comment name", "/* name: A :one */\nselect * from orders;", nil, []string{"?", "?"}},
		{"name line without a kind", "-- name: A\nselect * from orders;", nil, []string{"?", "?"}},
		{"sql before the first name", "select * from orders;\n-- name: A :one\nselect 1;", nil, []string{"?"}},
		{"second statement hidden after a good one", "-- name: A :one\nselect * from orders where branch_id = $1;\n-- name: B :one\nselect * from orders;", nil, []string{"B"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, v := range findViolations(c.sql, c.allow) {
				got = append(got, v.name)
			}
			if !slices.Equal(got, c.bad) {
				t.Errorf("refused %v, want %v (%v)", got, c.bad, violations(c.sql, c.allow))
			}
		})
	}
}
