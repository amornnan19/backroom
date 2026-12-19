package products_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/amornnan19/backroom/apps/api/internal/auth"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
)

// The field-level rule of cost_price (spec 5.10): without products:view_cost
// the key is absent from every response and refused in every body.

var productPerms = []string{
	"products:list", "products:show", "products:create", "products:edit", "products:delete",
}

// session is a signed-in staff member other than the owner.
type session struct {
	e            *env
	cookie, csrf string
	roleID       string
	staffID      string
}

// staffWith signs in a new staff member whose role grants perms in both seeded
// branches, and returns the session.
func (e *env) staffWith(perms []string) *session {
	e.t.Helper()
	return e.staffWithRoles(perms, perms)
}

// staffWithRoles gives the member permsA in the first branch (by code) and
// permsB in the second.
func (e *env) staffWithRoles(permsA, permsB []string) *session {
	e.t.Helper()
	staffID := uuid.NewString()
	email := "cost-" + staffID + "@backroom.test"
	roleA, roleB := uuid.NewString(), uuid.NewString()
	e.exec(`insert into roles (id, name, permissions) values ($1, $2, $3), ($4, $5, $6)`,
		roleA, "cost a "+roleA, permsA, roleB, "cost b "+roleB, permsB)
	e.exec(`insert into staff (id, email, name, password_hash) select $1, $2, 'Cost', password_hash from staff where email = 'owner@backroom.test'`, staffID, email)
	e.exec(`insert into staff_branches (id, staff_id, branch_id, role_id)
		select gen_random_uuid(), $1, id, case when row_number() over (order by code) = 1 then $2::uuid else $3::uuid end from branches`, staffID, roleA, roleB)
	res := e.send(e.srv, http.MethodPost, "/api/v1/auth/login", `{"email":"`+email+`","password":"`+seed.DevPassword+`"}`, nil)
	if res.status != 200 {
		e.t.Fatalf("login: %d %s", res.status, res.body)
	}
	s := &session{e: e, roleID: roleA, staffID: staffID}
	for _, c := range res.cookies {
		if c.Name == auth.CookieName {
			s.cookie = c.Value
		}
	}
	me := e.send(e.srv, http.MethodGet, "/api/v1/auth/me", nil, map[string]string{"Cookie": auth.CookieName + "=" + s.cookie})
	s.csrf, _ = me.data()["csrf_token"].(string)
	if s.cookie == "" || s.csrf == "" {
		e.t.Fatal("sign-in gave no session or csrf token")
	}
	return s
}

func (s *session) do(method, path string, body any) resp {
	s.e.t.Helper()
	return s.e.send(s.e.srv, method, path, body, map[string]string{
		"Cookie": auth.CookieName + "=" + s.cookie, "X-CSRF-Token": s.csrf,
	})
}

func (s *session) doIn(branch, method, path string, body any) resp {
	s.e.t.Helper()
	return s.e.send(s.e.srv, method, path, body, map[string]string{
		"Cookie": auth.CookieName + "=" + s.cookie, "X-CSRF-Token": s.csrf, "X-Branch-Id": branch,
	})
}

func withCost() []string    { return append([]string{"products:view_cost"}, productPerms...) }
func withoutCost() []string { return productPerms }

// noCostKey fails the test when the key appears anywhere in a response body.
func noCostKey(t *testing.T, name string, r resp) {
	t.Helper()
	if strings.Contains(string(r.body), "cost_price") {
		t.Errorf("%s: the response names cost_price: %.300s", name, r.body)
	}
}

