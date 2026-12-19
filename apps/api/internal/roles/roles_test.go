package roles_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/amornnan19/backroom/apps/api/internal/perm"
)

const rolesPath = "/api/v1/roles"

func TestCatalogueEndpoint(t *testing.T) {
	e := newEnv(t)
	res := e.owner().get("/api/v1/permissions")
	wantStatus(t, "catalogue", res, 200)
	rows := res.rows()
	want := perm.Catalogue()
	if len(rows) != len(want) {
		t.Fatalf("%d resources, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		m := row.(map[string]any)
		if m["resource"] != want[i].Name {
			t.Errorf("row %d is %v, want %s", i, m["resource"], want[i].Name)
		}
		if len(m["actions"].([]any)) != len(want[i].Actions) {
			t.Errorf("%s: actions = %v, want %v", want[i].Name, m["actions"], want[i].Actions)
		}
	}
	nobody := e.login(map[string]string{bkk: e.role("nothing")})
	wantStatus(t, "without roles:list", nobody.get("/api/v1/permissions"), 403)
}

func TestRoleCRUD(t *testing.T) {
	e := newEnv(t)
	o := e.owner()

	created := o.send(http.MethodPost, rolesPath, map[string]any{"name": "  Stocker ", "permissions": []string{"stock:show", "stock:list", "stock:list"}}, nil)
	wantStatus(t, "create", created, 201)
	if created.data()["name"] != "Stocker" || !slices.Equal(created.perms(), []string{"stock:list", "stock:show"}) ||
		created.data()["version"] != float64(1) || created.data()["staff_count"] != float64(0) {
		t.Fatalf("created %v", created.data())
	}
	id := created.data()["id"].(string)

	empty := o.send(http.MethodPost, rolesPath, map[string]any{"name": "Empty"}, nil)
	wantStatus(t, "create without permissions", empty, 201)
	if got := empty.data()["permissions"]; got == nil || len(got.([]any)) != 0 {
		t.Errorf("permissions = %v, want []", got)
	}

	got := o.get(rolesPath + "/" + id)
	wantStatus(t, "get", got, 200)
	if got.data()["id"] != id {
		t.Errorf("got %v", got.data())
	}
	wantStatus(t, "get unknown", o.get(rolesPath+"/"+missing), 404)
	wantStatus(t, "get malformed", o.get(rolesPath+"/not-a-uuid"), 404)

	list := o.get(rolesPath + "?filters=" + url.QueryEscape(`[{"field":"name","operator":"contains","value":"tock"}]`))
	wantStatus(t, "list", list, 200)
	if rows := list.rows(); len(rows) != 1 || rows[0].(map[string]any)["name"] != "Stocker" {
		t.Errorf("filtered list = %v", rows)
	}
	all := o.get(rolesPath)
	wantStatus(t, "list all", all, 200)
	counts := map[string]float64{}
	for _, r := range all.rows() {
		m := r.(map[string]any)
		counts[m["name"].(string)] = m["staff_count"].(float64)
	}
	if counts["owner"] != 1 || counts["manager"] != 2 || counts["cashier"] != 3 || counts["Stocker"] != 0 {
		t.Errorf("staff_count by role = %v", counts)
	}

	patched := o.send(http.MethodPatch, rolesPath+"/"+id, map[string]any{"version": 1, "name": "Stock clerk", "permissions": []string{"stock:list"}}, nil)
	wantStatus(t, "update", patched, 200)
	if patched.data()["name"] != "Stock clerk" || patched.data()["version"] != float64(2) || !slices.Equal(patched.perms(), []string{"stock:list"}) {
		t.Errorf("updated %v", patched.data())
	}
	renamed := o.send(http.MethodPatch, rolesPath+"/"+id, map[string]any{"version": 2, "name": "Clerk"}, nil)
	wantStatus(t, "rename only", renamed, 200)
	if !slices.Equal(renamed.perms(), []string{"stock:list"}) {
		t.Errorf("an absent permissions field changed the permissions: %v", renamed.perms())
	}
	cleared := o.send(http.MethodPatch, rolesPath+"/"+id, map[string]any{"version": 3, "permissions": []string{}}, nil)
	wantStatus(t, "clear permissions", cleared, 200)
	if len(cleared.perms()) != 0 {
		t.Errorf("permissions = %v", cleared.perms())
	}

	wantStatus(t, "update unknown", o.send(http.MethodPatch, rolesPath+"/"+missing, map[string]any{"version": 1, "name": "x"}, nil), 404)
	wantStatus(t, "delete", o.send(http.MethodDelete, rolesPath+"/"+id, nil, nil), 200)
	wantStatus(t, "deleted is gone", o.get(rolesPath+"/"+id), 404)
	wantStatus(t, "delete unknown", o.send(http.MethodDelete, rolesPath+"/"+id, nil, nil), 404)
}

func TestRoleValidation(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	post := func(body any) resp { return o.send(http.MethodPost, rolesPath, body, nil) }

	wantField(t, "empty name", post(map[string]any{"name": "  "}), "name", "is required")
	wantField(t, "long name", post(map[string]any{"name": strings.Repeat("a", 61)}), "name", "must be at most 60 characters")
	wantStatus(t, "60 characters", post(map[string]any{"name": strings.Repeat("a", 60)}), 201)
	wantField(t, "control character", post(map[string]any{"name": "a\u0001b"}), "name", "contains an invalid character")
	wantField(t, "duplicate", post(map[string]any{"name": "owner"}), "name", "already exists")
	wantStatus(t, "mixed-case name", post(map[string]any{"name": "QA Tester"}), 201)
	wantField(t, "duplicate ignoring case", post(map[string]any{"name": "qa tester"}), "name", "already exists")
	wantField(t, "unknown permission", post(map[string]any{"name": "x", "permissions": []string{"stock:list", "stock:fly"}}), "permissions", "contains an unknown permission")
	wantField(t, "a permission with the wrong shape", post(map[string]any{"name": "x", "permissions": []string{"stock"}}), "permissions", "contains an unknown permission")
	wantStatus(t, "unknown field", post(map[string]any{"name": "x", "zzz": 1}), 400)

	id := post(map[string]any{"name": "Valid"}).data()["id"].(string)
	patch := func(body any) resp { return o.send(http.MethodPatch, rolesPath+"/"+id, body, nil) }
	wantField(t, "no version", patch(map[string]any{"name": "y"}), "version", "is required")
	wantField(t, "rename to a taken name", patch(map[string]any{"version": 1, "name": "owner"}), "name", "already exists")
	wantField(t, "rename to a taken name in another case", patch(map[string]any{"version": 1, "name": "qa TESTER"}), "name", "already exists")
	wantField(t, "update with an unknown permission", patch(map[string]any{"version": 1, "permissions": []string{"nope:nope"}}), "permissions", "contains an unknown permission")
	wantField(t, "blank name", patch(map[string]any{"version": 1, "name": ""}), "name", "is required")
	if v := e.versionOf(id); v != 1 {
		t.Errorf("a refused update changed the version to %d", v)
	}
}

func TestStaleVersionIsAConflictAndChangesNothing(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	id := o.send(http.MethodPost, rolesPath, map[string]any{"name": "Versioned", "permissions": []string{"stock:list"}}, nil).data()["id"].(string)
	wantStatus(t, "first", o.send(http.MethodPatch, rolesPath+"/"+id, map[string]any{"version": 1, "permissions": []string{"stock:show"}}, nil), 200)
	stale := o.send(http.MethodPatch, rolesPath+"/"+id, map[string]any{"version": 1, "name": "Changed", "permissions": []string{"stock:list"}}, nil)
	wantStatus(t, "stale", stale, 409)
	if stale.message() != "record was changed by someone else" {
		t.Errorf("message = %q", stale.message())
	}
	if got := e.permissionsOf(id); !slices.Equal(got, []string{"stock:show"}) || e.versionOf(id) != 2 {
		t.Errorf("a conflict changed the role: %v, version %d", got, e.versionOf(id))
	}
}

func TestNoEscalationOnCreate(t *testing.T) {
	e := newEnv(t)
	editor := e.role("editor", "roles:create", "roles:edit", "suppliers:list")
	u := e.login(map[string]string{bkk: editor})

	wantField(t, "a permission the caller lacks", u.send(http.MethodPost, rolesPath, map[string]any{"name": "Wide", "permissions": []string{"suppliers:list", "products:list"}}, nil),
		"permissions", "contains a permission you do not hold")
	var n int
	if err := e.pool.QueryRow(t.Context(), `select count(*) from roles where name = 'Wide'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("a refused create left %d rows (%v)", n, err)
	}
	wantStatus(t, "a subset", u.send(http.MethodPost, rolesPath, map[string]any{"name": "Narrow", "permissions": []string{"suppliers:list"}}, nil), 201)
}

func TestNoEscalationOnUpdate(t *testing.T) {
	e := newEnv(t)
	editor := e.role("editor", "roles:edit", "roles:show", "suppliers:list", "staff:edit")
	// A role the caller may edit but which holds more than the caller does.
	target := e.role("target", "suppliers:list", "products:list", "stock:list")
	u := e.login(map[string]string{bkk: editor})
	// Somebody else keeps the system manageable.
	version := e.versionOf(target)

	added := u.send(http.MethodPatch, rolesPath+"/"+target, map[string]any{"version": version, "permissions": []string{"suppliers:list", "products:list", "stock:list", "orders:list"}}, nil)
	wantField(t, "adding one the caller lacks", added, "permissions", "contains a permission you do not hold")
	if got := e.permissionsOf(target); len(got) != 3 || e.versionOf(target) != version {
		t.Errorf("a refused update changed the role: %v, version %d", got, e.versionOf(target))
	}

	// Keeping a permission the caller lacks is not adding it, and neither is
	// removing one.
	kept := u.send(http.MethodPatch, rolesPath+"/"+target, map[string]any{"version": version, "permissions": []string{"suppliers:list", "products:list"}}, nil)
	wantStatus(t, "removing one the caller lacks", kept, 200)
	if !slices.Equal(kept.perms(), []string{"products:list", "suppliers:list"}) {
		t.Errorf("permissions = %v", kept.perms())
	}
	renamed := u.send(http.MethodPatch, rolesPath+"/"+target, map[string]any{"version": version + 1, "name": "renamed"}, nil)
	wantStatus(t, "renaming a role that holds permissions the caller lacks", renamed, 200)

	// Adding one the caller does hold is allowed.
	granted := u.send(http.MethodPatch, rolesPath+"/"+target, map[string]any{"version": version + 2, "permissions": []string{"suppliers:list", "products:list", "roles:show"}}, nil)
	wantStatus(t, "adding one the caller holds", granted, 200)
	if !slices.Equal(granted.perms(), []string{"products:list", "roles:show", "suppliers:list"}) {
		t.Errorf("permissions = %v", granted.perms())
	}
}

func TestARoleInUseCannotBeDeleted(t *testing.T) {
	e := newEnv(t)
	res := e.owner().send(http.MethodDelete, rolesPath+"/"+cashierRole, nil, nil)
	wantStatus(t, "delete", res, 409)
	if res.message() != "role is assigned to staff" {
		t.Errorf("message = %q", res.message())
	}
	var n int
	if err := e.pool.QueryRow(t.Context(), `select count(*) from roles where id = $1`, cashierRole).Scan(&n); err != nil || n != 1 {
		t.Errorf("the role is gone (%d, %v)", n, err)
	}
}

// Nobody locked out: the seed has one member who can manage roles and staff.
func TestAnUpdateCannotLeaveNobodyManagingRolesAndStaff(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	v := e.versionOf(ownerRole)
	all := perm.All()
	for _, drop := range []string{perm.RolesEdit, perm.StaffEdit} {
		keep := slices.DeleteFunc(slices.Clone(all), func(p string) bool { return p == drop })
		res := o.send(http.MethodPatch, rolesPath+"/"+ownerRole, map[string]any{"version": v, "permissions": keep}, nil)
		wantField(t, "dropping "+drop, res, "permissions", "would leave nobody able to manage roles and staff")
	}
	if got := e.permissionsOf(ownerRole); len(got) != len(all) || e.versionOf(ownerRole) != v {
		t.Errorf("a refused update changed the owner role: %d permissions, version %d", len(got), e.versionOf(ownerRole))
	}
	// Dropping something else is fine.
	keep := slices.DeleteFunc(slices.Clone(all), func(p string) bool { return p == "dashboard:show" })
	wantStatus(t, "dropping dashboard:show", o.send(http.MethodPatch, rolesPath+"/"+ownerRole, map[string]any{"version": v, "permissions": keep}, nil), 200)
}

// The lockout rule counts active staff in active branches only.
func TestLockoutCountsOnlyActiveStaffAndBranches(t *testing.T) {
	e := newEnv(t)
	o := e.owner()
	spare := e.role("spare manager", perm.RolesEdit, perm.StaffEdit)
	other := e.staff(map[string]string{cnx: spare})
	keep := slices.DeleteFunc(perm.All(), func(p string) bool { return p == perm.RolesEdit })
	dropEdit := func() resp {
		return o.send(http.MethodPatch, rolesPath+"/"+ownerRole, map[string]any{"version": e.versionOf(ownerRole), "permissions": keep}, nil)
	}
	const refusal = "would leave nobody able to manage roles and staff"

	e.exec(`update staff set is_active = false where id = $1`, other.id)
	wantField(t, "the other manager is inactive", dropEdit(), "permissions", refusal)
	e.exec(`update staff set is_active = true where id = $1`, other.id)
	e.exec(`update branches set is_active = false where id = $1`, cnx)
	wantField(t, "the other manager's only branch is inactive", dropEdit(), "permissions", refusal)
	e.exec(`update branches set is_active = true where id = $1`, cnx)
	wantStatus(t, "an active manager in an active branch", dropEdit(), 200)
}
