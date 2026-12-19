package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/httpx"
	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// documented returns the operation of the document that a route answers.
func documented(t *testing.T, ops []operation, r httpx.Route) (operation, bool) {
	t.Helper()
	for _, o := range ops {
		if o.Method == r.Method && o.Path == r.Path {
			return o, true
		}
	}
	return operation{}, false
}

// normalise turns a Doc() value or a decoded `x-permission` into one
// comparable shape.
func normalise(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The `x-permission` of every operation is the permission the route declared,
// both ways: no route without one in the document, no operation without a
// route that says the same.
func TestPermissionsAgreeWithDocument(t *testing.T) {
	doc := loadDoc(t)
	srv := newServer(t, unreachablePool(t), mailer.None{Logger: quietLog()})
	ops := operations(doc)
	served := map[string]bool{}
	for _, r := range srv.routes {
		if r.Method == http.MethodHead {
			continue
		}
		served[r.Method+" "+r.Path] = true
		o, ok := documented(t, ops, r)
		if !ok {
			continue // TestRoutesAgreeWithDocument reports it
		}
		got, ok := o.Op.Extensions["x-permission"]
		if !ok {
			t.Errorf("%s: the document has no x-permission", o.key())
			continue
		}
		var want any = normalise(t, r.Access.Doc())
		if !reflect.DeepEqual(normalise(t, got), want) {
			t.Errorf("%s: x-permission = %v, the route declares %v", o.key(), got, want)
		}
		if r.Access.RequiresPermission() {
			if o.Op.Responses.Value("403") == nil {
				t.Errorf("%s: declares a permission but documents no 403", o.key())
			}
		}
	}
	for _, o := range ops {
		if !served[o.key()] {
			continue
		}
		if _, ok := o.Op.Extensions["x-permission"]; !ok {
			t.Errorf("%s: no x-permission", o.key())
		}
	}
}

// noPermissionSession signs in a staff member whose role grants nothing, in
// both seeded branches, and returns their session cookie and CSRF token.
func noPermissionSession(t *testing.T, pool *pgxpool.Pool, x *exerciser) (string, string) {
	t.Helper()
	ctx := context.Background()
	roleID, staffID := uuid.New(), uuid.New()
	email := "nothing-" + staffID.String() + "@backroom.test"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into roles (id, name, permissions) values ($1, $2, '{}')`, []any{roleID, "nothing " + roleID.String()}},
		{`insert into staff (id, email, name, password_hash) select $1, $2, 'Nothing', password_hash from staff where email = 'owner@backroom.test'`, []any{staffID, email}},
		{`insert into staff_branches (id, staff_id, branch_id, role_id) select gen_random_uuid(), $1, id, $2 from branches`, []any{staffID, roleID}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	return signIn(t, x, email)
}

// forbidWithoutPermissions calls every route under prefix that declares a
// permission as a staff member whose role grants nothing, and expects 403 from
// each: the request never reaches the handler, since the same call with a
// valid permission answers 404, 422 or 200.
func forbidWithoutPermissions(t *testing.T, x *exerciser, srv *server, pool *pgxpool.Pool, prefix string) int {
	t.Helper()
	session, csrf := noPermissionSession(t, pool, x)
	n := 0
	for _, r := range srv.routes {
		if !r.Access.RequiresPermission() || !strings.HasPrefix(r.Path, prefix) {
			continue
		}
		path := r.Path
		for _, name := range []string{"{id}", "{staffId}"} {
			path = strings.ReplaceAll(path, name, uuid.NewString())
		}
		path = strings.ReplaceAll(path, "{branchId}", bkkBranch)
		header := map[string]string{}
		if r.Method != http.MethodGet {
			header["X-CSRF-Token"] = csrf
		}
		if r.Tenant {
			header["X-Branch-Id"] = bkkBranch
		}
		x.do(call{method: r.Method, path: path, session: session, header: header, want: 403, invalid: true})
		n++
	}
	return n
}

func TestEveryRouteThatDeclaresAPermissionRefusesAStaffMemberWithNone(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)
	got := forbidWithoutPermissions(t, x, srv, pool, "")
	want := 0
	for _, r := range srv.routes {
		if r.Access.RequiresPermission() {
			want++
		}
	}
	if got != want || want == 0 {
		t.Errorf("checked %d routes, the table has %d that declare a permission", got, want)
	}
}