func TestCostPriceIsAbsentFromEveryResponseWithoutViewCost(t *testing.T) {
	e := newEnv(t)
	s := e.staffWith(withoutCost())
	draft := e.createProduct(map[string]any{"sku": "DRAFT-1", "variants": []map[string]any{{"sku": "DRAFT-1-A", "name": "A"}}})
	draftID := draft["id"].(string)

	calls := []struct {
		name, method, path string
		body               any
		want               int
	}{
		{"list", "GET", base, nil, 200},
		{"list many", "GET", base + "?ids=" + pTshirt + "," + pCap, nil, 200},
		{"list filtered and sorted", "GET", query(map[string]string{"sort": "-price", "filters": `[{"field":"price","operator":"gt","value":1}]`}), nil, 200},
		{"show", "GET", base + "/" + pTshirt, nil, 200},
		{"create", "POST", base, newBody(map[string]any{"sku": "NOCOST-1"}), 201},
		{"update", "PATCH", base + "/" + pTshirt, map[string]any{"version": 1, "name": "Renamed"}, 200},
		{"bulk create", "POST", bulk, map[string]any{"items": []map[string]any{bulkItem("NOCOST-2")}}, 201},
		{"bulk update", "PATCH", bulk, map[string]any{"ids": []string{pTshirt, pOxford}, "variables": map[string]any{"price": 5000}}, 200},
		{"delete", "DELETE", base + "/" + draftID, nil, 200},
	}
	for _, c := range calls {
		res := s.do(c.method, c.path, c.body)
		if res.status != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, res.status, res.body, c.want)
			continue
		}
		noCostKey(t, c.name, res)
	}
	// Bulk delete answers with the products as they were.
	bulkDraft := e.createProduct(map[string]any{"sku": "DRAFT-2", "variants": []map[string]any{{"sku": "DRAFT-2-A", "name": "A"}}})
	res := s.do("DELETE", bulk, map[string]any{"ids": []string{bulkDraft["id"].(string)}})
	if res.status != 200 {
		t.Fatalf("bulk delete: %d %s", res.status, res.body)
	}
	noCostKey(t, "bulk delete", res)

	// The same calls as the owner carry it, so the scan above can fail.
	for _, path := range []string{base, base + "/" + pTshirt} {
		if got := e.get(path); !strings.Contains(string(got.body), `"cost_price"`) {
			t.Errorf("owner GET %s: no cost_price", path)
		}
	}
	if got := e.do("PATCH", bulk, map[string]any{"ids": []string{pTshirt}, "variables": map[string]any{"price": 5000}}); !strings.Contains(string(got.body), `"cost_price"`) {
		t.Errorf("owner bulk update: no cost_price: %s", got.body)
	}
	if got := e.do("POST", bulk, map[string]any{"items": []map[string]any{bulkItem("OWNER-1")}}); !strings.Contains(string(got.body), `"cost_price"`) {
		t.Errorf("owner bulk create: no cost_price: %s", got.body)
	}
}

func TestCostPriceIsFilterableAndSortableOnlyWithViewCost(t *testing.T) {
	e := newEnv(t)
	without := e.staffWith(withoutCost())
	with := e.staffWith(withCost())
	for name, params := range map[string]map[string]string{
		"sort":         {"sort": "cost_price"},
		"sort desc":    {"sort": "-cost_price"},
		"filter":       {"filters": `[{"field":"cost_price","operator":"gt","value":50000}]`},
		"filter in or": {"filters": `[{"operator":"or","value":[{"field":"cost_price","operator":"gt","value":1},{"field":"sku","operator":"eq","value":"X"}]}]`},
	} {
		field := "sort"
		if _, ok := params["filters"]; ok {
			field = "filters"
		}
		res := without.do("GET", query(params), nil)
		if res.status != 422 || len(res.fieldErrors(field)) == 0 {
			t.Errorf("%s without the permission: %d %s, want 422 on %q", name, res.status, res.body, field)
		}
		if got := with.do("GET", query(params), nil); got.status != 200 {
			t.Errorf("%s with the permission: %d %s, want 200", name, got.status, got.body)
		}
	}
}

func TestACostPriceInABodyIsRefusedWithoutViewCostAndNothingIsWritten(t *testing.T) {
	e := newEnv(t)
	s := e.staffWith(withoutCost())
	before := e.snapshot(pTshirt)
	for name, v := range map[string]any{"a value": 5000, "zero": 0, "null": nil} {
		// create
		body := newBody(map[string]any{"sku": "REFUSED-C"})
		body["cost_price"] = v
		res := s.do("POST", base, body)
		if res.status != 422 || len(res.fieldErrors("cost_price")) != 1 || res.fieldErrors("cost_price")[0] != "is not allowed" {
			t.Errorf("create with %s: %d %s, want 422 cost_price is not allowed", name, res.status, res.body)
		}
		// update
		res = s.do("PATCH", base+"/"+pTshirt, map[string]any{"version": 1, "name": "Renamed", "cost_price": v})
		if res.status != 422 || len(res.fieldErrors("cost_price")) != 1 || res.fieldErrors("cost_price")[0] != "is not allowed" {
			t.Errorf("update with %s: %d %s, want 422 cost_price is not allowed", name, res.status, res.body)
		}
		// bulk create: the second item carries it
		item := bulkItem("REFUSED-B2")
		item["cost_price"] = v
		res = s.do("POST", bulk, map[string]any{"items": []map[string]any{bulkItem("REFUSED-B1"), item}})
		if res.status != 422 || len(res.fieldErrors("items.1.cost_price")) != 1 || res.fieldErrors("items.1.cost_price")[0] != "is not allowed" {
			t.Errorf("bulk create with %s: %d %s, want 422 items.1.cost_price is not allowed", name, res.status, res.body)
		}
		if keys := res.errorKeys(); len(keys) != 1 {
			t.Errorf("bulk create with %s: errors on %v, want only items.1.cost_price", name, keys)
		}
	}
	if after := e.snapshot(pTshirt); after != before {
		t.Errorf("a refused update changed the product:\n%s\n%s", before, after)
	}
	if n := e.count(`select count(*) from products where sku like 'REFUSED-%'`); n != 0 {
		t.Errorf("%d products were created by refused requests", n)
	}
}

