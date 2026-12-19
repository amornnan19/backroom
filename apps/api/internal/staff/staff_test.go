package staff_test

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/perm"
)

const (
	staffPath    = "/api/v1/staff"
	branchesPath = "/api/v1/branches"

	managerStaff = "01940300-0000-7000-8000-000000000002" // manager.bkk
	formerStaff  = "01940300-0000-7000-8000-000000000006" // inactive, cashier in BKK
	unknownStaff = "01940300-0000-7000-8000-0000000000ff"
)

func filters(s string) string { return "?filters=" + url.QueryEscape(s) }

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *env) versionOfStaff(id string) int {
	return e.count(`select version from staff where id = $1`, id)
}

func (e *env) isActive(id string) bool {
	e.t.Helper()
	var active bool
	if err := e.pool.QueryRow(context.Background(), `select is_active from staff where id = $1`, id).Scan(&active); err != nil {
		e.t.Fatal(err)
	}
	return active
}

func TestListShapeAndSensitiveFields(t *testing.T) {
	e := newEnv(t)
	res := e.owner().get(staffPath)
	wantStatus(t, "list", res, 200)
	rows := res.rows()
	if len(rows) != 6 || res.json()["total"] != float64(6) {
		t.Fatalf("%d rows, total %v, want the 6 seeded", len(rows), res.json()["total"])
	}
	first := rows[0].(map[string]any)
	if first["name"] != "Chai Cashier (BKK)" {
		t.Errorf("the default order is by name, first row %v", first["name"])
	}
	for _, row := range rows {
		m := row.(map[string]any)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if got := strings.Join(keys, ","); got != "branches,created_at,email,id,is_active,locale,name,updated_at,version" {
			t.Fatalf("row keys %s", got)
		}
	}
	if strings.Contains(string(res.body), "password") || strings.Contains(string(res.body), "session") {
		t.Errorf("the list mentions a password or a session: %.300s", res.body)
	}
	var owner map[string]any
	for _, row := range rows {
		if row.(map[string]any)["email"] == "owner@backroom.test" {
			owner = row.(map[string]any)
		}
	}
	branches := owner["branches"].([]any)
	if len(branches) != 2 {
		t.Fatalf("owner branches: %v", branches)
	}
	b := branches[0].(map[string]any)
	br, role := b["branch"].(map[string]any), b["role"].(map[string]any)
	if br["code"] != "BKK" || br["is_active"] != true || role["name"] != "owner" || role["id"] != ownerRole || b["version"] != float64(1) {
		t.Errorf("first assignment of the owner: %v", b)
	}
	if got := branches[1].(map[string]any)["branch"].(map[string]any)["code"]; got != "CNX" {
		t.Errorf("assignments are ordered by branch code, second is %v", got)
	}
}

// A page is served with one statement for the assignments of all its rows,
// not one per row.
func TestListLoadsAssignmentsInOneStatement(t *testing.T) {
	var calls atomic.Int64
	e := newEnv(t, func(cfg *pgxpool.Config) {
		cfg.ConnConfig.Tracer = &countTracer{needle: "ListStaffAssignments", n: &calls}
	})
	for range 25 {
		e.staff(map[string]string{bkk: cashierRole, cnx: managerRole})
	}
	o := e.owner()
	calls.Store(0)
	res := o.get(staffPath + "?per_page=20")
	wantStatus(t, "page", res, 200)
	if len(res.rows()) != 20 {
		t.Fatalf("%d rows, want 20", len(res.rows()))
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("%d assignment statements for a 20-row page, want 1", n)
	}
	withBranches := 0
	for _, row := range res.rows() {
		if len(row.(map[string]any)["branches"].([]any)) > 0 {
			withBranches++
		}
	}
	if withBranches < 15 {
		t.Errorf("only %d of 20 rows carry their assignments", withBranches)
	}
}

type countTracer struct {
	needle string
	n      *atomic.Int64
}

func (c *countTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, c.needle) {
		c.n.Add(1)
	}
	return ctx
}

