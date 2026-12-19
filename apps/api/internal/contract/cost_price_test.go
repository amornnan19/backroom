package contract

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// hasKey reports whether any JSON object nested anywhere in v has key.
func hasKey(v any, key string) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if k == key || hasKey(child, key) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if hasKey(child, key) {
				return true
			}
		}
	}
	return false
}

func bodyHasKey(t *testing.T, body []byte, key string) bool {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("the body is not JSON: %v", err)
	}
	return hasKey(v, key)
}

// staffWithoutViewCost signs in a staff member whose role has every products
// permission and the stock ones, but not products:view_cost.
func staffWithoutViewCost(t *testing.T, pool *pgxpool.Pool, x *exerciser) (string, string) {
	t.Helper()
	roleID, staffID := uuid.New(), uuid.New()
	email := "nocost-" + staffID.String() + "@backroom.test"
	perms := []string{"products:list", "products:show", "products:create", "products:edit", "products:delete", "stock:list", "stock:show"}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into roles (id, name, permissions) values ($1, $2, $3)`, []any{roleID, "no cost " + roleID.String(), perms}},
		{`insert into staff (id, email, name, password_hash) select $1, $2, 'No cost', password_hash from staff where email = 'owner@backroom.test'`, []any{staffID, email}},
		{`insert into staff_branches (id, staff_id, branch_id, role_id) select gen_random_uuid(), $1, id, $2 from branches`, []any{staffID, roleID}},
	} {
		if _, err := pool.Exec(context.Background(), q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	return signIn(t, x, email)
}

// A caller without products:view_cost never sees the key `cost_price`, in any
// response of any products or stock level operation. Driven from the route
// table: a route that is added without an entry here fails the test. The same
// calls as the owner must find the key in the products responses, so the scan
// cannot pass because nothing carries it.
func TestCostPriceIsAbsentFromEveryResponseWithoutViewCost(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)
	owner, ownerCSRF := signIn(t, x, "owner@backroom.test")
	plain, plainCSRF := staffWithoutViewCost(t, pool, x)

	draft := func(sku string) string {
		var id string
		err := pool.QueryRow(context.Background(), `with p as (
			insert into products (id, sku, name, category_id, status, price, cost_price) values (uuidv7(), $1, $1, $2, 'draft', 1000, 700) returning id
		), v as (
			insert into product_variants (id, product_id, sku, name) select uuidv7(), id, $1 || '-A', 'A' from p
		) select id::text from p`, sku, contractCat).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	version := func(id string) int {
		var n int
		if err := pool.QueryRow(context.Background(), `select version from products where id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	bulkPath := productsBase + "/bulk"
	inBKK := map[string]string{"X-Branch-Id": bkkBranch}
	var level string
	if err := pool.QueryRow(context.Background(), `select id::text from stock_levels where branch_id = $1 order by id limit 1`, bkkBranch).Scan(&level); err != nil {
		t.Fatal(err)
	}

	type op struct {
		build func(who string) call
		want  int
		// ownerSees: the owner's response must carry cost_price.
		ownerSees bool
	}
	ops := map[string]op{
		"GET " + productsBase: {func(string) call {
			return call{method: "GET", path: productsBase + "?page=1&per_page=50"}
		}, 200, true},
		"POST " + productsBase: {func(who string) call {
			return call{method: "POST", path: productsBase, body: map[string]any{
				"sku": "scan-" + who, "name": "Scan", "category_id": contractCat, "price": 100,
				"variants": []map[string]any{{"sku": "scan-" + who + "-a", "name": "A"}},
			}}
		}, 201, true},
		"POST " + bulkPath: {func(who string) call {
			return call{method: "POST", path: bulkPath, body: map[string]any{"items": []map[string]any{{
				"sku": "scanb-" + who, "name": "Scan", "category_id": contractCat, "price": 100,
				"variants": []map[string]any{{"sku": "scanb-" + who + "-a", "name": "A"}},
			}}}}
		}, 201, true},
		"PATCH " + bulkPath: {func(string) call {
			return call{method: "PATCH", path: bulkPath, body: map[string]any{"ids": []string{prodTshirt}, "variables": map[string]any{"price": 5000}}}
		}, 200, true},
		"DELETE " + bulkPath: {func(who string) call {
			return call{method: "DELETE", path: bulkPath, body: map[string]any{"ids": []string{draft("bdel-" + who)}}}
		}, 200, true},
		"GET " + productsBase + "/{id}": {func(string) call {
			return call{method: "GET", path: productsBase + "/" + prodTshirt}
		}, 200, true},
		"PATCH " + productsBase + "/{id}": {func(string) call {
			return call{method: "PATCH", path: productsBase + "/" + prodTshirt, body: map[string]any{"version": version(prodTshirt), "name": "Renamed"}}
		}, 200, true},
		"DELETE " + productsBase + "/{id}": {func(who string) call {
			return call{method: "DELETE", path: productsBase + "/" + draft("del-"+who)}
		}, 200, true},
		"GET " + stockBase: {func(string) call {
			return call{method: "GET", path: stockBase + "?page=1&per_page=50", header: inBKK}
		}, 200, false},
		"GET " + stockBase + "/{id}": {func(string) call {
			return call{method: "GET", path: stockBase + "/" + level, header: inBKK}
		}, 200, false},
	}

	seen := 0
	for _, r := range srv.routes {
		if !strings.HasPrefix(r.Path, productsBase) && !strings.HasPrefix(r.Path, stockBase) {
			continue
		}
		o, ok := ops[r.Method+" "+r.Path]
		if !ok {
			t.Errorf("%s %s: no entry in the cost_price scan; add one", r.Method, r.Path)
			continue
		}
		seen++
		for who, s := range map[string][2]string{"owner": {owner, ownerCSRF}, "plain": {plain, plainCSRF}} {
			c := o.build(who)
			c.session, c.want = s[0], o.want
			if c.method != http.MethodGet {
				c.header = map[string]string{"X-CSRF-Token": s[1]}
			}
			for k, v := range inBKK {
				if c.header == nil {
					c.header = map[string]string{}
				}
				if strings.HasPrefix(c.path, stockBase) {
					c.header[k] = v
				}
			}
			got := x.do(c)
			if got.status != o.want {
				continue
			}
			found := bodyHasKey(t, got.body, "cost_price")
			switch {
			case who == "plain" && found:
				t.Errorf("%s %s: cost_price is in the response of a caller without products:view_cost: %.200s", r.Method, r.Path, got.body)
			case who == "owner" && o.ownerSees && !found:
				t.Errorf("%s %s: the owner's response has no cost_price, so the scan proves nothing: %.200s", r.Method, r.Path, got.body)
			}
		}
	}
	if seen != len(ops) {
		t.Errorf("scanned %d routes, the table has %d entries", seen, len(ops))
	}
}
