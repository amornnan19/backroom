package contract

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/tenant"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// The tenant isolation suite. It is driven from the route table of the real
// wiring: every route registered with HandleTenant is called with the id of a
// record of another branch and must not reveal or change it. A new route of a
// known resource is covered without an edit here; a new resource needs an
// entry in isolationFixtures (isolation_fixtures_test.go) and in
// tenant.Resources.

const apiPrefix = "/api/v1/"

var placeholderName = regexp.MustCompile(`\{[^}]+\}`)

// resourceOf is the first path segment after /api/v1/, "" for any other path.
func resourceOf(path string) string {
	rest, ok := strings.CutPrefix(path, apiPrefix)
	if !ok {
		return ""
	}
	first, _, _ := strings.Cut(rest, "/")
	return first
}

func tenantRoutes(srv *server) []httpx.Route {
	var out []httpx.Route
	for _, r := range srv.routes {
		if r.Tenant && r.Method != http.MethodHead {
			out = append(out, r)
		}
	}
	return out
}

// registeredPackages returns the packages whose handler's Register(r) the
// file calls: for each `x.Register(r)` call, the package of the
// `x := pkg.New(...)` that built x.
func registeredPackages(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	built := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Rhs) == 0 {
			return true
		}
		call, ok := as.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "New" {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		lhs, isIdent := as.Lhs[0].(*ast.Ident)
		if ok && isIdent {
			built[lhs.Name] = pkg.Name
		}
		return true
	})
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Register" {
			return true
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		pkg, ok := built[recv.Name]
		if !ok {
			t.Errorf("%s: %s.Register is not on a value built with pkg.New", file, recv.Name)
			return true
		}
		out = append(out, pkg)
		return true
	})
	sort.Strings(out)
	return out
}

// The server the contract tests build and cmd/api must register the same
// handlers, or the suites would run against routes the product does not serve
// (or miss routes it does). Both are written out by hand and have matched since
// they were written; this keeps it so.
func TestIsolationWiringRegistersTheSameHandlersAsMain(t *testing.T) {
	inMain := registeredPackages(t, "../../cmd/api/main.go")
	inTests := registeredPackages(t, "spec_test.go")
	if len(inMain) == 0 || len(inTests) == 0 {
		t.Fatalf("found no Register calls (main: %v, spec_test.go: %v)", inMain, inTests)
	}
	if !slices.Equal(inMain, inTests) {
		t.Errorf("cmd/api/main.go registers %v but newServerWith in spec_test.go registers %v: make them the same", inMain, inTests)
	}
}

// A branch resource cannot be served as a global one, nor a tenant route
// outside the list: tenant.Resources is the one list.
func TestIsolationBranchResourcesAreTenantRoutes(t *testing.T) {
	srv := newServer(t, unreachablePool(t), mailer.None{Logger: quietLog()})
	for _, r := range srv.routes {
		inList := slices.Contains(tenant.Resources, resourceOf(r.Path))
		switch {
		case inList && !r.Tenant:
			t.Errorf("route %s %s is under the branch resource %q but is not registered with HandleTenant (see tenant.Resources in internal/tenant/tenant.go)", r.Method, r.Path, resourceOf(r.Path))
		case r.Tenant && !inList:
			t.Errorf("tenant route %s %s is under %q, which is not in tenant.Resources: add it to internal/tenant/tenant.go", r.Method, r.Path, resourceOf(r.Path))
		}
	}
	if len(tenantRoutes(srv)) == 0 {
		t.Fatal("no route is tenant-scoped")
	}
}

// isolationEnv is a database with two branches and two staff members of its
// own, made with no seed data: an owner assigned to both with every
// permission, and one assigned to branch A only.
type isolationEnv struct {
	pool             *pgxpool.Pool
	srv              *server
	x                *exerciser
	branchA, branchB string
	owner, ownerCSRF string
	onlyA, onlyACSRF string
}

