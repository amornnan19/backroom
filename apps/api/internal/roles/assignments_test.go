package roles_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
	"github.com/amornnan19/backroom/apps/api/internal/roles"
)

func assignPath(staff, branch string) string {
	return "/api/v1/staff/" + staff + "/branches/" + branch
}

// roleIn returns the role a staff member holds in a branch, "" for none.
func (e *env) roleIn(staff, branch string) string {
	e.t.Helper()
	var id string
	err := e.pool.QueryRow(e.t.Context(), `select coalesce((select role_id::text from staff_branches where staff_id = $1 and branch_id = $2), '')`, staff, branch).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestAssignReplaceAndRemove(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	target := e.staff(nil)
	body := func(role string) map[string]any { return map[string]any{"role_id": role} }

	created := o.send(http.MethodPut, assignPath(target.id, bkk), body(cashierRole), nil)
	wantStatus(t, "create", created, 200)
	role, _ := created.data()["role"].(map[string]any)
	if created.data()["staff_id"] != target.id || created.data()["branch_id"] != bkk || role["id"] != cashierRole || role["name"] != "cashier" || created.data()["version"] != float64(1) {
		t.Errorf("created %v", created.data())
	}
	replaced := o.send(http.MethodPut, assignPath(target.id, bkk), body(managerRole), nil)
	wantStatus(t, "replace", replaced, 200)
	if replaced.data()["version"] != float64(2) || e.roleIn(target.id, bkk) != managerRole {
		t.Errorf("replaced %v, role %s", replaced.data(), e.roleIn(target.id, bkk))
	}
	removed := o.send(http.MethodDelete, assignPath(target.id, bkk), nil, nil)
	wantStatus(t, "remove", removed, 200)
	if e.roleIn(target.id, bkk) != "" {
		t.Error("the assignment is still there")
	}
	wantStatus(t, "remove again", o.send(http.MethodDelete, assignPath(target.id, bkk), nil, nil), 404)
}

func TestAssignmentValidationAndUnknownIds(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	target := e.staff(nil)
	put := func(staff, branch string, body any) resp {
		return o.send(http.MethodPut, assignPath(staff, branch), body, nil)
	}

	wantField(t, "unknown role", put(target.id, bkk, map[string]any{"role_id": missing}), "role_id", "does not exist")
	wantField(t, "no role_id", put(target.id, bkk, map[string]any{}), "role_id", "is required")
	wantField(t, "malformed role_id", put(target.id, bkk, map[string]any{"role_id": "nope"}), "role_id", "must be a valid uuid")
	wantStatus(t, "unknown staff", put("01940300-0000-7000-8000-0000000000ff", bkk, map[string]any{"role_id": cashierRole}), 404)
	wantStatus(t, "malformed staff id", put("nope", bkk, map[string]any{"role_id": cashierRole}), 404)
	wantStatus(t, "unknown branch", put(target.id, "01940100-0000-7000-8000-0000000000ff", map[string]any{"role_id": cashierRole}), 403)
	wantStatus(t, "malformed branch id", put(target.id, "nope", map[string]any{"role_id": cashierRole}), 403)
	wantStatus(t, "unknown staff on delete", o.send(http.MethodDelete, assignPath("01940300-0000-7000-8000-0000000000ff", bkk), nil, nil), 404)
	if e.roleIn(target.id, bkk) != "" {
		t.Error("a refused call assigned a role")
	}
}

// staff:edit is needed in the branch of the path, not in some other branch.
func TestAssignmentNeedsStaffEditInThatBranch(t *testing.T) {
	e := newEnv(t)
	staffer := e.role("staffer", perm.StaffEdit)
	caller := e.login(map[string]string{cnx: staffer, bkk: e.role("nothing")})
	target := e.staff(nil)
	body := map[string]any{"role_id": cashierRole}

	wantStatus(t, "held only in the other branch", caller.send(http.MethodPut, assignPath(target.id, bkk), body, nil), 403)
	wantStatus(t, "held only in the other branch (delete)", caller.send(http.MethodDelete, assignPath(target.id, bkk), nil, nil), 403)
	// The header does not change it.
	wantStatus(t, "the header names the right branch", caller.send(http.MethodPut, assignPath(target.id, bkk), body, caller.in(cnx)), 403)
	// In the right branch the role must still be one the caller may give.
	wantField(t, "a role that grants more than the caller holds", caller.send(http.MethodPut, assignPath(target.id, cnx), body, nil), "role_id", "grants a permission you do not hold")
	small := e.role("small", perm.StaffEdit)
	wantStatus(t, "a role within the caller's permissions", caller.send(http.MethodPut, assignPath(target.id, cnx), map[string]any{"role_id": small}, nil), 200)
	if e.roleIn(target.id, bkk) != "" {
		t.Error("a refused call assigned a role in the other branch")
	}
}

func TestNoEscalationThroughAnAssignment(t *testing.T) {
	e := newEnv(t)
	// The manager (BKK) may edit staff only if a role says so: build one.
	mid := e.role("mid", perm.StaffEdit, "products:list")
	caller := e.login(map[string]string{bkk: mid})
	target := e.staff(nil)
	wide := e.role("wide", "products:list", "products:create")

	wantField(t, "assigning a role with a permission the caller lacks", caller.send(http.MethodPut, assignPath(target.id, bkk), map[string]any{"role_id": wide}, nil), "role_id", "grants a permission you do not hold")
	if e.roleIn(target.id, bkk) != "" {
		t.Error("the refused assignment was stored")
	}
	narrow := e.role("narrow", "products:list")
	wantStatus(t, "assigning a narrower role", caller.send(http.MethodPut, assignPath(target.id, bkk), map[string]any{"role_id": narrow}, nil), 200)
}

func TestNobodyChangesTheirOwnAssignment(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	for _, branch := range []string{bkk, cnx} {
		wantField(t, "replace own", o.send(http.MethodPut, assignPath(o.id, branch), map[string]any{"role_id": ownerRole}, nil), "role_id", "you cannot change your own role")
		wantField(t, "remove own", o.send(http.MethodDelete, assignPath(o.id, branch), nil, nil), "role_id", "you cannot change your own role")
	}
	if e.roleIn(o.id, bkk) != ownerRole {
		t.Error("the owner's role changed")
	}
}

// Nobody locked out through an assignment: one member is the only manager and
// somebody who may only edit staff removes or demotes them. The manager holds
// staff:edit in BKK and roles:edit in CNX, so the caller (who holds
// staff:edit in BKK) holds everything the manager has there and may change it,
// yet is no manager themselves.
func TestAnAssignmentCannotLeaveNobodyManagingRolesAndStaff(t *testing.T) {
	e := newEnv(t)
	e.exec(`update staff set is_active = false where id = $1`, ownerStaff) // no longer a manager
	manager := e.staff(map[string]string{bkk: e.role("staff only", perm.StaffEdit), cnx: e.role("roles only", perm.RolesEdit)})
	staffOnly := e.roleIn(manager.id, bkk)
	staffer := e.role("staffer", perm.StaffEdit, "staff:list")
	caller := e.login(map[string]string{bkk: staffer})
	lister := e.role("lister", "staff:list")
	const refusal = "would leave nobody able to manage roles and staff"

	wantField(t, "demoting the only manager", caller.send(http.MethodPut, assignPath(manager.id, bkk), map[string]any{"role_id": lister}, nil), "role_id", refusal)
	wantField(t, "removing the only manager", caller.send(http.MethodDelete, assignPath(manager.id, bkk), nil, nil), "role_id", refusal)
	if e.roleIn(manager.id, bkk) != staffOnly {
		t.Error("a refused call changed the manager's role")
	}
	// A second manager makes the same call fine.
	e.assign(e.staff(nil).id, bkk, ownerRole)
	wantStatus(t, "another manager exists", caller.send(http.MethodDelete, assignPath(manager.id, bkk), nil, nil), 200)
}

// Nobody changes someone who holds more than they do: what the target's
// current role in the branch grants must all be held by the caller's role in
// that branch, for a replace and for a remove.
func TestNobodyChangesSomeoneWhoHoldsMore(t *testing.T) {
	e := newEnv(t)
	small := e.role("small admin", perm.StaffEdit, "products:list")
	caller := e.login(map[string]string{bkk: small})
	holdsMore := e.staff(map[string]string{bkk: e.role("big", perm.StaffEdit, "products:list", "products:create")})
	holdsLess := e.staff(map[string]string{bkk: e.role("tiny", "products:list")})
	holdsSame := e.staff(map[string]string{bkk: e.role("same", perm.StaffEdit, "products:list")})
	harmless := e.role("harmless", "products:list")
	// The target holds more in CNX only: the comparison is in the branch of the change.
	elsewhere := e.staff(map[string]string{bkk: e.role("tiny two", "products:list"), cnx: ownerRole})
	bigRole := e.roleIn(holdsMore.id, bkk)

	const refusal = "holds a permission you do not hold"
	wantField(t, "replace", caller.send(http.MethodPut, assignPath(holdsMore.id, bkk), map[string]any{"role_id": harmless}, nil), "role_id", refusal)
	wantField(t, "remove", caller.send(http.MethodDelete, assignPath(holdsMore.id, bkk), nil, nil), "role_id", refusal)
	if e.roleIn(holdsMore.id, bkk) != bigRole {
		t.Error("a refused call changed the assignment")
	}
	wantStatus(t, "replace someone who holds less", caller.send(http.MethodPut, assignPath(holdsLess.id, bkk), map[string]any{"role_id": harmless}, nil), 200)
	wantStatus(t, "remove someone who holds the same", caller.send(http.MethodDelete, assignPath(holdsSame.id, bkk), nil, nil), 200)
	wantStatus(t, "replace where the target holds more only elsewhere", caller.send(http.MethodPut, assignPath(elsewhere.id, bkk), map[string]any{"role_id": harmless}, nil), 200)
	wantStatus(t, "give a role to someone with no assignment there", caller.send(http.MethodPut, assignPath(e.staff(nil).id, bkk), map[string]any{"role_id": harmless}, nil), 200)
	// The owner holds everything.
	wantStatus(t, "the owner changes the big one", e.owner().send(http.MethodPut, assignPath(holdsMore.id, bkk), map[string]any{"role_id": harmless}, nil), 200)
}

// Two changes that are each fine alone but together leave nobody able to
// manage roles and staff: exactly one is refused. 20 rounds.
func TestConcurrentUpdatesCannotLockEveryoneOut(t *testing.T) {
	e := newEnv(t)
	e.exec(`update staff set is_active = false where id = $1`, ownerStaff)
	roleA := e.role("manager A", perm.RolesEdit, perm.StaffEdit)
	roleB := e.role("manager B", perm.RolesEdit, perm.StaffEdit)
	e.staff(map[string]string{bkk: roleA})
	e.staff(map[string]string{cnx: roleB})
	// The caller may edit roles but is not a manager (no staff:edit).
	admin := e.login(map[string]string{bkk: e.role("role admin", perm.RolesEdit)})

	for round := 1; round <= 20; round++ {
		e.setPermissions(roleA, perm.RolesEdit, perm.StaffEdit)
		e.setPermissions(roleB, perm.RolesEdit, perm.StaffEdit)
		versions := map[string]int{roleA: e.versionOf(roleA), roleB: e.versionOf(roleB)}
		var wg sync.WaitGroup
		start := make(chan struct{})
		got := make([]int, 2)
		for i, role := range []string{roleA, roleB} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[i] = admin.send(http.MethodPatch, rolesPath+"/"+role, map[string]any{"version": versions[role], "permissions": []string{perm.StaffEdit}}, nil).status
			}()
		}
		close(start)
		wg.Wait()
		if !(got[0] == 200 && got[1] == 422) && !(got[0] == 422 && got[1] == 200) {
			t.Fatalf("round %d: statuses %v, want one 200 and one 422", round, got)
		}
	}
}

