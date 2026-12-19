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
}

// createStockLevel inserts a category, a product with one variant and a stock
// level of it in branch.
func createStockLevel(t *testing.T, pool *pgxpool.Pool, branch string) string {
	t.Helper()
	ctx := context.Background()
	suffix := uuid.NewString()
	one := func(sql string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	category := one(`insert into categories (name) values ($1) returning id::text`, "iso "+suffix)
	product := one(`insert into products (sku, name, category_id, price) values ($1, 'iso', $2, 100) returning id::text`, "ISO-"+suffix, category)
	variant := one(`insert into product_variants (product_id, sku, name) values ($1, $2, 'iso') returning id::text`, product, "ISOV-"+suffix)
	return one(`insert into stock_levels (branch_id, variant_id, on_hand, reserved) values ($1, $2, 5, 1) returning id::text`, branch, variant)
}