func newIsolationEnv(t *testing.T) *isolationEnv {
	t.Helper()
	ctx := context.Background()
	pool := testdb.New(t)
	e := &isolationEnv{pool: pool, branchA: uuid.NewString(), branchB: uuid.NewString()}
	hash, err := password.Hash(ctx, seed.DevPassword)
	if err != nil {
		t.Fatal(err)
	}
	role := uuid.NewString()
	ownerID, onlyAID := uuid.NewString(), uuid.NewString()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into branches (id, name, code) values ($1, 'Isolation A', 'ISOA'), ($2, 'Isolation B', 'ISOB')`, []any{e.branchA, e.branchB}},
		{`insert into roles (id, name, permissions) values ($1, 'isolation all', $2)`, []any{role, perm.All()}},
		{`insert into staff (id, email, name, password_hash) values ($1, 'iso-owner@backroom.test', 'Owner', $3), ($2, 'iso-a@backroom.test', 'A only', $3)`, []any{ownerID, onlyAID, hash}},
		{`insert into staff_branches (staff_id, branch_id, role_id) values ($1, $3, $5), ($1, $4, $5), ($2, $3, $5)`, []any{ownerID, onlyAID, e.branchA, e.branchB, role}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	e.srv = newServer(t, pool, mailer.None{Logger: quietLog()})
	e.x = newExerciser(t, loadDoc(t), e.srv.URL)
	e.owner, e.ownerCSRF = signIn(t, e.x, "iso-owner@backroom.test")
	e.onlyA, e.onlyACSRF = signIn(t, e.x, "iso-a@backroom.test")
	return e
}

// fixtureFor returns the fixture of the route's resource, or reports the
// missing one and returns false.
func fixtureFor(t *testing.T, r httpx.Route) (isolationFixture, bool) {
	t.Helper()
	res := resourceOf(r.Path)
	f, ok := isolationFixtures[res]
	if !ok {
		t.Errorf("tenant route %s %s has no isolation fixture: add one for %q in isolation_fixtures_test.go", r.Method, r.Path, res)
	}
	return f, ok
}

// recordPath fills the placeholders of path for recordID; false (reported) when
// the fixture does not know one of them.
func recordPath(t *testing.T, r httpx.Route, f isolationFixture, recordID string) (string, bool) {
	t.Helper()
	ok := true
	path := placeholderName.ReplaceAllStringFunc(r.Path, func(name string) string {
		fn, found := f.pathParams[name]
		if !found {
			t.Errorf("tenant route %s %s has the placeholder %s that the isolation fixture of %q does not resolve: add it to pathParams in isolation_fixtures_test.go", r.Method, r.Path, name, resourceOf(r.Path))
			ok = false
			return name
		}
		return fn(recordID)
	})
	return path, ok
}

func (e *isolationEnv) snapshot(t *testing.T, f isolationFixture, id string) string {
	t.Helper()
	var s string
	err := e.pool.QueryRow(context.Background(), `select coalesce((select row_to_json(r)::text from `+f.table+` r where id = $1), '<missing>')`, id).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *isolationEnv) count(t *testing.T, f isolationFixture, branch string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `select count(*) from `+f.table+` where branch_id = $1`, branch).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// headers is the header of a signed-in call in branch.
func headers(r httpx.Route, branch, csrf string) map[string]string {
	h := map[string]string{"X-Branch-Id": branch}
	if unsafeMethod(r.Method) {
		h["X-CSRF-Token"] = csrf
	}
	return h
}

// requestBody is the body of an operation: the fixture's, else the example in
// the document. ok is false (reported) for an operation that takes a body
// that neither has.
func requestBody(t *testing.T, o operation, r httpx.Route, f isolationFixture) (any, bool) {
	t.Helper()
	if o.Op.RequestBody == nil || o.Op.RequestBody.Value == nil {
		return nil, true
	}
	if b, ok := f.bodies[r.Method+" "+r.Path]; ok {
		return b, true
	}
	if c := o.Op.RequestBody.Value.Content.Get("application/json"); c != nil && c.Example != nil {
		return c.Example, true
	}
	t.Errorf("tenant route %s %s takes a body but the document has no example for it: add one to openapi.yaml or to bodies in the isolation fixture of %q", r.Method, r.Path, resourceOf(r.Path))
	return nil, false
}

// successStatus is the lowest 2xx the document gives the operation.
func successStatus(o operation) int {
	best := 0
	for status := range o.Op.Responses.Map() {
		var n int
		if _, err := fmt.Sscanf(status, "%d", &n); err == nil && n >= 200 && n < 300 && (best == 0 || n < best) {
			best = n
		}
	}
	return best
}

func hasParameter(o operation, name string) bool {
	for _, p := range o.Op.Parameters {
		if p.Ref == "#/components/parameters/"+name {
			return true
		}
	}
	return false
}

func dataIDs(t *testing.T, res result) []string {
	t.Helper()
	rows, _ := res.json()["data"].([]any)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		m, _ := row.(map[string]any)
		id, _ := m["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

// Every route with a record in its path, called in branch A with the id of a
// record of branch B, is a 404 and leaves the record as it was; the same call
// in branch B succeeds, so the 404 is the scoping and not a bad request.
func TestIsolationRecordRoutesAnswer404ForAnotherBranchsRecord(t *testing.T) {
	e := newIsolationEnv(t)
	ops := operations(e.x.doc)
	n := 0
	for _, r := range tenantRoutes(e.srv) {
		if !placeholderName.MatchString(r.Path) {
			continue
		}
		f, ok := fixtureFor(t, r)
		if !ok {
			continue
		}
		o, ok := documented(t, ops, r)
		if !ok {
			t.Errorf("tenant route %s %s is not documented", r.Method, r.Path)
			continue
		}
		body, ok := requestBody(t, o, r, f)
		if !ok {
			continue
		}
		recordB := f.create(t, e.pool, e.branchB)
		path, ok := recordPath(t, r, f, recordB)
		if !ok {
			continue
		}
		before := e.snapshot(t, f, recordB)
		e.x.do(call{method: r.Method, path: path, body: body, session: e.owner, header: headers(r, e.branchA, e.ownerCSRF), want: http.StatusNotFound})
		if after := e.snapshot(t, f, recordB); after != before {
			t.Errorf("%s %s in branch A changed the record of branch B:\nbefore %s\nafter  %s", r.Method, r.Path, before, after)
		}
		e.x.do(call{method: r.Method, path: path, body: body, session: e.owner, header: headers(r, e.branchB, e.ownerCSRF), want: successStatus(o)})
		n++
	}
	if n == 0 {
		t.Fatal("no tenant route with a record id was exercised")
	}
}

// A list called in branch A never contains a record of branch B, in any mode,
// whatever the filters, and its total is branch A's count.
func TestIsolationListRoutesNeverReturnAnotherBranchsRecords(t *testing.T) {
	e := newIsolationEnv(t)
	ops := operations(e.x.doc)
	n := 0
	for _, r := range tenantRoutes(e.srv) {
		if placeholderName.MatchString(r.Path) {
			continue
		}
		f, ok := fixtureFor(t, r)
		if !ok {
			continue
		}
		if isCreateRoute(r) {
			continue // TestIsolationCreateRoutes
		}
		if r.Method != http.MethodGet {
			t.Errorf("tenant route %s %s has no record id and is neither a list nor a create route: the isolation suite has no check for it, add one to isolation_test.go", r.Method, r.Path)
			continue
		}
		o, ok := documented(t, ops, r)
		if !ok {
			t.Errorf("tenant route %s %s is not documented", r.Method, r.Path)
			continue
		}
		recordA, recordB := f.create(t, e.pool, e.branchA), f.create(t, e.pool, e.branchB)
		wantTotal := e.count(t, f, e.branchA)
		in := headers(r, e.branchA, e.ownerCSRF)
		get := func(query string) result {
			t.Helper()
			return e.x.do(call{method: r.Method, path: r.Path + query, session: e.owner, header: in, want: http.StatusOK})
		}
		noLeak := func(label string, res result) {
			t.Helper()
			if slices.Contains(dataIDs(t, res), recordB) {
				t.Errorf("%s %s (%s) in branch A returned the record of branch B", r.Method, r.Path, label)
			}
		}
		if hasParameter(o, "Page") {
			page := get("?page=1&per_page=100")
			noLeak("page", page)
			if got, _ := page.json()["total"].(float64); int(got) != wantTotal {
				t.Errorf("%s %s: total = %v, branch A has %d rows", r.Method, r.Path, page.json()["total"], wantTotal)
			}
			if !slices.Contains(dataIDs(t, page), recordA) {
				t.Errorf("%s %s: branch A's own record is missing from the page (the check above proves nothing)", r.Method, r.Path)
			}
		}
		if hasParameter(o, "Cursor") {
			cursor := ""
			for range 50 {
				res := get("?per_page=100&cursor=" + url.QueryEscape(cursor))
				noLeak("cursor", res)
				cursor, _ = res.json()["next_cursor"].(string)
				if cursor == "" {
					break
				}
			}
		}
		if hasParameter(o, "Ids") {
			many := get("?ids=" + recordB)
			noLeak("ids", many)
			if ids := dataIDs(t, many); len(ids) != 0 {
				t.Errorf("%s %s?ids=<branch B record> returned %v", r.Method, r.Path, ids)
			}
		}
		if hasParameter(o, "Filters") {
			if f.matchAll == "" {
				t.Errorf("the isolation fixture of %q has no matchAll filter: add one to isolation_fixtures_test.go", resourceOf(r.Path))
			} else {
				query := "?per_page=100&filters=" + url.QueryEscape(f.matchAll)
				if !hasParameter(o, "Page") {
					query += "&cursor=" // a list without page mode is read in cursor mode
				}
				res := get(query)
				noLeak("match-all or group", res)
				if hasParameter(o, "Page") {
					if got, _ := res.json()["total"].(float64); int(got) != wantTotal {
						t.Errorf("%s %s with a match-all or group: total = %v, branch A has %d rows", r.Method, r.Path, res.json()["total"], wantTotal)
					}
				}
				// Without a total, the rows themselves are counted (one page holds all of them).
				if got := len(dataIDs(t, res)); got != wantTotal {
					t.Errorf("%s %s with a match-all or group: %d rows, branch A has %d", r.Method, r.Path, got, wantTotal)
				}
				if !slices.Contains(dataIDs(t, res), recordA) {
					t.Errorf("%s %s with a match-all or group: branch A's own record is missing (the check above proves nothing)", r.Method, r.Path)
				}
			}
		}
		n++
	}
	if n == 0 {
		t.Fatal("no tenant list route was exercised")
	}
}

// isCreateRoute is a POST to a path with no record id: it makes records.
func isCreateRoute(r httpx.Route) bool {
	return r.Method == http.MethodPost && !placeholderName.MatchString(r.Path)
}

// snapshotBranch is every row of the fixture's tables in branch, as one string.
func (e *isolationEnv) snapshotBranch(t *testing.T, f isolationFixture, branch string) string {
	t.Helper()
	var out strings.Builder
	for _, table := range f.tables {
		var s string
		err := e.pool.QueryRow(context.Background(), `select coalesce(jsonb_agg(to_jsonb(r) order by r.id)::text, '[]') from `+table+` r where r.branch_id = $1`, branch).Scan(&s)
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString(table + ": " + s + "\n")
	}
	return out.String()
}

func (e *isolationEnv) total(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `select count(*) from `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A create route called in branch A writes rows of branch A only: every row
// that is new carries A, and the rows of branch B in the resource's tables are
// as they were. A body that names a branch (here B's) is refused with a 400
// and creates nothing anywhere.
func TestIsolationCreateRoutes(t *testing.T) {
	e := newIsolationEnv(t)
	ops := operations(e.x.doc)
	n := 0
	for _, r := range tenantRoutes(e.srv) {
		if !isCreateRoute(r) {
			continue
		}
		f, ok := fixtureFor(t, r)
		if !ok {
			continue
		}
		build, ok := f.createBody[r.Method+" "+r.Path]
		if !ok || len(f.tables) == 0 {
			t.Errorf("tenant create route %s %s has no createBody and tables in the isolation fixture of %q: add them in isolation_fixtures_test.go", r.Method, r.Path, resourceOf(r.Path))
			continue
		}
		o, ok := documented(t, ops, r)
		if !ok {
			t.Errorf("tenant route %s %s is not documented", r.Method, r.Path)
			continue
		}
		body := build(t, e.pool, e.branchA, e.branchB)
		totals := func() (all, inA int) {
			for _, table := range f.tables {
				all += e.total(t, table)
				var k int
				if err := e.pool.QueryRow(context.Background(), `select count(*) from `+table+` where branch_id = $1`, e.branchA).Scan(&k); err != nil {
					t.Fatal(err)
				}
				inA += k
			}
			return all, inA
		}
		allBefore, inABefore := totals()
		bBefore := e.snapshotBranch(t, f, e.branchB)

		e.x.do(call{method: r.Method, path: r.Path, body: body, session: e.owner, header: headers(r, e.branchA, e.ownerCSRF), want: successStatus(o)})
		allAfter, inAAfter := totals()
		if allAfter == allBefore {
			t.Errorf("%s %s created no rows in %v (the checks below prove nothing)", r.Method, r.Path, f.tables)
		}
		if allAfter-allBefore != inAAfter-inABefore {
			t.Errorf("%s %s in branch A created %d rows, %d of them in branch A", r.Method, r.Path, allAfter-allBefore, inAAfter-inABefore)
		}
		if after := e.snapshotBranch(t, f, e.branchB); after != bBefore {
			t.Errorf("%s %s in branch A changed branch B:\nbefore %s\nafter  %s", r.Method, r.Path, bBefore, after)
		}

		// A valid body with a branch of its own. Building it makes rows too, so
		// the "before" is taken after.
		with := map[string]any{"branch_id": e.branchB}
		for k, v := range build(t, e.pool, e.branchA, e.branchB) {
			with[k] = v
		}
		allBefore, inABefore = totals()
		bBefore, aBefore := e.snapshotBranch(t, f, e.branchB), e.snapshotBranch(t, f, e.branchA)
		e.x.do(call{method: r.Method, path: r.Path, body: with, session: e.owner, header: headers(r, e.branchA, e.ownerCSRF), want: http.StatusBadRequest, invalid: true})
		if allAfter, inAAfter = totals(); allAfter != allBefore || inAAfter != inABefore {
			t.Errorf("%s %s with a branch_id in the body created rows", r.Method, r.Path)
		}
		if after := e.snapshotBranch(t, f, e.branchB); after != bBefore {
			t.Errorf("%s %s with a branch_id in the body changed branch B:\nbefore %s\nafter  %s", r.Method, r.Path, bBefore, after)
		}
		if after := e.snapshotBranch(t, f, e.branchA); after != aBefore {
			t.Errorf("%s %s with a branch_id in the body changed branch A:\nbefore %s\nafter  %s", r.Method, r.Path, aBefore, after)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no tenant create route was exercised")
	}
}

// A caller assigned to branch A only gets a 403 for branch B on every tenant
// route, and the body is the one a branch that does not exist gets, so the
// answer reveals nothing about branch B.
func TestIsolationCallerOfAnotherBranchIsRefusedOnEveryTenantRoute(t *testing.T) {
	e := newIsolationEnv(t)
	n := 0
	for _, r := range tenantRoutes(e.srv) {
		f, ok := fixtureFor(t, r)
		if !ok {
			continue
		}
		path := r.Path
		if placeholderName.MatchString(path) {
			if path, ok = recordPath(t, r, f, f.create(t, e.pool, e.branchB)); !ok {
				continue
			}
		}
		refuse := func(branch string) result {
			t.Helper()
			return e.x.do(call{method: r.Method, path: path, session: e.onlyA, header: headers(r, branch, e.onlyACSRF), want: http.StatusForbidden, invalid: true})
		}
		real, random := refuse(e.branchB), refuse(uuid.NewString())
		if !bytes.Equal(real.body, random.body) {
			t.Errorf("%s %s: the 403 for an existing branch (%s) differs from the 403 for an unknown one (%s)", r.Method, r.Path, real.body, random.body)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no tenant route was exercised")
	}
}
