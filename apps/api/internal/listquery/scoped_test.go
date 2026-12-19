package listquery

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
)

type fakeScope struct{ id _uuid }

func (s fakeScope) BranchID() _uuid { return s.id }

// branchResource is productResource made tenant-scoped.
func branchResource() Resource {
	r := productResource
	r.BranchColumn = "p.branch_id"
	return r
}

func parseBranch(t *testing.T, v map[string][]string) Query {
	t.Helper()
	q, err := Parse(v, branchResource())
	if err != nil {
		t.Fatalf("Parse(%v): %v", v, err)
	}
	return q
}

func isInternal(err error) bool {
	var he *httpx.Error
	return errors.As(err, &he) && he.Status == 500
}

func TestUnscopedSelectAndCountRefuseABranchResource(t *testing.T) {
	q := parseBranch(t, vals())
	if _, _, err := q.Select("*", "products p", Cond{}); !isInternal(err) {
		t.Errorf("Select on a branch resource: %v, want a 500", err)
	}
	if _, _, err := q.Count("products p", Cond{}); !isInternal(err) {
		t.Errorf("Count on a branch resource: %v, want a 500", err)
	}
}

func TestScopedSelectAndCountRefuseAGlobalResource(t *testing.T) {
	q := mustParse(t, vals())
	s := fakeScope{mustUUID(uuidA)}
	if _, _, err := q.SelectScoped(s, "*", "products p", Cond{}); !isInternal(err) {
		t.Errorf("SelectScoped on a global resource: %v, want a 500", err)
	}
	if _, _, err := q.CountScoped(s, "products p", Cond{}); !isInternal(err) {
		t.Errorf("CountScoped on a global resource: %v, want a 500", err)
	}
}

func TestScopedSQLPutsTheBranchOutsideTheFilters(t *testing.T) {
	branch := mustUUID(uuidA)
	orGroup := `[{"operator":"or","value":[` + f("sku", "startswith", `"TS"`) + `,` + f("name", "contains", `"x"`) + `]}]`
	q := parseBranch(t, filters(orGroup))

	sql, args, err := q.SelectScoped(fakeScope{branch}, "p.id", "products p", Cond{})
	if err != nil {
		t.Fatal(err)
	}
	want := "select p.id from products p where (p.branch_id = $1) and (p.sku ilike $2 escape '\\' or p.name ilike $3 escape '\\')" +
		" order by p.name asc, p.id desc limit $4 offset $5"
	if sql != want || fmt.Sprint(args) != "["+uuidA+" TS% %x% 20 0]" {
		t.Fatalf("select:\n%s %v\nwant:\n%s", sql, args, want)
	}

	// A caller's own base condition keeps its placeholders and is grouped.
	base := Cond{SQL: "p.status <> $1", Args: []any{"archived"}}
	sql, args, err = q.CountScoped(fakeScope{branch}, "products p", base)
	if err != nil {
		t.Fatal(err)
	}
	want = "select count(*) from products p where ((p.status <> $1) and p.branch_id = $2) and (p.sku ilike $3 escape '\\' or p.name ilike $4 escape '\\')"
	if sql != want || fmt.Sprint(args) != "[archived "+uuidA+" TS% %x%]" {
		t.Fatalf("count:\n%s %v\nwant:\n%s", sql, args, want)
	}

	// Many and cursor modes carry the predicate too.
	for name, v := range map[string]map[string][]string{
		"many":   vals("ids", uuidB),
		"cursor": vals("cursor", ""),
	} {
		sql, _, err := parseBranch(t, v).SelectScoped(fakeScope{branch}, "p.id", "products p", Cond{})
		if err != nil || !strings.Contains(sql, "where p.branch_id = $1") && !strings.Contains(sql, "where (p.branch_id = $1) and ") {
			t.Errorf("%s: %s %v", name, sql, err)
		}
	}
}

func TestAZeroScopeMatchesNoBranch(t *testing.T) {
	q := parseBranch(t, vals())
	for name, s := range map[string]Scoper{"zero scope": fakeScope{}, "nil scope": nil} {
		sql, args, err := q.SelectScoped(s, "p.id", "products p", Cond{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(sql, "p.branch_id = $1") || args[0] != "00000000-0000-0000-0000-000000000000" {
			t.Errorf("%s: %s %v", name, sql, args)
		}
	}
}
