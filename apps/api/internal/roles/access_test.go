package roles_test

import (
	"net/http"
	"slices"
	"testing"
)

// Global data answers to any assignment, whatever branch the header names.
func TestGlobalPermissionHeldInAnotherBranchIsEnough(t *testing.T) {
	e := newEnv(t)
	role := e.role("suppliers reader", "suppliers:list")
	u := e.login(map[string]string{cnx: role})

	wantStatus(t, "header names the other branch", u.send(http.MethodGet, "/api/v1/suppliers", nil, u.in(bkk)), 200)
	wantStatus(t, "no header", u.get("/api/v1/suppliers"), 200)
	wantStatus(t, "a permission the role lacks", u.get("/api/v1/suppliers/"+missing), 403)
}

// A tenant route answers to the role in the branch of the header only.
func TestTenantPermissionIsTheRoleInTheHeaderBranch(t *testing.T) {
	e := newEnv(t)
	role := e.role("stock reader", "stock:list")
	u := e.login(map[string]string{cnx: role, bkk: e.role("nothing")})

	wantStatus(t, "held in the header's branch", u.send(http.MethodGet, "/api/v1/stock-levels", nil, u.in(cnx)), 200)
	wantStatus(t, "held only in the other branch", u.send(http.MethodGet, "/api/v1/stock-levels", nil, u.in(bkk)), 403)
}

// Permissions are read on every request: nothing is kept in the session.
func TestARemovedPermissionIsRefusedOnTheNextRequest(t *testing.T) {
	e := newEnv(t)
	role := e.role("suppliers reader", "suppliers:list")
	stockRole := e.role("stock reader", "stock:list")
	u := e.login(map[string]string{bkk: role, cnx: stockRole})

	wantStatus(t, "before (global)", u.get("/api/v1/suppliers"), 200)
	wantStatus(t, "before (tenant)", u.send(http.MethodGet, "/api/v1/stock-levels", nil, u.in(cnx)), 200)
	e.setPermissions(role)
	e.setPermissions(stockRole)
	wantStatus(t, "after (global)", u.get("/api/v1/suppliers"), 403)
	wantStatus(t, "after (tenant)", u.send(http.MethodGet, "/api/v1/stock-levels", nil, u.in(cnx)), 403)
	e.setPermissions(role, "suppliers:list")
	wantStatus(t, "granted again", u.get("/api/v1/suppliers"), 200)
}

// An assignment to an inactive branch grants nothing.
func TestAnInactiveBranchGrantsNothing(t *testing.T) {
	e := newEnv(t)
	role := e.role("suppliers reader", "suppliers:list")
	u := e.login(map[string]string{cnx: role})
	wantStatus(t, "active", u.get("/api/v1/suppliers"), 200)
	e.exec(`update branches set is_active = false where id = $1`, cnx)
	wantStatus(t, "inactive", u.get("/api/v1/suppliers"), 403)
}

// The order of checks: session (401), CSRF (403), branch, permission (403),
// then the handler's own validation.
func TestPermissionIsCheckedBeforeValidation(t *testing.T) {
	e := newEnv(t)
	u := e.login(map[string]string{bkk: e.role("nothing")})

	wantStatus(t, "anonymous", (&user{e: e}).get("/api/v1/suppliers"), 401)
	bad := u.send(http.MethodPost, "/api/v1/suppliers", `{"name":""}`, nil)
	wantStatus(t, "an invalid body without the permission", bad, 403)
	if bad.message() != "forbidden" {
		t.Errorf("message = %q, want forbidden", bad.message())
	}
	wantStatus(t, "a malformed id without the permission", u.get("/api/v1/suppliers/not-a-uuid"), 403)
	wantStatus(t, "no CSRF token", u.send(http.MethodPost, "/api/v1/suppliers", `{}`, map[string]string{"X-CSRF-Token": "wrong"}), 403)
	// A tenant route: the branch is checked before the permission.
	wantStatus(t, "no header", u.get("/api/v1/stock-levels"), 400)
}

func TestGlobalPermissionsOfTheAuthEndpoint(t *testing.T) {
	e := newEnv(t)
	a := e.role("a", "suppliers:list", "stock:list")
	b := e.role("b", "suppliers:list", "roles:show")
	u := e.login(map[string]string{bkk: a, cnx: b})

	res := u.send(http.MethodGet, "/api/v1/auth/permissions", nil, u.in(bkk))
	wantStatus(t, "permissions", res, 200)
	var global, branch []string
	for _, p := range res.data()["global_permissions"].([]any) {
		global = append(global, p.(string))
	}
	for _, p := range res.data()["permissions"].([]any) {
		branch = append(branch, p.(string))
	}
	if want := []string{"roles:show", "stock:list", "suppliers:list"}; !slices.Equal(global, want) {
		t.Errorf("global_permissions = %v, want %v", global, want)
	}
	if want := []string{"stock:list", "suppliers:list"}; !slices.Equal(branch, want) {
		t.Errorf("permissions = %v, want %v", branch, want)
	}
	e.exec(`update branches set is_active = false where id = $1`, cnx)
	res = u.send(http.MethodGet, "/api/v1/auth/permissions", nil, u.in(bkk))
	if got := len(res.data()["global_permissions"].([]any)); got != 2 {
		t.Errorf("an inactive branch still counts: %d global permissions", got)
	}
}
