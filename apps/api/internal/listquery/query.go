package listquery

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

const (
	defaultPerPage  = 20
	maxPerPage      = 100
	maxOffset       = 100000
	maxSortKeys     = 3
	maxIDs          = 100
	maxFiltersBytes = 8192
	maxGroupDepth   = 3
	maxConditions   = 20
	maxStringLen    = 200
	maxListItems    = 100
	maxCursorLen    = 128
)

// Mode is how a list is paged.
type Mode int

const (
	ModePage   Mode = iota + 1 // page and per_page, with a total
	ModeCursor                 // cursor and per_page, newest id first
	ModeMany                   // ids: exactly the requested records
)

// sortKey is a resolved sort key: a trusted column and a fixed direction.
type sortKey struct {
	col  string
	desc bool
}

// Query is a parsed list request. Its methods build SQL fragments; the SQL
// holds only trusted text and placeholders.
type Query struct {
	Mode    Mode
	Page    int // page mode
	PerPage int // page and cursor modes

	cursor    uuid.UUID // cursor mode; valid when hasCursor
	hasCursor bool
	ids       []string // many mode, canonical uuids

	idCol     string
	branchCol string // the Resource's BranchColumn
	sorts     []sortKey
	conds     []cond
}

func fail(key, msg string) error {
	return httpx.Validation(map[string][]string{key: {msg}})
}

// listParams are the query parameters Parse reads. Any other parameter is
// left for the caller.
var listParams = []string{"filters", "sort", "page", "per_page", "cursor", "ids"}

// Parse reads the list parameters of v against r. Every error is an
// *httpx.Error with status 422 keyed by the parameter name.
func Parse(v url.Values, r Resource) (Query, error) {
	val := map[string]string{}
	for _, k := range listParams {
		vs, ok := v[k]
		if !ok {
			continue
		}
		if len(vs) != 1 {
			return Query{}, fail(k, "must be given once")
		}
		val[k] = vs[0]
	}
	has := func(k string) bool { _, ok := val[k]; return ok }

	q := Query{idCol: r.IDColumn, branchCol: r.BranchColumn}
	switch {
	case has("ids"):
		for _, k := range listParams {
			if k != "ids" && has(k) {
				return Query{}, fail(k, "cannot be combined with ids")
			}
		}
		q.Mode = ModeMany
		ids, err := parseIDs(val["ids"])
		if err != nil {
			return Query{}, err
		}
		q.ids = ids
		q.sorts = []sortKey{{r.IDColumn, false}}
	case has("cursor"):
		if !r.AllowCursor {
			return Query{}, fail("cursor", "cursor paging is not supported")
		}
		for _, k := range []string{"sort", "page"} {
			if has(k) {
				return Query{}, fail(k, "cannot be combined with cursor")
			}
		}
		q.Mode = ModeCursor
		if c := val["cursor"]; c != "" {
			id, ok := decodeCursor(c)
			if !ok {
				return Query{}, fail("cursor", "invalid cursor")
			}
			q.cursor, q.hasCursor = id, true
		}
		var err error
		if q.PerPage, err = parsePerPage(val, has("per_page")); err != nil {
			return Query{}, err
		}
		q.sorts = []sortKey{{r.IDColumn, true}}
	default:
		if !r.AllowPage {
			return Query{}, fail("cursor", "cursor is required")
		}
		q.Mode = ModePage
		var err error
		if q.PerPage, err = parsePerPage(val, has("per_page")); err != nil {
			return Query{}, err
		}
		q.Page = 1
		if has("page") {
			if q.Page, err = parseNumber("page", val["page"], 1, maxOffset+1); err != nil {
				return Query{}, err
			}
		}
		if (q.Page-1)*q.PerPage > maxOffset {
			return Query{}, fail("page", "page is too far from the start")
		}
		if q.sorts, err = parseSort(val["sort"], has("sort"), r); err != nil {
			return Query{}, err
		}
	}
	if has("filters") {
		conds, err := parseFilters(val["filters"], r)
		if err != nil {
			return Query{}, err
		}
		q.conds = conds
	}
	return q, nil
}

func parsePerPage(val map[string]string, present bool) (int, error) {
	if !present {
		return defaultPerPage, nil
	}
	return parseNumber("per_page", val["per_page"], 1, maxPerPage)
}

