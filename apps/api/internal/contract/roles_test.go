package contract

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	rolesBase       = "/api/v1/roles"
	permissionsBase = "/api/v1/permissions"
	staffBase       = "/api/v1/staff"

	ownerRoleID   = "01940200-0000-7000-8000-000000000001"
	managerRoleID = "01940200-0000-7000-8000-000000000002"
	cashierRoleID = "01940200-0000-7000-8000-000000000003"
	ownerStaffID  = "01940300-0000-7000-8000-000000000001"
	cashierBkkID  = "01940300-0000-7000-8000-000000000003"
	noRole        = "01940200-0000-7000-8000-0000000000ff"
	noStaff       = "01940300-0000-7000-8000-0000000000ff"
)

// notExercisedRoles lists documented responses no test here can trigger, each
// with the reason. There are none.
var notExercisedRoles = map[string]string{}

func TestRolesResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)
	session, csrf := signIn(t, x, "owner@backroom.test")
	hdr := map[string]string{"X-CSRF-Token": csrf}
	assignment := staffBase + "/" + cashierBkkID + "/branches/" + bkkBranch
	own := staffBase + "/" + ownerStaffID + "/branches/" + bkkBranch

	// the catalogue
	x.do(call{method: "GET", path: permissionsBase, want: 401})
	cat := x.do(call{method: "GET", path: permissionsBase, session: session, want: 200})
	if rows, _ := cat.json()["data"].([]any); len(rows) == 0 {
		t.Error("the catalogue is empty")
	}
	x.do(call{method: "POST", path: permissionsBase, body: "{}", session: session, header: hdr, want: 405})

	// list
	x.do(call{method: "GET", path: rolesBase, want: 401})
	page := x.do(call{method: "GET", path: rolesBase + "?page=1&per_page=2&sort=-updated_at&filters=" + url.QueryEscape(`[{"field":"name","operator":"contains","value":"e"}]`), session: session, want: 200})
	if _, ok := page.json()["total"]; !ok {
		t.Error("a page-mode list has no total")
	}
	x.do(call{method: "GET", path: rolesBase + "?ids=" + ownerRoleID + "," + cashierRoleID, session: session, want: 200})
	x.do(call{method: "GET", path: rolesBase + "?sort=permissions", session: session, want: 422, invalid: true})
	x.do(call{method: "PUT", path: rolesBase, body: "{}", session: session, header: hdr, want: 405})

	// create
	newBody := map[string]any{"name": "Contract role", "permissions": []string{"stock:list", "products:list"}}
	x.do(call{method: "POST", path: rolesBase, body: newBody, want: 401})
	created := x.do(call{method: "POST", path: rolesBase, body: newBody, session: session, header: hdr, want: 201})
	id, _ := created.data()["id"].(string)
	item := rolesBase + "/" + id
	x.do(call{method: "POST", path: rolesBase, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "POST", path: rolesBase, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "POST", path: rolesBase, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "POST", path: rolesBase, body: map[string]any{"name": ""}, session: session, header: hdr, want: 422, invalid: true})

	// get
	x.do(call{method: "GET", path: item, want: 401})
	x.do(call{method: "GET", path: item, session: session, want: 200})
	x.do(call{method: "GET", path: rolesBase + "/" + noRole, session: session, want: 404})
	x.do(call{method: "PUT", path: item, body: "{}", session: session, header: hdr, want: 405})

	// update
	patch := map[string]any{"version": 1, "name": "Renamed", "permissions": []string{"stock:list"}}
	x.do(call{method: "PATCH", path: item, body: patch, want: 401})
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 200})
	x.do(call{method: "PATCH", path: item, body: patch, session: session, header: hdr, want: 409})
	x.do(call{method: "PATCH", path: rolesBase + "/" + noRole, body: patch, session: session, header: hdr, want: 404})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PATCH", path: item, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PATCH", path: item, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PATCH", path: item, body: map[string]any{"version": 2, "permissions": []string{"stock:fly"}}, session: session, header: hdr, want: 422})

	// delete
	x.do(call{method: "DELETE", path: item, want: 401})
	x.do(call{method: "DELETE", path: rolesBase + "/" + cashierRoleID, session: session, header: hdr, want: 409})
	x.do(call{method: "DELETE", path: rolesBase + "/" + noRole, session: session, header: hdr, want: 404})
	// 422: a caller who lacks a permission of the role cannot delete it.
	wide := x.do(call{method: "POST", path: rolesBase, body: map[string]any{"name": "Wide contract role", "permissions": []string{"stock:list"}}, session: session, header: hdr, want: 201})
	deleter, deleterCSRF := signInWith(t, pool, x, "roles:delete")
	x.do(call{method: "DELETE", path: rolesBase + "/" + wide.data()["id"].(string), session: deleter, header: map[string]string{"X-CSRF-Token": deleterCSRF}, want: 422})
	x.do(call{method: "DELETE", path: item, session: session, header: hdr, want: 200})

	// assign
	assign := map[string]any{"role_id": managerRoleID}
	x.do(call{method: "PUT", path: assignment, body: assign, want: 401})
	x.do(call{method: "PUT", path: assignment, body: assign, session: session, header: map[string]string{"X-CSRF-Token": "wrong"}, want: 403})
	x.do(call{method: "PUT", path: assignment, body: assign, session: session, header: hdr, want: 200})
	x.do(call{method: "PUT", path: staffBase + "/" + noStaff + "/branches/" + bkkBranch, body: assign, session: session, header: hdr, want: 404})
	x.do(call{method: "PUT", path: assignment, body: map[string]any{"zzz_unknown_field": 1}, session: session, header: hdr, want: 400, invalid: true})
	x.do(call{method: "PUT", path: assignment, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: session, header: hdr, want: 413, invalid: true})
	x.do(call{method: "PUT", path: assignment, body: "{}", contentType: "text/plain", session: session, header: hdr, want: 415, invalid: true})
	x.do(call{method: "PUT", path: assignment, body: map[string]any{"role_id": noRole}, session: session, header: hdr, want: 422})
	x.do(call{method: "PUT", path: own, body: assign, session: session, header: hdr, want: 422})
	x.do(call{method: "POST", path: assignment, body: "{}", session: session, header: hdr, want: 405})

	// unassign
	x.do(call{method: "DELETE", path: assignment, want: 401})
	x.do(call{method: "DELETE", path: own, session: session, header: hdr, want: 422})
	x.do(call{method: "DELETE", path: assignment, session: session, header: hdr, want: 200})
	x.do(call{method: "DELETE", path: assignment, session: session, header: hdr, want: 404})

	forbidWithoutPermissions(t, x, srv, pool, "/api/v1/permissions")
	forbidWithoutPermissions(t, x, srv, pool, "/api/v1/roles")
	forbidWithoutPermissions(t, x, srv, pool, "/api/v1/staff")

	// 503: every operation, while a table lock holds each statement past the
	// pool's statement timeout. Every roles statement reads `roles` or
	// `staff_branches`, and so does the permission guard's own query, so these
	// requests may stop in the guard before they reach a handler. What the check
	// proves is that a database timeout on this route family is a 503 with
	// Retry-After, wherever it happens; it does not prove each handler's own
	// statements map the timeout (the handlers share httpx.Handle).
	short := slowPool(t, pool)
	busy := newServer(t, short, mailer.None{Logger: quietLog()})
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), `lock table roles in access exclusive mode`); err != nil {
		t.Fatal(err)
	}
	bx := x.at(busy.URL)
	for _, c := range []call{
		{method: "GET", path: permissionsBase},
		{method: "GET", path: rolesBase},
		{method: "GET", path: rolesBase + "/" + cashierRoleID},
		{method: "POST", path: rolesBase, body: newBody},
		{method: "PATCH", path: rolesBase + "/" + cashierRoleID, body: map[string]any{"version": 1, "name": "Slow"}},
		{method: "DELETE", path: rolesBase + "/" + noRole},
		{method: "PUT", path: assignment, body: assign},
		{method: "DELETE", path: assignment},
	} {
		c.session, c.want = session, 503
		if c.method != "GET" {
			c.header = hdr
		}
		res := bx.do(c)
		if res.header.Get("Retry-After") == "" {
			t.Errorf("%s %s: 503 without Retry-After", c.method, c.path)
		}
	}

	x.requireExercised([]string{permissionsBase, rolesBase, staffBase + "/{staffId}/branches/"}, notExercisedRoles)
}

// signInWith signs in a new staff member who holds only perms, in both
// branches.
func signInWith(t *testing.T, pool *pgxpool.Pool, x *exerciser, perms ...string) (string, string) {
	t.Helper()
	roleID, staffID := uuid.New(), uuid.New()
	email := "limited-" + staffID.String() + "@backroom.test"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into roles (id, name, permissions) values ($1, $2, $3)`, []any{roleID, "limited " + roleID.String(), perms}},
		{`insert into staff (id, email, name, password_hash) select $1, $2, 'Limited', password_hash from staff where email = 'owner@backroom.test'`, []any{staffID, email}},
		{`insert into staff_branches (id, staff_id, branch_id, role_id) select gen_random_uuid(), $1, id, $2 from branches`, []any{staffID, roleID}},
	} {
		if _, err := pool.Exec(context.Background(), q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	return signIn(t, x, email)
}