// Writes to the same role: two renames with the same version, one wins.
func TestConcurrentSameVersionUpdatesOneWins(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	id := e.role("racer", "stock:list")
	var wg sync.WaitGroup
	got := make([]int, 2)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = o.send(http.MethodPatch, rolesPath+"/"+id, map[string]any{"version": 1, "permissions": []string{"stock:show"}}, nil).status
		}()
	}
	wg.Wait()
	if !(got[0] == 200 && got[1] == 409) && !(got[0] == 409 && got[1] == 200) {
		t.Errorf("statuses %v, want one 200 and one 409", got)
	}
}

// The guard checks staff:edit before the transaction; the assignment calls
// check it again inside it, in case the caller's assignment changed between.
func TestTheAssignmentRechecksStaffEditInsideTheTransaction(t *testing.T) {
	e := newEnv(t)
	caller := e.staff(map[string]string{bkk: e.role("nothing", perm.RolesEdit), cnx: e.role("staffer", perm.StaffEdit)})
	id := uuid.MustParse(caller.id)
	who := auth.Identity{StaffID: id}
	call := func(branch string) ([]string, error) {
		r := httptest.NewRequest(http.MethodPut, "/", nil)
		return roles.CallerInBranch(r, dbgen.New(e.pool), who, uuid.MustParse(branch))
	}

	if _, err := call(bkk); err == nil {
		t.Error("a role without staff:edit in the branch was accepted")
	}
	if _, err := call(missing); err == nil {
		t.Error("no assignment in the branch was accepted")
	}
	got, err := call(cnx)
	if err != nil || !slices.Contains(got, perm.StaffEdit) {
		t.Errorf("a role with staff:edit: permissions %v, error %v", got, err)
	}
}