// parseNumber reads a decimal integer made only of digits.
func parseNumber(key, s string, min, max int) (int, error) {
	if s == "" || len(s) > 9 || strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, fail(key, "must be a whole number")
	}
	n, _ := strconv.Atoi(s)
	if n < min || n > max {
		return 0, fail(key, "must be between "+strconv.Itoa(min)+" and "+strconv.Itoa(max))
	}
	return n, nil
}

func parseIDs(s string) ([]string, error) {
	parts := strings.SplitN(s, ",", maxIDs+1)
	if len(parts) > maxIDs {
		return nil, fail("ids", "at most 100 ids")
	}
	seen := make(map[string]bool, len(parts))
	ids := make([]string, 0, len(parts))
	for _, p := range parts {
		id, err := parseUUID(p)
		if err != nil {
			return nil, fail("ids", "must be a comma-separated list of uuids")
		}
		if c := id.String(); !seen[c] {
			seen[c] = true
			ids = append(ids, c)
		}
	}
	return ids, nil
}

// parseSort resolves "-created_at,name" against the allowlist and appends the
// id tie-breaker.
func parseSort(s string, present bool, r Resource) ([]sortKey, error) {
	var keys []sortKey
	if !present {
		for _, d := range r.DefaultSort {
			keys = append(keys, sortKey{r.Fields[d.Field].Column, d.Desc})
		}
		return append(keys, sortKey{r.IDColumn, true}), nil
	}
	parts := strings.SplitN(s, ",", maxSortKeys+1)
	if len(parts) > maxSortKeys {
		return nil, fail("sort", "at most 3 sort keys")
	}
	seen := map[string]bool{}
	for _, p := range parts {
		name := strings.TrimPrefix(p, "-")
		f, ok := r.Fields[name]
		if !ok {
			return nil, fail("sort", "unknown field")
		}
		if !f.Sortable {
			return nil, fail("sort", "field "+name+" cannot be sorted")
		}
		if seen[name] {
			return nil, fail("sort", "field "+name+" is given twice")
		}
		seen[name] = true
		keys = append(keys, sortKey{f.Column, p != name})
	}
	// The id decides ties, in the direction of the first key, unless a key
	// already sorts by it.
	for _, k := range keys {
		if k.col == r.IDColumn {
			return keys, nil
		}
	}
	return append(keys, sortKey{r.IDColumn, keys[0].desc}), nil
}

// conditions renders every filter condition, numbering placeholders from n.
func (q Query) conditions(n int) (string, []any) {
	var parts []string
	var args []any
	switch q.Mode {
	case ModeMany:
		parts = append(parts, q.idCol+" = any($"+strconv.Itoa(n)+")")
		args = append(args, q.ids)
		n++
	case ModeCursor:
		if q.hasCursor {
			parts = append(parts, q.idCol+" < $"+strconv.Itoa(n))
			args = append(args, q.cursor.String())
			n++
		}
	}
	for _, c := range q.conds {
		var b strings.Builder
		c.render(&b, &n, &args)
		parts = append(parts, b.String())
	}
	return strings.Join(parts, " and "), args
}

// whereClause returns "where <conditions>", numbering placeholders from $startAt,
// or "" when there is nothing to filter.
func (q Query) whereClause(startAt int) (sql string, args []any) {
	cond, args := q.conditions(startAt)
	if cond == "" {
		return "", nil
	}
	return "where " + cond, args
}

// orderBy returns the "order by" clause. It always ends with the id column, so
// the order is total and paging is deterministic.
func (q Query) orderBy() string {
	keys := make([]string, len(q.sorts))
	for i, k := range q.sorts {
		keys[i] = k.col + " asc"
		if k.desc {
			keys[i] = k.col + " desc"
		}
	}
	return "order by " + strings.Join(keys, ", ")
}

// limitOffset returns the "limit ... offset ..." clause with its arguments,
// numbering placeholders from $startAt. Many mode has none. Cursor mode asks
// for one row more than per_page; Page drops it.
func (q Query) limitOffset(startAt int) (string, []any) {
	n := strconv.Itoa(startAt)
	switch q.Mode {
	case ModePage:
		return "limit $" + n + " offset $" + strconv.Itoa(startAt+1),
			[]any{q.PerPage, (q.Page - 1) * q.PerPage}
	case ModeCursor:
		return "limit $" + n, []any{q.PerPage + 1}
	}
	return "", nil
}

