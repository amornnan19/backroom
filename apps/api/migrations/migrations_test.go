package migrations_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/amornnan19/backroom/apps/api/internal/dbgen"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
	"github.com/amornnan19/backroom/apps/api/migrations"
)

const (
	checkViolation    = "23514"
	uniqueViolation   = "23505"
	restrictViolation = "23001" // on delete restrict, and the append-only triggers
)

// pgCode returns the PostgreSQL error code of err, or "" when err is nil or
// not a database error.
func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func expectCode(t *testing.T, err error, want, what string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: no error, want SQLSTATE %s", what, want)
		return
	}
	if got := pgCode(err); got != want {
		t.Errorf("%s: SQLSTATE %q, want %s (%v)", what, got, want, err)
	}
}

func queryStrings(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return out
}

func tables(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return queryStrings(t, pool, `select table_name::text from information_schema.tables
		where table_schema = 'public' and table_type = 'BASE TABLE' order by 1`)
}

// fixture is one branch with one product variant and the rows around it.
type fixture struct {
	branch, staff, category, product, variant, supplier, order, po uuid.UUID
}

func newFixture(t *testing.T, pool *pgxpool.Pool) fixture {
	t.Helper()
	ctx := context.Background()
	var f fixture
	row := func(dest *uuid.UUID, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(dest); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	row(&f.branch, `insert into branches (name, code) values ('Bangkok', 'BKK') returning id`)
	row(&f.staff, `insert into staff (email, name, password_hash) values ('a@example.com', 'A', 'x') returning id`)
	row(&f.category, `insert into categories (name) values ('Tops') returning id`)
	row(&f.product, `insert into products (sku, name, category_id, price) values ('P-1', 'Shirt', $1, 1000) returning id`, f.category)
	row(&f.variant, `insert into product_variants (product_id, sku, name) values ($1, 'V-1', 'Shirt M') returning id`, f.product)
	row(&f.supplier, `insert into suppliers (name) values ('Acme') returning id`)
	row(&f.order, `insert into orders (order_number, branch_id) values ('FX-ORDER', $1) returning id`, f.branch)
	row(&f.po, `insert into purchase_orders (po_number, branch_id, supplier_id) values ('FX-PO', $1, $2) returning id`, f.branch, f.supplier)
	return f
}

// move inserts a stock movement. A nil order or po leaves that column NULL.
func (f fixture) move(pool *pgxpool.Pool, reason string, delta int, order, po any) error {
	_, err := pool.Exec(context.Background(),
		`insert into stock_movements (branch_id, variant_id, delta, reason, order_id, purchase_order_id)
		 values ($1, $2, $3, $4, $5, $6)`, f.branch, f.variant, delta, reason, order, po)
	return err
}

func TestUpDownUp(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()

	if got := tables(t, pool); !slices.Contains(got, "stock_movements") || !slices.Contains(got, "audit_logs") {
		t.Fatalf("after up, tables = %v", got)
	}
	if err := testdb.Migrate(ctx, pool, false); err != nil {
		t.Fatalf("down: %v", err)
	}
	for _, name := range tables(t, pool) {
		if name != "goose_db_version" {
			t.Errorf("table %q left after down", name)
		}
	}
	if got := queryStrings(t, pool, `select proname::text from pg_proc p join pg_namespace n on n.oid = p.pronamespace
		where n.nspname = 'public'`); len(got) != 0 {
		t.Errorf("functions left after down: %v", got)
	}
	if err := testdb.Migrate(ctx, pool, true); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// 00008 numbers `position` among siblings. A database that has the old,
// table-wide numbers (with a gap, a repeat and a negative one) is renumbered in
// the order the rows had, ties broken by id, and then refuses a negative one.
func TestCategoryPositionsAreRenumberedAmongSiblings(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 7); err != nil {
		t.Fatalf("down to 7: %v", err)
	}
	// With the check gone the old numbers can be written. Ids are chosen so the
	// tie between the two roots at position 5 is broken by id.
	ids := map[string]string{
		"a": "00000000-0000-7000-8000-00000000000a", "b": "00000000-0000-7000-8000-00000000000b",
		"c": "00000000-0000-7000-8000-00000000000c", "d": "00000000-0000-7000-8000-00000000000d",
		"e": "00000000-0000-7000-8000-00000000000e", "f": "00000000-0000-7000-8000-00000000000f",
	}
	for _, r := range []struct {
		key, parent string
		position    int
	}{
		{"a", "", 5}, {"b", "", 5}, {"c", "a", 40}, {"d", "a", 7}, {"e", "b", -3}, {"f", "", 1},
	} {
		var parent any
		if r.parent != "" {
			parent = ids[r.parent]
		}
		mustExec(t, pool, `insert into categories (id, name, parent_id, position) values ($1, $2, $3, $4)`, ids[r.key], r.key, parent, r.position)
	}
	if _, err := provider.UpTo(ctx, 8); err != nil {
		t.Fatalf("up to 8: %v", err)
	}
	got := queryStrings(t, pool, `select name || ':' || coalesce((select p.name from categories p where p.id = c.parent_id), '-') || ':' || position
		from categories c order by parent_id nulls first, position, name`)
	want := []string{"f:-:0", "a:-:1", "b:-:2", "d:a:0", "c:a:1", "e:b:0"}
	if !slices.Equal(got, want) {
		t.Errorf("after the migration: %v, want %v", got, want)
	}
	_, err = pool.Exec(ctx, `update categories set position = -1 where name = 'f'`)
	expectCode(t, err, checkViolation, "a negative category position")
}

func TestIDColumnsAreUUID(t *testing.T) {
	pool := testdb.New(t)

	bad := queryStrings(t, pool, `select table_name || '.' || column_name || ' is ' || data_type
		from information_schema.columns
		where table_schema = 'public' and table_name <> 'goose_db_version'
		  and (column_name = 'id' or column_name like '%\_id')
		  and data_type <> 'uuid'`)
	if len(bad) != 0 {
		t.Errorf("id columns that are not uuid: %v", bad)
	}

	// Composite keys may hold text, but only document_counters.kind and period.
	// login_throttle is keyed by a text label ('acct:...', 'ip:...') by design.
	pk := queryStrings(t, pool, `select tc.table_name || '.' || kcu.column_name
		from information_schema.table_constraints tc
		join information_schema.key_column_usage kcu
		  on kcu.constraint_name = tc.constraint_name and kcu.table_schema = tc.table_schema
		join information_schema.columns c
		  on c.table_schema = kcu.table_schema and c.table_name = kcu.table_name and c.column_name = kcu.column_name
		where tc.table_schema = 'public' and tc.constraint_type = 'PRIMARY KEY'
		  and tc.table_name <> 'goose_db_version'
		  and c.data_type in ('text', 'character', 'character varying')
		  and tc.table_name || '.' || kcu.column_name not in ('document_counters.kind', 'document_counters.period', 'login_throttle.key')`)
	if len(pk) != 0 {
		t.Errorf("text primary key columns: %v", pk)
	}
}

func TestStandardColumns(t *testing.T) {
	pool := testdb.New(t)
	exempt := map[string]bool{
		"stock_movements": true, "audit_logs": true, "document_counters": true, "goose_db_version": true,
		// Auth tables: rows are created and deleted, never edited in place.
		"sessions": true, "password_resets": true, "login_throttle": true,
	}
	for _, table := range tables(t, pool) {
		if exempt[table] {
			continue
		}
		cols := queryStrings(t, pool, `select column_name::text from information_schema.columns
			where table_schema = 'public' and table_name = $1`, table)
		for _, want := range []string{"id", "created_at", "updated_at", "version"} {
			if !slices.Contains(cols, want) {
				t.Errorf("%s has no column %s", table, want)
			}
		}
	}
	for _, table := range []string{"stock_movements", "audit_logs"} {
		cols := queryStrings(t, pool, `select column_name::text from information_schema.columns
			where table_schema = 'public' and table_name = $1`, table)
		for _, want := range []string{"id", "created_at"} {
			if !slices.Contains(cols, want) {
				t.Errorf("%s has no column %s", table, want)
			}
		}
		for _, banned := range []string{"updated_at", "version"} {
			if slices.Contains(cols, banned) {
				t.Errorf("ledger %s has column %s", table, banned)
			}
		}
	}
}

func TestDefaultIDIsV7(t *testing.T) {
	pool := testdb.New(t)
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`insert into branches (name, code) values ('Bangkok', 'BKK') returning id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id.Version() != 7 {
		t.Errorf("generated id %s has version %d, want 7", id, id.Version())
	}
}

func TestStockCannotGoNegative(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	// A level is moved by movements only (see 00012), so the CHECK on on_hand
	// is reached through them.
	expectCode(t, f.move(pool, "adjustment", -1, nil, nil), checkViolation, "a movement of -1 on a variant with no stock")

	if err := f.move(pool, "adjustment", 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	expectCode(t, f.move(pool, "adjustment", -2, nil, nil), checkViolation, "on_hand driven below zero by a movement")
	if got := queryStrings(t, pool, `select on_hand::text from stock_levels`); !slices.Equal(got, []string{"1"}) {
		t.Errorf("on_hand after the refused movements = %v, want [1]", got)
	}
}

func TestStockLevelConstraints(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	if err := f.move(pool, "adjustment", 2, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(ctx, `update stock_levels set reserved = 3`)
	expectCode(t, err, checkViolation, "reserved > on_hand")

	mustExec(t, pool, `update stock_levels set reserved = 2`)
	expectCode(t, f.move(pool, "adjustment", -1, nil, nil), checkViolation, "a movement that takes on_hand below reserved")
	_, err = pool.Exec(ctx, `insert into stock_levels (branch_id, variant_id) values ($1, $2)`, f.branch, f.variant)
	expectCode(t, err, uniqueViolation, "duplicate stock level for branch and variant")
}

func TestOtherConstraints(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	mustExec(t, pool, `insert into roles (name) values ('owner')`)
	mustExec(t, pool, `insert into uploads (path, mime, size, staff_id) values ('a.png', 'image/png', 1, $1)`, f.staff)

	cases := []struct {
		name, sql string
		args      []any
		want      string
	}{
		{"category is its own parent", `update categories set parent_id = id`, nil, checkViolation},
		{"duplicate role name", `insert into roles (name) values ('owner')`, nil, uniqueViolation},
		{"duplicate role name in another case", `insert into roles (name) values ('OWNER')`, nil, uniqueViolation},
		{"duplicate upload path", `insert into uploads (path, mime, size, staff_id) values ('a.png', 'image/png', 1, $1)`, []any{f.staff}, uniqueViolation},
		{"counter period too short", `insert into document_counters (branch_id, kind, period) values ($1, 'order', '26')`, []any{f.branch}, checkViolation},
		{"counter period letters", `insert into document_counters (branch_id, kind, period) values ($1, 'order', 'ab12')`, []any{f.branch}, checkViolation},
		{"counter period month 13", `insert into document_counters (branch_id, kind, period) values ($1, 'order', '2613')`, []any{f.branch}, checkViolation},
		{"product price above the bound", `update products set price = 100000000000 where id = $1`, []any{f.product}, checkViolation},
		{"product cost price above the bound", `update products set cost_price = 100000000000 where id = $1`, []any{f.product}, checkViolation},
		{"variant price delta above the bound", `update product_variants set price_delta = 100000000000 where id = $1`, []any{f.variant}, checkViolation},
		{"variant price delta below the bound", `update product_variants set price_delta = -100000000000 where id = $1`, []any{f.variant}, checkViolation},
		{"counter period month 00", `insert into document_counters (branch_id, kind, period) values ($1, 'order', '2600')`, []any{f.branch}, checkViolation},
	}
	for _, c := range cases {
		_, err := pool.Exec(ctx, c.sql, c.args...)
		expectCode(t, err, c.want, c.name)
	}
	if _, err := pool.Exec(ctx, `insert into document_counters (branch_id, kind, period) values ($1, 'order', '2612')`, f.branch); err != nil {
		t.Errorf("period 2612: %v", err)
	}
	// The bounds themselves are allowed.
	if _, err := pool.Exec(ctx, `update products set price = 99999999999, cost_price = 99999999999 where id = $1`, f.product); err != nil {
		t.Errorf("money at the bound: %v", err)
	}
	for _, d := range []int64{99999999999, -99999999999} {
		if _, err := pool.Exec(ctx, `update product_variants set price_delta = $2 where id = $1`, f.variant, d); err != nil {
			t.Errorf("price delta %d: %v", d, err)
		}
	}
}

func TestUniqueness(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	var orderID, poID uuid.UUID
	if err := pool.QueryRow(ctx, `insert into orders (order_number, branch_id) values ('BKK-2612-00001', $1) returning id`,
		f.branch).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into purchase_orders (po_number, branch_id, supplier_id)
		values ('PO-BKK-2612-00001', $1, $2) returning id`, f.branch, f.supplier).Scan(&poID); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		sql  string
		args []any
	}{
		{"product sku", `insert into products (sku, name, category_id, price) values ('P-1', 'x', $1, 1)`, []any{f.category}},
		{"variant sku", `insert into product_variants (product_id, sku, name) values ($1, 'V-1', 'x')`, []any{f.product}},
		{"order number", `insert into orders (order_number, branch_id) values ('BKK-2612-00001', $1)`, []any{f.branch}},
		{"po number", `insert into purchase_orders (po_number, branch_id, supplier_id) values ('PO-BKK-2612-00001', $1, $2)`, []any{f.branch, f.supplier}},
		{"branch code", `insert into branches (name, code) values ('Other', 'BKK')`, nil},
		{"staff email differing in case", `insert into staff (email, name, password_hash) values ('A@Example.COM', 'B', 'x')`, nil},
	}
	for _, c := range cases {
		_, err := pool.Exec(ctx, c.sql, c.args...)
		expectCode(t, err, uniqueViolation, c.name)
	}

	_, err := pool.Exec(ctx, `insert into branches (name, code) values ('Bad', 'bkk')`)
	expectCode(t, err, checkViolation, "lower-case branch code")
}

