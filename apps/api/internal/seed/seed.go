// Package seed loads the development and test data.
package seed

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
)

// DevPassword is the password of every seeded staff account. It is a
// development value for the reserved .test addresses and is not a secret.
const DevPassword = "backroom-dev-password"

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
// changes nothing. After the SQL it gives every staff row that still has the
// placeholder hash "!" a real hash of DevPassword (one hash per call, shared by those rows); rows that already have one
// are left alone.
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
	if err := setDevPasswords(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed: %w", err)
	}
	return nil
}

func setDevPasswords(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `select id from staff where password_hash = '!' order by id`)
	if err != nil {
		return fmt.Errorf("list staff without a password: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("list staff without a password: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	// One hash (one salt) for every account of this call: the password is
	// public, so sharing a salt costs nothing, and hashing six times is slow.
	hash, err := password.Hash(ctx, DevPassword)
	if err != nil {
		return fmt.Errorf("hash development password: %w", err)
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `update staff set password_hash = $2 where id = $1 and password_hash = '!'`, id, hash); err != nil {
			return fmt.Errorf("set development password: %w", err)
		}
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