func TestWithoutViewCostAnAbsentCostPriceCreatesZeroAndUpdateLeavesItAlone(t *testing.T) {
	e := newEnv(t)
	s := e.staffWith(withoutCost())
	res := s.do("POST", base, newBody(map[string]any{"sku": "ZERO-1"}))
	if res.status != 201 {
		t.Fatalf("create: %d %s", res.status, res.body)
	}
	if n := e.count(`select count(*) from products where sku = 'ZERO-1' and cost_price = 0`); n != 1 {
		t.Errorf("the created product does not have cost price 0")
	}
	res = s.do("PATCH", base+"/"+pTshirt, map[string]any{"version": 1, "name": "Renamed"})
	if res.status != 200 {
		t.Fatalf("update: %d %s", res.status, res.body)
	}
	if n := e.count(`select count(*) from products where id = $1 and cost_price = 12000 and name = 'Renamed'`, pTshirt); n != 1 {
		t.Errorf("the update changed the cost price or did not rename")
	}
	res = s.do("POST", bulk, map[string]any{"items": []map[string]any{bulkItem("ZERO-2")}})
	if res.status != 201 {
		t.Fatalf("bulk create: %d %s", res.status, res.body)
	}
	if n := e.count(`select count(*) from products where sku = 'ZERO-2' and cost_price = 0`); n != 1 {
		t.Errorf("the bulk created product does not have cost price 0")
	}
}

func TestWithViewCostTheCostPriceIsReadAndWritten(t *testing.T) {
	e := newEnv(t)
	s := e.staffWith(withCost())
	res := s.do("POST", base, newBody(map[string]any{"sku": "WITH-1", "cost_price": 4200}))
	if res.status != 201 || res.data()["cost_price"] != float64(4200) {
		t.Fatalf("create: %d %s", res.status, res.body)
	}
	res = s.do("PATCH", base+"/"+pTshirt, map[string]any{"version": 1, "cost_price": 0})
	if res.status != 200 || res.data()["cost_price"] != float64(0) {
		t.Errorf("update to 0: %d %s", res.status, res.body)
	}
	item := bulkItem("WITH-2")
	item["cost_price"] = 700
	res = s.do("POST", bulk, map[string]any{"items": []map[string]any{item}})
	if res.status != 201 || !strings.Contains(string(res.body), `"cost_price":700`) {
		t.Errorf("bulk create: %d %s", res.status, res.body)
	}
}

func TestViewCostFromAnyActiveBranchCounts(t *testing.T) {
	e := newEnv(t)
	// The permission is held in the first branch only; the request names the
	// second, where the role has none. Products are global: the union counts.
	s := e.staffWithRoles(withCost(), withoutCost())
	var branchA, branchB string
	rows, err := e.pool.Query(context.Background(), `select id::text from branches order by code`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) < 2 {
		t.Fatalf("%d branches", len(ids))
	}
	branchA, branchB = ids[0], ids[1]
	for _, b := range []string{"", branchA, branchB} {
		var res resp
		if b == "" {
			res = s.do("GET", base+"/"+pTshirt, nil)
		} else {
			res = s.doIn(b, "GET", base+"/"+pTshirt, nil)
		}
		if res.status != 200 || res.data()["cost_price"] != float64(12000) {
			t.Errorf("branch %q: %d %s, want the cost price", b, res.status, res.body)
		}
	}
	// And a member who holds it nowhere does not get it in either.
	none := e.staffWith(withoutCost())
	for _, b := range []string{branchA, branchB} {
		noCostKey(t, "branch "+b, none.doIn(b, "GET", base+"/"+pTshirt, nil))
	}
}

func TestRemovingViewCostTakesEffectOnTheNextRequestOfTheSession(t *testing.T) {
	e := newEnv(t)
	s := e.staffWith(withCost())
	res := s.do("GET", base+"/"+pTshirt, nil)
	if res.status != 200 || res.data()["cost_price"] != float64(12000) {
		t.Fatalf("before: %d %s", res.status, res.body)
	}
	e.exec(`update roles set permissions = $2 where id in (select role_id from staff_branches where staff_id = $1)`, s.staffID, withoutCost())
	res = s.do("GET", base+"/"+pTshirt, nil)
	if res.status != 200 {
		t.Fatalf("after: %d %s", res.status, res.body)
	}
	noCostKey(t, "after the permission was removed", res)
	res = s.do("PATCH", base+"/"+pTshirt, map[string]any{"version": 1, "cost_price": 1})
	if res.status != 422 {
		t.Errorf("a write after the removal: %d %s, want 422", res.status, res.body)
	}
}