func TestEnumerations(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	cases := []struct {
		name string
		sql  string
		args []any
	}{
		{"product status", `insert into products (sku, name, category_id, price, status) values ('P-2', 'x', $1, 1, 'bogus')`, []any{f.category}},
		{"order status", `insert into orders (order_number, branch_id, status) values ('BKK-2612-00002', $1, 'bogus')`, []any{f.branch}},
		{"po status", `insert into purchase_orders (po_number, branch_id, supplier_id, status) values ('PO-2', $1, $2, 'bogus')`, []any{f.branch, f.supplier}},
		{"movement reason", `insert into stock_movements (branch_id, variant_id, delta, reason) values ($1, $2, 1, 'bogus')`, []any{f.branch, f.variant}},
		{"staff locale", `insert into staff (email, name, password_hash, locale) values ('b@example.com', 'B', 'x', 'fr')`, nil},
		{"counter kind", `insert into document_counters (branch_id, kind, period) values ($1, 'bogus', '2612')`, []any{f.branch}},
	}
	for _, c := range cases {
		_, err := pool.Exec(ctx, c.sql, c.args...)
		expectCode(t, err, checkViolation, c.name)
	}
}

func TestStockMovementsAreAppendOnly(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	if err := f.move(pool, "adjustment", 5, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(ctx, `update stock_movements set delta = 99`)
	expectCode(t, err, restrictViolation, "update stock_movements")
	_, err = pool.Exec(ctx, `delete from stock_movements`)
	expectCode(t, err, restrictViolation, "delete stock_movements")

	var delta, n int
	if err := pool.QueryRow(ctx, `select delta, count(*) over () from stock_movements`).Scan(&delta, &n); err != nil {
		t.Fatal(err)
	}
	if delta != 5 || n != 1 {
		t.Errorf("row changed: delta=%d count=%d, want 5 and 1", delta, n)
	}
}

func TestAuditLogsAreAppendOnly(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	mustExec(t, pool, `insert into audit_logs (resource, action, data, name) values ('products', 'create', '{"a":1}', 'Ann')`)

	cases := []struct {
		name, sql string
		args      []any
	}{
		{"data", `update audit_logs set data = '{"a":2}'`, nil},
		{"previous_data", `update audit_logs set previous_data = '{"a":0}'`, nil},
		{"resource", `update audit_logs set resource = 'orders'`, nil},
		{"action", `update audit_logs set action = 'delete'`, nil},
		{"record_id from NULL", `update audit_logs set record_id = $1`, []any{uuid.New()}},
		{"staff_id", `update audit_logs set staff_id = $1`, []any{f.staff}},
		{"branch_id", `update audit_logs set branch_id = $1`, []any{f.branch}},
		{"created_at", `update audit_logs set created_at = created_at + interval '1 second'`, nil},
		{"delete", `delete from audit_logs`, nil},
	}
	for _, c := range cases {
		_, err := pool.Exec(ctx, c.sql, c.args...)
		expectCode(t, err, restrictViolation, "audit_logs "+c.name)
	}

	if _, err := pool.Exec(ctx, `update audit_logs set name = 'Renamed'`); err != nil {
		t.Errorf("update of name only: %v", err)
	}
	var name, data string
	if err := pool.QueryRow(ctx, `select name, data::text from audit_logs`).Scan(&name, &data); err != nil {
		t.Fatal(err)
	}
	if name != "Renamed" || data != `{"a": 1}` {
		t.Errorf("name=%q data=%q, want name changed and data kept", name, data)
	}
}

func TestExactlyOnce(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)

	cases := []struct {
		reason string
		delta  int
		order  any
		po     any
	}{
		{"purchase", 1, nil, f.po},
		{"sale", -1, f.order, nil},
		{"return", 1, f.order, nil},
	}
	for _, c := range cases {
		if err := f.move(pool, c.reason, c.delta, c.order, c.po); err != nil {
			t.Fatalf("first %s: %v", c.reason, err)
		}
		expectCode(t, f.move(pool, c.reason, c.delta, c.order, c.po), uniqueViolation, "second "+c.reason)
	}

	for i := range 2 {
		if err := f.move(pool, "adjustment", 1, nil, nil); err != nil {
			t.Errorf("adjustment %d: %v", i+1, err)
		}
	}
}

