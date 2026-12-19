package contract

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// isolationFixture is what the isolation suite needs to call every route of
// one branch resource: a way to create a record in a branch, the values of the
// path placeholders for it, and the request bodies the document has no example
// for. A new branch resource adds one entry to isolationFixtures; a new route
// of a known resource needs nothing.
type isolationFixture struct {
	// table is the resource's table: it has id and branch_id columns. Used to
	// compare a record before and after a call, and to count a branch's rows.
	table string
	// create inserts a record in branch and returns its id.
	create func(t *testing.T, pool *pgxpool.Pool, branch string) string
	// pathParams maps each placeholder of the resource's paths to its value
	// for a record id.
	pathParams map[string]func(recordID string) string
	// bodies are request bodies by "METHOD path", for an operation whose
	// document entry has no example.
	bodies map[string]any
	// matchAll is a `filters` value, an `or` group, that matches every row of
	// the list.
	matchAll string
	// tables are the tenant tables a call of the resource may write to, each
	// with a branch_id column. A create route must leave the rows of every
	// other branch in them as they were.
	tables []string
	// createBody returns a valid request body for a create route (a POST whose
	// path has no record id) acting in branch. It also makes whatever rows the
	// body refers to, in both branches, so a create that leaked into the other
	// branch would change something. Keyed by "METHOD path".
	createBody map[string]func(t *testing.T, pool *pgxpool.Pool, branch, otherBranch string) map[string]any
}

func recordID(id string) string { return id }

// isolationFixtures is keyed by the first path segment after /api/v1/.
var isolationFixtures = map[string]isolationFixture{
	"stock-levels": {
		table:      "stock_levels",
		create:     createStockLevel,
		pathParams: map[string]func(string) string{"{id}": recordID},
		matchAll:   `[{"operator":"or","value":[{"field":"on_hand","operator":"gte","value":0},{"field":"reserved","operator":"gte","value":0}]}]`,
	},
	"stock-movements": {
		table:      "stock_movements",
		create:     createStockMovement,
		pathParams: map[string]func(string) string{"{id}": recordID},
		matchAll:   `[{"operator":"or","value":[{"field":"delta","operator":"gt","value":-1000000},{"field":"delta","operator":"lt","value":1000000}]}]`,
	},
	"stock-adjustments": {
		table:  "stock_movements",
		create: createStockMovement,
		tables: []string{"stock_levels", "stock_movements"},
		createBody: map[string]func(*testing.T, *pgxpool.Pool, string, string) map[string]any{
			"POST /api/v1/stock-adjustments": adjustmentBody,
		},
	},
}

// createVariant inserts a category, a product with one variant, and returns
// the variant's id.
func createVariant(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	suffix := uuid.NewString()
	one := func(sql string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	category := one(`insert into categories (name) values ($1) returning id::text`, "iso "+suffix)
	product := one(`insert into products (sku, name, category_id, price) values ($1, 'iso', $2, 100) returning id::text`, "ISO-"+suffix, category)
	return one(`insert into product_variants (product_id, sku, name) values ($1, $2, 'iso') returning id::text`, product, "ISOV-"+suffix)
}

// createStockLevel inserts a variant and a stock level of it in branch: the
// ledger makes the level, so it is a movement of 5 that creates it.
func createStockLevel(t *testing.T, pool *pgxpool.Pool, branch string) string {
	t.Helper()
	variant := createVariant(t, pool)
	if _, err := pool.Exec(context.Background(), `insert into stock_movements (branch_id, variant_id, delta, reason) values ($1, $2, 5, 'adjustment')`, branch, variant); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := pool.QueryRow(context.Background(), `update stock_levels set reserved = 1 where branch_id = $1 and variant_id = $2 returning id::text`, branch, variant).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// createStockMovement inserts a variant and one movement of it in branch.
func createStockMovement(t *testing.T, pool *pgxpool.Pool, branch string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(), `insert into stock_movements (branch_id, variant_id, delta, reason) values ($1, $2, 5, 'adjustment') returning id::text`, branch, createVariant(t, pool)).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// adjustmentBody is a valid POST /stock-adjustments body for a variant that
// has stock in both branches.
func adjustmentBody(t *testing.T, pool *pgxpool.Pool, branch, otherBranch string) map[string]any {
	t.Helper()
	variant := createVariant(t, pool)
	for _, b := range []string{branch, otherBranch} {
		if _, err := pool.Exec(context.Background(), `insert into stock_movements (branch_id, variant_id, delta, reason) values ($1, $2, 5, 'adjustment')`, b, variant); err != nil {
			t.Fatal(err)
		}
	}
	return map[string]any{"variant_id": variant, "delta": 3, "note": "isolation"}
}