// Cond is the caller's own trusted condition, such as the tenant filter,
// written with placeholders $1..$k for its k Args.
type Cond struct {
	SQL  string
	Args []any
}

// where combines base and the query's conditions.
func (q Query) where(base Cond) (string, []any) {
	args := append([]any(nil), base.Args...)
	cond, qargs := q.conditions(len(args) + 1)
	args = append(args, qargs...)
	switch {
	case base.SQL != "" && cond != "":
		return " where (" + base.SQL + ") and " + cond, args
	case base.SQL != "":
		return " where " + base.SQL, args
	case cond != "":
		return " where " + cond, args
	}
	return "", args
}

// Scoper is what a tenant-scoped list needs of a scope: the branch it is
// limited to (tenant.Scope). A zero id matches no row.
type Scoper interface{ BranchID() uuid.UUID }

func (q Query) refuseScoped() error {
	if q.branchCol != "" {
		return httpx.Internal(errors.New("listquery: a tenant-scoped resource needs SelectScoped or CountScoped"))
	}
	return nil
}

// scopedBase returns base with the branch predicate ANDed on the outside: the
// result is the base condition of where, which sits outside every filter and
// group of the caller's request, so no filter can widen it.
func (q Query) scopedBase(s Scoper, base Cond) (Cond, error) {
	if q.branchCol == "" {
		return Cond{}, httpx.Internal(errors.New("listquery: SelectScoped or CountScoped on a resource without BranchColumn"))
	}
	branch := uuid.Nil // a nil scope matches nothing, like the zero Scope
	if s != nil {
		branch = s.BranchID()
	}
	args := append(append([]any(nil), base.Args...), branch.String())
	pred := q.branchCol + " = $" + strconv.Itoa(len(args))
	if base.SQL != "" {
		pred = "(" + base.SQL + ") and " + pred
	}
	return Cond{SQL: pred, Args: args}, nil
}

// Select returns "select columns from from [where ...] order by ... [limit
// ...]" and its arguments. columns and from are trusted text from the
// caller; base comes first, so its placeholders keep their numbers. It is an
// error for a tenant-scoped resource: use SelectScoped.
func (q Query) Select(columns, from string, base Cond) (sql string, args []any, err error) {
	if err := q.refuseScoped(); err != nil {
		return "", nil, err
	}
	sql, args = q.selectSQL(columns, from, base)
	return sql, args, nil
}

// SelectScoped is Select for a tenant-scoped resource, limited to the branch
// of s. It is an error for a resource without a BranchColumn.
func (q Query) SelectScoped(s Scoper, columns, from string, base Cond) (sql string, args []any, err error) {
	base, err = q.scopedBase(s, base)
	if err != nil {
		return "", nil, err
	}
	sql, args = q.selectSQL(columns, from, base)
	return sql, args, nil
}

func (q Query) selectSQL(columns, from string, base Cond) (sql string, args []any) {
	where, args := q.where(base)
	sql = "select " + columns + " from " + from + where + " " + q.orderBy()
	if limit, largs := q.limitOffset(len(args) + 1); limit != "" {
		sql += " " + limit
		args = append(args, largs...)
	}
	return sql, args
}

// Count returns the statement that counts the rows the filters match, for the
// total of a page-mode response. It is not available in cursor mode, which has
// no total. It is an error for a tenant-scoped resource: use CountScoped.
func (q Query) Count(from string, base Cond) (sql string, args []any, err error) {
	if err := q.refuseScoped(); err != nil {
		return "", nil, err
	}
	sql, args = q.countSQL(from, base)
	return sql, args, nil
}

// CountScoped is Count for a tenant-scoped resource, limited to the branch of s.
func (q Query) CountScoped(s Scoper, from string, base Cond) (sql string, args []any, err error) {
	base, err = q.scopedBase(s, base)
	if err != nil {
		return "", nil, err
	}
	sql, args = q.countSQL(from, base)
	return sql, args, nil
}

func (q Query) countSQL(from string, base Cond) (sql string, args []any) {
	if q.Mode == ModeCursor {
		panic("listquery: Count is not available in cursor mode")
	}
	where, args := q.where(base)
	return "select count(*) from " + from + where, args
}