func TestStockMovementShape(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	// A movement that takes stock out needs stock to take (see 00012).
	if err := f.move(pool, "adjustment", 10, nil, nil); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		reason string
		delta  int
		order  any
		po     any
		ok     bool
	}{
		{"purchase without purchase order", "purchase", 1, nil, nil, false},
		{"sale without order", "sale", -1, nil, nil, false},
		{"return without order", "return", 1, nil, nil, false},
		{"adjustment with order", "adjustment", 1, f.order, nil, false},
		{"adjustment with purchase order", "adjustment", 1, nil, f.po, false},
		{"transfer with order", "transfer", 1, f.order, nil, false},
		{"purchase with an order instead", "purchase", 1, f.order, nil, false},
		{"sale with a purchase order", "sale", -1, nil, f.po, false},
		{"both order and purchase order", "purchase", 1, f.order, f.po, false},
		{"purchase with negative delta", "purchase", -1, nil, f.po, false},
		{"sale with positive delta", "sale", 1, f.order, nil, false},
		{"return with negative delta", "return", -1, f.order, nil, false},
		{"zero delta", "adjustment", 0, nil, nil, false},
		{"adjustment positive", "adjustment", 3, nil, nil, true},
		{"adjustment negative", "adjustment", -3, nil, nil, true},
		{"transfer negative", "transfer", -3, nil, nil, true},
	}
	for _, c := range cases {
		err := f.move(pool, c.reason, c.delta, c.order, c.po)
		if c.ok {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		expectCode(t, err, checkViolation, c.name)
	}
}

