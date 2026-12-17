// Package seed loads the development and test data.
package seed

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed seed.sql
var script string

// Tables lists the tables the seed fills, in the order Counts reports them.
var Tables = []string{
	"branches", "roles", "staff", "staff_branches", "categories", "products",
	"product_variants", "suppliers", "customers", "purchase_orders",
	"purchase_order_lines", "orders", "order_lines", "stock_movements",
	"stock_levels", "document_counters", "audit_logs",
}

// Run applies the seed in one transaction. It is repeatable: a second run
// changes nothing.
func Run(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin seed: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// The simple protocol lets one Exec run the whole multi-statement script.
	if _, err := tx.Exec(ctx, script, pgx.QueryExecModeSimpleProtocol); err != nil {
		return fmt.Errorf("run seed: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed: %w", err)
	}
	return nil
}

// Counts returns the row count of every table in Tables.
func Counts(ctx context.Context, pool *pgxpool.Pool) (map[string]int, error) {
	counts := make(map[string]int, len(Tables))
	for _, table := range Tables {
		var n int
		// Table names come from the constant list above, not from input.
		if err := pool.QueryRow(ctx, "select count(*) from "+table).Scan(&n); err != nil {
			return nil, fmt.Errorf("count %s: %w", table, err)
		}
		counts[table] = n
	}
	return counts, nil
}