func (c *countTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestListFiltersSortAndIds(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	inactive := o.get(staffPath + filters(`[{"field":"is_active","operator":"eq","value":false}]`))
	wantStatus(t, "inactive", inactive, 200)
	if rows := inactive.rows(); len(rows) != 1 || rows[0].(map[string]any)["id"] != formerStaff {
		t.Errorf("inactive filter: %v", rows)
	}
	byName := o.get(staffPath + filters(`[{"operator":"or","value":[{"field":"name","operator":"contains","value":"manager"},{"field":"email","operator":"contains","value":"former"}]}]`))
	wantStatus(t, "name or email", byName, 200)
	if byName.json()["total"] != float64(3) {
		t.Errorf("name or email: total %v, want 3", byName.json()["total"])
	}
	desc := o.get(staffPath + "?sort=-name&per_page=1")
	if rows := desc.rows(); len(rows) != 1 || rows[0].(map[string]any)["name"] != "Olivia Owner" {
		t.Errorf("sort -name: %v", rows)
	}
	many := o.get(staffPath + "?ids=" + managerStaff + "," + formerStaff)
	wantStatus(t, "ids", many, 200)
	if len(many.rows()) != 2 {
		t.Errorf("ids: %d rows", len(many.rows()))
	}
	wantStatus(t, "a field that is not listed", o.get(staffPath+"?sort=password_hash"), 422)
	wantStatus(t, "filter on a field that is not listed", o.get(staffPath+filters(`[{"field":"password_hash","operator":"eq","value":"x"}]`)), 422)
}

func TestShow(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	res := o.get(staffPath + "/" + managerStaff)
	wantStatus(t, "show", res, 200)
	if res.data()["email"] != "manager.bkk@backroom.test" || len(res.data()["branches"].([]any)) != 1 {
		t.Errorf("show: %v", res.data())
	}
	wantStatus(t, "unknown", o.get(staffPath+"/"+unknownStaff), 404)
	wantStatus(t, "malformed", o.get(staffPath+"/nope"), 404)
}

func TestRoutesNeedTheirPermission(t *testing.T) {
	e := newEnv(t)
	nobody := e.login(map[string]string{bkk: e.role("nothing")})
	wantStatus(t, "list", nobody.get(staffPath), 403)
	wantStatus(t, "show", nobody.get(staffPath+"/"+managerStaff), 403)
	wantStatus(t, "patch", nobody.send(http.MethodPatch, staffPath+"/"+managerStaff, map[string]any{"version": 1, "name": "X"}, nil), 403)
	wantStatus(t, "branches", nobody.get(branchesPath), 403)
	lister := e.login(map[string]string{bkk: e.role("lister", perm.StaffList, "staff:show")})
	wantStatus(t, "list with staff:list", lister.get(staffPath), 200)
	wantStatus(t, "patch without staff:edit", lister.send(http.MethodPatch, staffPath+"/"+managerStaff, map[string]any{"version": 1, "name": "X"}, nil), 403)
	wantStatus(t, "no route creates or deletes staff", e.owner().send(http.MethodPost, staffPath, map[string]any{"email": "x@backroom.test"}, nil), 405)
	wantStatus(t, "delete", e.owner().send(http.MethodDelete, staffPath+"/"+managerStaff, nil, nil), 405)
}

func TestBranches(t *testing.T) {
	e := newEnv(t)
	e.exec(`update branches set is_active = false where code = 'CNX'`)
	lister := e.login(map[string]string{bkk: e.role("brancher", "branches:list")})
	res := lister.get(branchesPath)
	wantStatus(t, "branches", res, 200)
	rows := res.rows()
	if len(rows) != 2 || rows[0].(map[string]any)["code"] != "BKK" || rows[1].(map[string]any)["code"] != "CNX" || rows[1].(map[string]any)["is_active"] != false {
		t.Errorf("branches: %v", rows)
	}
}

func TestRename(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	patch := func(body map[string]any) resp { return o.send(http.MethodPatch, staffPath+"/"+managerStaff, body, nil) }
	res := patch(map[string]any{"version": 1, "name": "  Mali Renamed  "})
	wantStatus(t, "rename", res, 200)
	if res.data()["name"] != "Mali Renamed" || res.data()["version"] != float64(2) || res.data()["is_active"] != true {
		t.Errorf("renamed: %v", res.data())
	}
	if len(res.data()["branches"].([]any)) != 1 {
		t.Errorf("the response lost the assignments: %v", res.data())
	}
	stale := patch(map[string]any{"version": 1, "name": "Again"})
	wantStatus(t, "stale version", stale, 409)
	wantStatus(t, "unknown staff", o.send(http.MethodPatch, staffPath+"/"+unknownStaff, map[string]any{"version": 1, "name": "X"}, nil), 404)
	wantField(t, "empty name", patch(map[string]any{"version": 2, "name": "   "}), "name", "is required")
	wantField(t, "long name", patch(map[string]any{"version": 2, "name": strings.Repeat("a", 101)}), "name", "must be at most 100 characters")
	wantField(t, "control character", patch(map[string]any{"version": 2, "name": "a\x07b"}), "name", "contains invalid characters")
	wantField(t, "no version", patch(map[string]any{"name": "X"}), "version", "is required")
	if got := e.versionOfStaff(managerStaff); got != 2 {
		t.Errorf("version %d after the refused calls, want 2", got)
	}
	if res := patch(map[string]any{"version": 2, "email": "x@backroom.test"}); res.status != 400 {
		t.Errorf("the email is not editable: status %d", res.status)
	}
}

// A signed-in member of staff, with a live session and an open reset link.
func (e *env) withResetLink(u *user) {
	e.t.Helper()
	e.exec(`insert into password_resets (id, staff_id, token_hash, expires_at) values (gen_random_uuid(), $1, decode(md5(random()::text) || md5(random()::text), 'hex'), now() + interval '1 hour')`, u.id)
}

func TestDeactivateSignsTheMemberOutAtOnceAndReactivateMakesNoSession(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	target := e.login(map[string]string{bkk: cashierRole})
	e.withResetLink(target)
	wantStatus(t, "the target is signed in", target.get("/api/v1/auth/me"), 200)
	if e.count(`select count(*) from sessions where staff_id = $1`, target.id) != 1 {
		t.Fatal("the target has no session to start with")
	}

	res := o.send(http.MethodPatch, staffPath+"/"+target.id, map[string]any{"version": 1, "is_active": false}, nil)
	wantStatus(t, "deactivate", res, 200)
	if res.data()["is_active"] != false || res.data()["version"] != float64(2) {
		t.Errorf("deactivated: %v", res.data())
	}
	// Before the target makes another request: a request of theirs would delete
	// the session of an inactive member by itself, so this is the deactivation's
	// own doing.
	if n := e.count(`select count(*) from sessions where staff_id = $1`, target.id); n != 0 {
		t.Errorf("%d sessions left", n)
	}
	wantStatus(t, "the next request of the target", target.get("/api/v1/auth/me"), 401)
	if n := e.count(`select count(*) from password_resets where staff_id = $1 and used_at is null`, target.id); n != 0 {
		t.Errorf("%d reset links still open", n)
	}
	login := target.send(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": target.email, "password": "backroom-dev-password"}, nil)
	wantStatus(t, "sign-in while inactive", login, 401)

	back := o.send(http.MethodPatch, staffPath+"/"+target.id, map[string]any{"version": 2, "is_active": true}, nil)
	wantStatus(t, "reactivate", back, 200)
	if back.data()["is_active"] != true {
		t.Errorf("reactivated: %v", back.data())
	}
	if n := e.count(`select count(*) from sessions where staff_id = $1`, target.id); n != 0 {
		t.Errorf("reactivating made %d sessions", n)
	}
	wantStatus(t, "the old session stays dead", target.get("/api/v1/auth/me"), 401)
	wantStatus(t, "sign in again", (&user{e: e, id: target.id, email: target.email}).signIn().get("/api/v1/auth/me"), 200)
}

func TestNobodyDeactivatesThemselves(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	res := o.send(http.MethodPatch, staffPath+"/"+o.id, map[string]any{"version": 1, "is_active": false}, nil)
	wantField(t, "self", res, "is_active", "you cannot deactivate yourself")
	if !e.isActive(o.id) || e.versionOfStaff(o.id) != 1 {
		t.Error("the refused call changed the owner")
	}
	wantStatus(t, "renaming oneself is fine", o.send(http.MethodPatch, staffPath+"/"+o.id, map[string]any{"version": 1, "name": "Olivia"}, nil), 200)
}

// The caller may edit staff but holds less than the owner: deactivating the
// owner is refused and changes nothing, while the owner may deactivate them.
func TestNobodyChangesSomeoneWhoHoldsMore(t *testing.T) {
	e := newEnv(t)
	small := e.role("staff admin", perm.StaffEdit, perm.StaffList)
	admin := e.login(map[string]string{bkk: small})
	owner := e.owner()
	// A session of the owner, to see it survives.
	wantStatus(t, "the owner is signed in", owner.get("/api/v1/auth/me"), 200)

	res := admin.send(http.MethodPatch, staffPath+"/"+ownerStaff, map[string]any{"version": 1, "is_active": false}, nil)
	wantField(t, "deactivate the owner", res, "is_active", "holds a permission you do not hold")
	if !e.isActive(ownerStaff) || e.versionOfStaff(ownerStaff) != 1 {
		t.Error("the refused call changed the owner")
	}
	if e.count(`select count(*) from sessions where staff_id = $1`, ownerStaff) == 0 {
		t.Error("the refused call deleted the owner's sessions")
	}
	wantStatus(t, "the owner still works", owner.get("/api/v1/auth/me"), 200)

	// Renaming is not an activation change.
	wantStatus(t, "rename the owner", admin.send(http.MethodPatch, staffPath+"/"+ownerStaff, map[string]any{"version": 1, "name": "Boss"}, nil), 200)
	// Not changing is_active is not refused either.
	wantStatus(t, "is_active unchanged", admin.send(http.MethodPatch, staffPath+"/"+ownerStaff, map[string]any{"version": 2, "is_active": true}, nil), 200)

	// The other way round: the owner holds everything the admin holds.
	wantStatus(t, "the owner deactivates the admin", owner.send(http.MethodPatch, staffPath+"/"+admin.id, map[string]any{"version": 1, "is_active": false}, nil), 200)
}

func TestReactivatingSomeoneWhoHoldsMoreIsRefused(t *testing.T) {
	e := newEnv(t)
	// The former staff member is a cashier in BKK; the caller holds none of that.
	bare := e.login(map[string]string{bkk: e.role("only staff edit", perm.StaffEdit)})
	wantField(t, "reactivate", bare.send(http.MethodPatch, staffPath+"/"+formerStaff, map[string]any{"version": 1, "is_active": true}, nil), "is_active", "holds a permission you do not hold")
	if e.isActive(formerStaff) {
		t.Error("the refused call reactivated the member")
	}
	cashierPerms := e.permissionsOf(cashierRole)
	enough := e.login(map[string]string{bkk: e.role("cashier plus edit", append(cashierPerms, perm.StaffEdit)...)})
	wantStatus(t, "reactivate with enough", enough.send(http.MethodPatch, staffPath+"/"+formerStaff, map[string]any{"version": 1, "is_active": true}, nil), 200)
}

// Each of two managers deactivates the other at the same moment. They hold the
// same, so decision 7 lets both through; the lockout check, under the roles
// lock, must refuse the second. Never both succeed.
func TestTwoManagersCannotDeactivateEachOther(t *testing.T) {
	e := newEnv(t)
	e.exec(`update staff set is_active = false where id = $1`, ownerStaff)
	role := e.role("two managers", perm.RolesEdit, perm.StaffEdit)
	a := e.login(map[string]string{bkk: role})
	b := e.login(map[string]string{bkk: role})
	for round := 1; round <= 20; round++ {
		e.exec(`update staff set is_active = true where id in ($1, $2)`, a.id, b.id)
		a.signIn()
		b.signIn()
		va, vb := e.versionOfStaff(a.id), e.versionOfStaff(b.id)
		var wg sync.WaitGroup
		start := make(chan struct{})
		got := make([]int, 2)
		for i, c := range []struct {
			by     *user
			target string
			v      int
		}{{a, b.id, vb}, {b, a.id, va}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[i] = c.by.send(http.MethodPatch, staffPath+"/"+c.target, map[string]any{"version": c.v, "is_active": false}, nil).status
			}()
		}
		close(start)
		wg.Wait()
		if got[0] == 200 && got[1] == 200 {
			t.Fatalf("round %d: both deactivations succeeded", round)
		}
		if n := e.count(`select count(*) from staff where id in ($1, $2) and is_active`, a.id, b.id); n == 0 {
			t.Fatalf("round %d: nobody is left to manage roles and staff (statuses %v)", round, got)
		}
	}
}

// A sign-in racing a deactivation never leaves a usable session behind.
func TestLoginRacingADeactivationNeverLeavesASession(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	target := e.staff(map[string]string{bkk: cashierRole})
	for round := 1; round <= 50; round++ {
		e.exec(`update staff set is_active = true where id = $1`, target.id)
		e.exec(`delete from sessions where staff_id = $1`, target.id)
		version := e.versionOfStaff(target.id)
		fresh := &user{e: e, id: target.id, email: target.email}
		var wg sync.WaitGroup
		start := make(chan struct{})
		var login, deact resp
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			login = fresh.send(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": target.email, "password": "backroom-dev-password"}, nil)
		}()
		go func() {
			defer wg.Done()
			<-start
			deact = o.send(http.MethodPatch, staffPath+"/"+target.id, map[string]any{"version": version, "is_active": false}, nil)
		}()
		close(start)
		wg.Wait()
		if deact.status != 200 {
			t.Fatalf("round %d: deactivate: %d %s", round, deact.status, deact.body)
		}
		if n := e.count(`select count(*) from sessions where staff_id = $1`, target.id); n != 0 {
			t.Fatalf("round %d: an inactive member has %d sessions (login answered %d)", round, n, login.status)
		}
	}
}

// A refusal after the write rolls all of it back: the row, the sessions and the
// reset links.
func TestARefusedDeactivationChangesNothing(t *testing.T) {
	e := newEnv(t)
	small := e.role("staff admin", perm.StaffEdit)
	admin := e.login(map[string]string{bkk: small})
	owner := e.owner()
	e.withResetLink(owner)
	before := e.versionOfStaff(ownerStaff)
	wantStatus(t, "refused", admin.send(http.MethodPatch, staffPath+"/"+ownerStaff, map[string]any{"version": before, "name": "Changed", "is_active": false}, nil), 422)
	if e.versionOfStaff(ownerStaff) != before || !e.isActive(ownerStaff) {
		t.Error("the row changed")
	}
	var name string
	if err := e.pool.QueryRow(context.Background(), `select name from staff where id = $1`, ownerStaff).Scan(&name); err != nil || name == "Changed" {
		t.Errorf("the rename of a refused call was kept: %q %v", name, err)
	}
	if e.count(`select count(*) from sessions where staff_id = $1`, ownerStaff) == 0 {
		t.Error("the sessions were deleted")
	}
	if e.count(`select count(*) from password_resets where staff_id = $1 and used_at is null`, ownerStaff) != 1 {
		t.Error("the reset link was marked used")
	}
}

// assignmentOf returns the assignment of a member's row in a branch code.
func assignmentOf(t *testing.T, member map[string]any, code string) map[string]any {
	t.Helper()
	for _, b := range member["branches"].([]any) {
		a := b.(map[string]any)
		if a["branch"].(map[string]any)["code"] == code {
			return a
		}
	}
	t.Fatalf("no assignment in %s: %v", code, member["branches"])
	return nil
}

// Each assignment says whether the caller may change it and, if not, why.
func TestAssignmentsSayWhetherTheCallerMayChangeThem(t *testing.T) {
	e := newEnv(t)
	// Staff admin in BKK only, holding less than a cashier.
	admin := e.login(map[string]string{bkk: e.role("staff admin", perm.StaffEdit, perm.StaffList, "staff:show")})
	// A member the admin may manage in BKK, and who is also in CNX.
	small := e.staff(map[string]string{bkk: e.role("small", perm.StaffList), cnx: cashierRole})

	want := func(who *user, member map[string]any, code string, editable bool, reason any) {
		t.Helper()
		a := assignmentOf(t, member, code)
		if a["editable"] != editable || a["reason"] != reason {
			t.Errorf("%s as %s: editable %v reason %v, want %v %v", code, who.email, a["editable"], a["reason"], editable, reason)
		}
	}
	for _, member := range []map[string]any{
		admin.get(staffPath + "/" + small.id).data(),
		func() map[string]any {
			for _, r := range admin.get(staffPath).rows() {
				if r.(map[string]any)["id"] == small.id {
					return r.(map[string]any)
				}
			}
			t.Fatal("small is not in the list")
			return nil
		}(),
	} {
		want(admin, member, "BKK", true, nil)
		want(admin, member, "CNX", false, "not_in_branch")
	}

	owner := admin.get(staffPath + "/" + ownerStaff).data()
	want(admin, owner, "BKK", false, "holds_more")
	want(admin, owner, "CNX", false, "not_in_branch")

	own := admin.get(staffPath + "/" + admin.id).data()
	want(admin, own, "BKK", false, "self")

	o := e.owner()
	for _, code := range []string{"BKK", "CNX"} {
		want(o, o.get(staffPath+"/"+small.id).data(), code, true, nil)
	}
	want(o, o.get(staffPath+"/"+ownerStaff).data(), "BKK", false, "self")
	// A rename's answer carries the same fields.
	res := o.send(http.MethodPatch, staffPath+"/"+small.id, map[string]any{"version": 1, "name": "Renamed"}, nil)
	wantStatus(t, "rename", res, 200)
	want(o, res.data(), "BKK", true, nil)
}

// Deactivating a member closes the invitations they sent, and only theirs.
func TestDeactivatingAMemberRevokesTheirOpenInvitations(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	inviter := e.login(map[string]string{bkk: managerRole})
	theirs, ours := strings.Repeat("i", 43), strings.Repeat("o", 43) // the shape of a token
	insert := func(from, email, token string) {
		sum := sha256.Sum256([]byte(token))
		e.exec(`insert into invitations (email, name, branch_id, role_id, invited_by, token_hash, expires_at)
			values ($1, 'Invited', $2, $3, $4, $5, now() + interval '7 days')`, email, bkk, cashierRole, from, sum[:])
	}
	insert(inviter.id, "theirs@backroom.test", theirs)
	insert(ownerStaff, "ours@backroom.test", ours)
	lookup := func(token string) int {
		return (&user{e: e}).send(http.MethodPost, "/api/v1/auth/invitations/lookup", map[string]any{"token": token}, nil).status
	}
	if lookup(theirs) != 200 || lookup(ours) != 200 {
		t.Fatalf("both tokens should work before: %d %d", lookup(theirs), lookup(ours))
	}
	wantStatus(t, "deactivate", o.send(http.MethodPatch, staffPath+"/"+inviter.id, map[string]any{"version": 1, "is_active": false}, nil), 200)
	if got := lookup(theirs); got != 404 {
		t.Errorf("the deactivated member's invitation answers %d, want 404", got)
	}
	if got := lookup(ours); got != 200 {
		t.Errorf("another member's invitation answers %d, want 200", got)
	}
	if n := e.count(`select count(*) from invitations where invited_by = $1 and revoked_at is not null`, inviter.id); n != 1 {
		t.Errorf("%d invitations revoked", n)
	}
}