func TestDocumentsWithMovementsCannotBeDeleted(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	if err := f.move(pool, "adjustment", 5, nil, nil); err != nil { // the stock the sale takes
		t.Fatal(err)
	}
	if err := f.move(pool, "sale", -1, f.order, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.move(pool, "purchase", 1, nil, f.po); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(ctx, `delete from orders where id = $1`, f.order)
	expectCode(t, err, restrictViolation, "delete order with a movement")
	_, err = pool.Exec(ctx, `delete from purchase_orders where id = $1`, f.po)
	expectCode(t, err, restrictViolation, "delete purchase order with a movement")

	// Documents without movements still delete, and take their lines along.
	var order2, po2 uuid.UUID
	if err := pool.QueryRow(ctx, `insert into orders (order_number, branch_id) values ('FX-ORDER-2', $1) returning id`,
		f.branch).Scan(&order2); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into purchase_orders (po_number, branch_id, supplier_id) values ('FX-PO-2', $1, $2) returning id`,
		f.branch, f.supplier).Scan(&po2); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `insert into order_lines (order_id, variant_id, qty, unit_price, name_snapshot) values ($1, $2, 1, 1, 'x')`, order2, f.variant)
	mustExec(t, pool, `insert into purchase_order_lines (purchase_order_id, variant_id, qty, unit_cost) values ($1, $2, 1, 1)`, po2, f.variant)
	mustExec(t, pool, `delete from orders where id = $1`, order2)
	mustExec(t, pool, `delete from purchase_orders where id = $1`, po2)
	for _, table := range []string{"order_lines", "purchase_order_lines"} {
		var n int
		if err := pool.QueryRow(ctx, `select count(*) from `+table+` where variant_id = $1`, f.variant).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d %s rows left after deleting their document", n, table)
		}
	}
}

// The append-only trigger would also stop a cascade from the document, with the
// same error code, so the delete rule of these keys is checked in the catalog.
func TestStockMovementDocumentKeysRestrict(t *testing.T) {
	pool := testdb.New(t)
	got := queryStrings(t, pool, `select a.attname::text || ':' || c.confdeltype::text
		from pg_constraint c
		join pg_attribute a on a.attrelid = c.conrelid and a.attnum = c.conkey[1]
		where c.conrelid = 'stock_movements'::regclass and c.contype = 'f'
		  and a.attname in ('order_id', 'purchase_order_id') order by 1`)
	if want := []string{"order_id:r", "purchase_order_id:r"}; !slices.Equal(got, want) {
		t.Errorf("delete rules = %v, want %v", got, want)
	}
}

func TestDeleteRules(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	// A product whose variant has a stock level cannot be deleted.
	mustExec(t, pool, `insert into stock_levels (branch_id, variant_id) values ($1, $2)`, f.branch, f.variant)
	_, err := pool.Exec(ctx, `delete from products where id = $1`, f.product)
	expectCode(t, err, restrictViolation, "delete product whose variant has a stock level")

	// ... nor a variant that has a stock movement.
	if err := f.move(pool, "adjustment", 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `delete from product_variants where id = $1`, f.variant)
	expectCode(t, err, restrictViolation, "delete variant with a stock movement")
	// A movement now makes its level, so the delete above is also stopped by
	// the level; the movement's own key is read from the catalog.
	if got := queryStrings(t, pool, `select c.confdeltype::text from pg_constraint c
		join pg_attribute a on a.attrelid = c.conrelid and a.attnum = c.conkey[1]
		where c.conrelid = 'stock_movements'::regclass and c.contype = 'f' and a.attname = 'variant_id'`); !slices.Equal(got, []string{"r"}) {
		t.Errorf("delete rule of stock_movements.variant_id = %v, want [r]", got)
	}

	// A product whose variants have no history takes them along.
	var product2 uuid.UUID
	if err := pool.QueryRow(ctx, `insert into products (sku, name, category_id, price) values ('P-2', 'Hat', $1, 1) returning id`,
		f.category).Scan(&product2); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `insert into product_variants (product_id, sku, name) values ($1, 'V-2', 'Hat') `, product2)
	mustExec(t, pool, `delete from products where id = $1`, product2)
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from product_variants where product_id = $1`, product2).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d variants left after deleting their product", n)
	}

	// Staff: their branch assignments go, but an upload they own blocks deletion.
	var roleID, staff2 uuid.UUID
	if err := pool.QueryRow(ctx, `insert into roles (name) values ('clerk') returning id`).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into staff (email, name, password_hash) values ('b@example.com', 'B', 'x') returning id`).Scan(&staff2); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `insert into staff_branches (staff_id, branch_id, role_id) values ($1, $2, $3)`, staff2, f.branch, roleID)
	mustExec(t, pool, `delete from staff where id = $1`, staff2)
	if err := pool.QueryRow(ctx, `select count(*) from staff_branches where staff_id = $1`, staff2).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d staff_branches rows left after deleting the staff member", n)
	}

	mustExec(t, pool, `insert into uploads (path, mime, size, staff_id) values ('a.png', 'image/png', 1, $1)`, f.staff)
	_, err = pool.Exec(ctx, `delete from staff where id = $1`, f.staff)
	expectCode(t, err, restrictViolation, "delete staff who has an upload")
}

func TestOneLinePerVariant(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	var orderID, poID uuid.UUID
	if err := pool.QueryRow(ctx, `insert into orders (order_number, branch_id) values ('BKK-2612-00001', $1) returning id`,
		f.branch).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into purchase_orders (po_number, branch_id, supplier_id)
		values ('PO-BKK-2612-00001', $1, $2) returning id`, f.branch, f.supplier).Scan(&poID); err != nil {
		t.Fatal(err)
	}

	const orderLine = `insert into order_lines (order_id, variant_id, qty, unit_price, name_snapshot) values ($1, $2, 1, 100, 'Shirt')`
	const poLine = `insert into purchase_order_lines (purchase_order_id, variant_id, qty, unit_cost) values ($1, $2, 1, 100)`
	mustExec(t, pool, orderLine, orderID, f.variant)
	mustExec(t, pool, poLine, poID, f.variant)
	_, err := pool.Exec(ctx, orderLine, orderID, f.variant)
	expectCode(t, err, uniqueViolation, "second order line")
	_, err = pool.Exec(ctx, poLine, poID, f.variant)
	expectCode(t, err, uniqueViolation, "second purchase order line")
}

func TestForeignKeysRestrict(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()

	var orderID uuid.UUID
	if err := pool.QueryRow(ctx, `insert into orders (order_number, branch_id) values ('BKK-2612-00001', $1) returning id`,
		f.branch).Scan(&orderID); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `insert into order_lines (order_id, variant_id, qty, unit_price, name_snapshot) values ($1, $2, 1, 100, 'Shirt')`,
		orderID, f.variant)

	_, err := pool.Exec(ctx, `delete from product_variants where id = $1`, f.variant)
	expectCode(t, err, restrictViolation, "delete variant used by an order line")

	if _, err := pool.Exec(ctx, `delete from orders where id = $1`, orderID); err != nil {
		t.Fatalf("delete order: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from order_lines`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d order lines left after deleting the order", n)
	}
}

func TestAuthTables(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	var staff uuid.UUID
	if err := pool.QueryRow(ctx, `insert into staff (email, name, password_hash) values ('s@example.test', 'S', 'x') returning id`).Scan(&staff); err != nil {
		t.Fatal(err)
	}
	insertSession := func(hash string) error {
		_, err := pool.Exec(ctx, `insert into sessions (staff_id, token_hash, csrf_token, expires_at) values ($1, $2, 'c', now() + interval '1 day')`, staff, []byte(hash))
		return err
	}
	if err := insertSession("hash-1"); err != nil {
		t.Fatal(err)
	}
	expectCode(t, insertSession("hash-1"), uniqueViolation, "duplicate session token_hash")
	mustExec(t, pool, `insert into password_resets (staff_id, token_hash, expires_at) values ($1, 'r1', now() + interval '1 hour')`, staff)
	_, err := pool.Exec(ctx, `insert into password_resets (staff_id, token_hash, expires_at) values ($1, 'r1', now() + interval '1 hour')`, staff)
	expectCode(t, err, uniqueViolation, "duplicate reset token_hash")
	_, err = pool.Exec(ctx, `insert into sessions (staff_id, token_hash, csrf_token, expires_at) values ($1, 'x', 'c', now())`, uuid.New())
	if got := pgCode(err); got != "23503" {
		t.Errorf("session for an unknown staff member: SQLSTATE %q, want 23503", got)
	}
	_, err = pool.Exec(ctx, `insert into login_throttle (key, failures, window_started_at) values ('acct:x', -1, now())`)
	expectCode(t, err, checkViolation, "negative failures")
	mustExec(t, pool, `insert into login_throttle (key, failures, window_started_at) values ('acct:x', 0, now())`)
	_, err = pool.Exec(ctx, `insert into login_throttle (key, failures, window_started_at) values ('acct:x', 0, now())`)
	expectCode(t, err, uniqueViolation, "duplicate throttle key")

	mustExec(t, pool, `delete from staff where id = $1`, staff)
	for _, table := range []string{"sessions", "password_resets"} {
		var n int
		if err := pool.QueryRow(ctx, `select count(*) from `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d %s rows left after deleting the staff member", n, table)
		}
	}
}

func TestSqlcListActiveBranches(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	mustExec(t, pool, `insert into branches (name, code, is_active) values
		('Chiang Mai', 'CNX', true), ('Bangkok', 'BKK', true), ('Closed', 'AAA', false)`)

	q := dbgen.New(pool)
	got, err := q.ListActiveBranches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, b := range got {
		codes = append(codes, b.Code)
	}
	if want := []string{"BKK", "CNX"}; !slices.Equal(codes, want) {
		t.Errorf("codes = %v, want %v", codes, want)
	}

	one, err := q.GetBranch(ctx, got[0].ID)
	if err != nil || one.Code != "BKK" {
		t.Errorf("GetBranch = %+v, %v", one, err)
	}
	if _, err := q.GetBranch(ctx, uuid.New()); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetBranch of unknown id: %v, want pgx.ErrNoRows", err)
	}
}

func TestInvitationsTable(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	var staff, branch, role uuid.UUID
	if err := pool.QueryRow(ctx, `insert into staff (email, name, password_hash) values ('inviter@example.test', 'I', 'x') returning id`).Scan(&staff); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into branches (name, code) values ('B', 'BR') returning id`).Scan(&branch); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into roles (name) values ('r') returning id`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	insert := func(email, hash string) error {
		_, err := pool.Exec(ctx, `insert into invitations (email, name, branch_id, role_id, invited_by, token_hash, expires_at)
			values ($1, 'N', $2, $3, $4, $5, now() + interval '7 days')`, email, branch, role, staff, []byte(hash))
		return err
	}
	if err := insert("new@example.test", "h1"); err != nil {
		t.Fatal(err)
	}
	expectCode(t, insert("NEW2@example.test", "h2"), checkViolation, "an address that is not lower-case")
	expectCode(t, insert("new@example.test", "h3"), uniqueViolation, "a second open invitation for one address")
	expectCode(t, insert("other@example.test", "h1"), uniqueViolation, "a repeated token hash")

	// Once revoked or accepted, the address can be invited again.
	mustExec(t, pool, `update invitations set revoked_at = now() where email = 'new@example.test'`)
	if err := insert("new@example.test", "h4"); err != nil {
		t.Errorf("an invitation after a revoked one: %v", err)
	}
	_, err := pool.Exec(ctx, `update invitations set accepted_at = now(), accepted_staff_id = $1 where token_hash = 'h1'`, staff)
	expectCode(t, err, checkViolation, "accepted and revoked at once")
	_, err = pool.Exec(ctx, `update invitations set accepted_at = now() where token_hash = 'h4'`)
	expectCode(t, err, checkViolation, "accepted by nobody")
	_, err = pool.Exec(ctx, `update invitations set accepted_staff_id = $1 where token_hash = 'h4'`, staff)
	expectCode(t, err, checkViolation, "a staff member without an accepted_at")

	for _, q := range []struct{ sql, what string }{
		{`delete from branches where id = $1`, "a branch with an invitation"},
		{`delete from staff where id = $1`, "a staff member who invited"},
	} {
		id := branch
		if strings.Contains(q.sql, "staff") {
			id = staff
		}
		_, err := pool.Exec(ctx, q.sql, id)
		expectCode(t, err, restrictViolation, q.what)
	}

	// A closed invitation does not pin its role; an open one needs it.
	_, err = pool.Exec(ctx, `insert into invitations (email, name, branch_id, role_id, invited_by, token_hash, expires_at)
		values ('norole@example.test', 'N', $1, null, $2, 'h5', now() + interval '7 days')`, branch, staff)
	expectCode(t, err, checkViolation, "an open invitation with no role")
	_, err = pool.Exec(ctx, `update invitations set role_id = null where token_hash = 'h4'`)
	expectCode(t, err, checkViolation, "clearing the role of an open invitation")
	_, err = pool.Exec(ctx, `delete from roles where id = $1`, role)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != checkViolation || pg.ConstraintName != "invitations_open_has_role" {
		t.Errorf("deleting the role of an open invitation: %v, want invitations_open_has_role", err)
	}
	mustExec(t, pool, `update invitations set revoked_at = now() where token_hash = 'h4'`)
	mustExec(t, pool, `delete from roles where id = $1`, role)
	var open int
	if err := pool.QueryRow(ctx, `select count(*) from invitations where role_id is not null`).Scan(&open); err != nil || open != 0 {
		t.Errorf("%d invitations still name the deleted role (%v)", open, err)
	}
}
