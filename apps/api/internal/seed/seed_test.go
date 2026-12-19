package seed_test

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amornnan19/backroom/apps/api/internal/auth/password"
	"github.com/amornnan19/backroom/apps/api/internal/perm"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

// seeded returns a freshly migrated database with the seed applied once.
func seeded(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return pool
}

// rowsOf runs a query and returns its rows as strings joined by "|".
func rowsOf(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(vals))
		for i, v := range vals {
			parts[i] = strings.TrimSpace(strings.ReplaceAll(sprint(v), "\n", " "))
		}
		out = append(out, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func sprint(v any) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprint(v)
}

func expectNone(t *testing.T, pool *pgxpool.Pool, what, sql string) {
	t.Helper()
	if got := rowsOf(t, pool, sql); len(got) != 0 {
		t.Errorf("%s: %v", what, got)
	}
}

func TestRunsClean(t *testing.T) {
	pool := seeded(t)
	counts, err := seed.Counts(context.Background(), pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range seed.Tables {
		if counts[table] == 0 {
			t.Errorf("%s has no rows after the seed", table)
		}
	}
}

func TestRerunKeepsExistingHashes(t *testing.T) {
	pool := seeded(t)
	before := rowsOf(t, pool, `select id::text || ' ' || password_hash from staff order by id`)
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	if after := rowsOf(t, pool, `select id::text || ' ' || password_hash from staff order by id`); !slices.Equal(before, after) {
		t.Error("a second run rehashed a staff password")
	}
	// A row that is back on the placeholder gets a hash again; others stay.
	if _, err := pool.Exec(context.Background(), `update staff set password_hash = '!' where email = 'owner@backroom.test'`); err != nil {
		t.Fatal(err)
	}
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	expectNone(t, pool, "staff on the placeholder after a rerun", `select email from staff where password_hash = '!'`)
}

func TestRepeatable(t *testing.T) {
	pool := seeded(t)
	ctx := context.Background()

	snapshot := func() []string {
		var out []string
		for _, table := range rowsOf(t, pool, `select table_name::text from information_schema.tables
			where table_schema = 'public' and table_type = 'BASE TABLE' and table_name <> 'goose_db_version' order by 1`) {
			out = append(out, table+"="+rowsOf(t, pool,
				`select count(*)::text || ' ' || coalesce(md5(string_agg(t::text, '|' order by t::text)), '') from `+table+` t`)[0])
		}
		return out
	}
	before := snapshot()
	if err := seed.Run(ctx, pool); err != nil {
		t.Fatalf("second run: %v", err)
	}
	after := snapshot()
	if !slices.Equal(before, after) {
		t.Errorf("second run changed the data:\nbefore %v\nafter  %v", before, after)
	}
}

func TestLevelsMatchLedger(t *testing.T) {
	pool := seeded(t)
	expectNone(t, pool, "levels that differ from the ledger", `
		select coalesce(l.branch_id, m.branch_id)::text, coalesce(l.variant_id, m.variant_id)::text, l.on_hand::text, m.total::text
		from stock_levels l
		full join (select branch_id, variant_id, sum(delta) as total from stock_movements group by 1, 2) m
		  on m.branch_id = l.branch_id and m.variant_id = l.variant_id
		where l.on_hand is distinct from m.total`)
	expectNone(t, pool, "levels with reserved stock", `select id::text from stock_levels where reserved <> 0`)
}

// The levels were once typed from the ledger and are now made by it (a
// trigger); the quantities are the same ones, which screens and tests compare.
// The ids are the stable hash of branch and variant, so a reseed is the same row.
func TestSeededQuantitiesAreThoseOfTheLedger(t *testing.T) {
	pool := seeded(t)
	got := rowsOf(t, pool, `select b.code || ' ' || v.sku || ' ' || l.on_hand from stock_levels l
		join branches b on b.id = l.branch_id join product_variants v on v.id = l.variant_id order by 1`)
	want := []string{
		"BKK JEANS-SLIM-30 10", "BKK JEANS-SLIM-32 0", "BKK SHIRT-OXFORD-L 2", "BKK SHIRT-OXFORD-M 14",
		"BKK TOTE-CANVAS-NAT 12", "BKK TSHIRT-BASIC-L 17", "BKK TSHIRT-BASIC-M 30", "BKK TSHIRT-BASIC-S 18",
		"CNX JEANS-SLIM-30 1", "CNX SHIRT-OXFORD-M 7", "CNX TOTE-CANVAS-NAT 0", "CNX TSHIRT-BASIC-M 2", "CNX TSHIRT-BASIC-S 9",
	}
	if !slices.Equal(got, want) {
		t.Errorf("seeded stock levels = %v, want %v", got, want)
	}
	expectNone(t, pool, "levels whose id is not the hash of branch and variant", `
		select l.id::text from stock_levels l,
		lateral (select md5('stock_levels:' || l.branch_id::text || ':' || l.variant_id::text) as h) x
		where l.id <> (substr(h, 1, 12) || '7' || substr(h, 14, 3) || '8' || substr(h, 18, 3) || substr(h, 21, 12))::uuid`)
}

func TestTotals(t *testing.T) {
	pool := seeded(t)
	expectNone(t, pool, "orders whose total is not the sum of their lines", `
		select o.order_number from orders o
		where o.total <> (select coalesce(sum(qty * unit_price), 0) from order_lines where order_id = o.id)`)
	expectNone(t, pool, "purchase orders whose total is not the sum of their lines", `
		select p.po_number from purchase_orders p
		where p.total <> (select coalesce(sum(qty * unit_cost), 0) from purchase_order_lines where purchase_order_id = p.id)`)
}

func TestMovementsFollowStatus(t *testing.T) {
	pool := seeded(t)
	expectNone(t, pool, "pending or draft documents with movements", `
		select o.order_number from orders o join stock_movements m on m.order_id = o.id where o.status = 'pending'
		union all
		select p.po_number from purchase_orders p join stock_movements m on m.purchase_order_id = p.id where p.status = 'draft'`)

	expectNone(t, pool, "received purchase orders without one purchase movement per line", `
		select p.po_number || ' ' || l.variant_id from purchase_orders p
		join purchase_order_lines l on l.purchase_order_id = p.id
		where p.status = 'received'
		  and (select count(*) from stock_movements m where m.purchase_order_id = p.id and m.variant_id = l.variant_id
		       and m.reason = 'purchase' and m.delta = l.qty) <> 1`)
	expectNone(t, pool, "purchase movements on a purchase order that is not received", `
		select p.po_number from purchase_orders p join stock_movements m on m.purchase_order_id = p.id where p.status <> 'received'`)

	expectNone(t, pool, "paid, packed, shipped, completed, cancelled or refunded orders without one sale per line", `
		select o.order_number || ' ' || l.variant_id from orders o
		join order_lines l on l.order_id = o.id
		where o.status <> 'pending'
		  and (select count(*) from stock_movements m where m.order_id = o.id and m.variant_id = l.variant_id
		       and m.reason = 'sale' and m.delta = -l.qty) <> 1`)
	expectNone(t, pool, "cancelled or refunded orders without a matching return per line", `
		select o.order_number || ' ' || l.variant_id from orders o
		join order_lines l on l.order_id = o.id
		where o.status in ('cancelled', 'refunded')
		  and (select count(*) from stock_movements m where m.order_id = o.id and m.variant_id = l.variant_id
		       and m.reason = 'return' and m.delta = l.qty) <> 1`)
	expectNone(t, pool, "returns on an order that is not cancelled or refunded", `
		select o.order_number from orders o join stock_movements m on m.order_id = o.id
		where m.reason = 'return' and o.status not in ('cancelled', 'refunded')`)

	got := rowsOf(t, pool, `select branch_id::text from stock_movements where reason = 'adjustment' and note is not null order by 1`)
	if len(got) != 2 {
		t.Errorf("adjustments with a note: %v, want one per branch", got)
	}
}

func TestCounters(t *testing.T) {
	pool := seeded(t)
	expectNone(t, pool, "branch, kind and period whose counter is below the highest number used", `
		with used as (
		  select b.id as branch_id, 'order' as kind, substr(o.order_number, length(b.code) + 2, 4) as period,
		         max(right(o.order_number, 5)::integer) as top
		  from orders o join branches b on b.id = o.branch_id group by 1, 2, 3
		  union all
		  select b.id, 'purchase_order', substr(p.po_number, length(b.code) + 5, 4), max(right(p.po_number, 5)::integer)
		  from purchase_orders p join branches b on b.id = p.branch_id group by 1, 2, 3
		)
		select u.branch_id::text, u.kind, u.period, c.last_value::text from used u
		left join document_counters c on c.branch_id = u.branch_id and c.kind = u.kind and c.period = u.period
		where c.last_value is null or c.last_value < u.top`)
}

// Positions are the 0-based index among siblings: every parent's children are
// numbered 0, 1, 2 ... without a gap or a repeat.
func TestCategoryPositionsAreSiblingRelative(t *testing.T) {
	pool := seeded(t)
	expectNone(t, pool, "sibling lists that are not contiguous from 0", `
		select coalesce(parent_id::text, 'root') from categories
		group by parent_id
		having min(position) <> 0 or max(position) <> count(*) - 1 or count(distinct position) <> count(*)`)
	got := rowsOf(t, pool, `select name || ':' || position from categories where parent_id is null order by position`)
	if !slices.Equal(got, []string{"Clothing:0", "Accessories:1"}) {
		t.Errorf("roots = %v", got)
	}
}

func TestRoles(t *testing.T) {
	pool := seeded(t)
	has := func(role, perm string) bool {
		return rowsOf(t, pool, `select 1 from roles where name = $1 and $2 = any(permissions)`, role, perm) != nil
	}
	if has("cashier", "products:view_cost") {
		t.Error("cashier has products:view_cost")
	}
	if !has("owner", "products:view_cost") {
		t.Error("owner lacks products:view_cost")
	}
	if has("manager", "staff:create") {
		t.Error("manager can create staff")
	}
	shape := regexp.MustCompile(`^[a-z][a-z-]*:[a-z_]+$`)
	for _, p := range rowsOf(t, pool, `select unnest(permissions) from roles`) {
		if !shape.MatchString(p) {
			t.Errorf("permission %q does not match %s", p, shape)
		}
		if !perm.Valid(p) {
			t.Errorf("permission %q is not in the catalogue", p)
		}
	}
	owner := rowsOf(t, pool, `select unnest(permissions) from roles where name = 'owner' order by 1`)
	want := perm.All()
	slices.Sort(want)
	if !slices.Equal(owner, want) {
		t.Errorf("owner holds %d permissions, the catalogue has %d", len(owner), len(want))
	}
}

func TestSecondRunResetsRolePermissions(t *testing.T) {
	pool := seeded(t)
	if _, err := pool.Exec(context.Background(), `update roles set permissions = '{}' where name = 'cashier'`); err != nil {
		t.Fatal(err)
	}
	if err := seed.Run(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, pool, `select unnest(permissions) from roles where name = 'cashier'`); len(got) == 0 {
		t.Error("the seed did not restore the cashier's permissions")
	}
}

func TestCoverage(t *testing.T) {
	pool := seeded(t)
	for _, branch := range []string{"BKK", "CNX"} {
		for name, cond := range map[string]string{"zero-stock": "l.on_hand = 0", "low-stock": "l.on_hand between 1 and 3"} {
			got := rowsOf(t, pool, `select l.variant_id::text from stock_levels l join branches b on b.id = l.branch_id
				where b.code = $1 and `+cond, branch)
			if len(got) == 0 {
				t.Errorf("%s has no %s variant", branch, name)
			}
		}
	}
	for _, c := range []struct {
		column string
		table  string
		values []string
	}{
		{"status", "products", []string{"draft", "active", "archived"}},
		{"status", "orders", []string{"pending", "paid", "packed", "shipped", "completed", "cancelled", "refunded"}},
		{"status", "purchase_orders", []string{"draft", "received"}},
	} {
		got := rowsOf(t, pool, `select distinct `+c.column+` from `+c.table)
		for _, want := range c.values {
			if !slices.Contains(got, want) {
				t.Errorf("%s.%s never has the value %q", c.table, c.column, want)
			}
		}
	}
	if got := rowsOf(t, pool, `select count(*)::text from product_variants`); got[0] != "12" {
		t.Errorf("variants = %v, want 12", got)
	}
	// Two suppliers are used by purchase orders and two are not, so deleting a
	// supplier can be tried both ways in development.
	if got := rowsOf(t, pool, `select count(*)::text from suppliers`); got[0] != "4" {
		t.Errorf("suppliers = %v, want 4", got)
	}
	if got := rowsOf(t, pool, `select name from suppliers s
		where not exists (select 1 from purchase_orders p where p.supplier_id = s.id) order by name`); !slices.Equal(got, []string{"Baan Suan Textiles", "Siam Paper Supply"}) {
		t.Errorf("suppliers without a purchase order = %v", got)
	}
}

func TestNoSecrets(t *testing.T) {
	pool := seeded(t)
	expectNone(t, pool, "staff still on the placeholder hash", `select email from staff where password_hash = '!'`)
	hashes := rowsOf(t, pool, `select password_hash from staff order by email`)
	if len(hashes) != 6 {
		t.Fatalf("%d staff hashes, want 6", len(hashes))
	}
	for _, h := range hashes {
		if ok, _, err := password.Verify(context.Background(), seed.DevPassword, h); err != nil || !ok {
			t.Errorf("a seeded hash does not verify against the development password: %v", err)
		}
		if ok, _, _ := password.Verify(context.Background(), "not-the-dev-password", h); ok {
			t.Error("a seeded hash accepts another password")
		}
	}
	// The password itself appears nowhere in the stored data.
	if got := rowsOf(t, pool, `select email from staff where position($1 in password_hash) > 0`, seed.DevPassword); len(got) != 0 {
		t.Errorf("hashes that contain the password in clear: %v", got)
	}
	expectNone(t, pool, "staff emails outside .test", `select email from staff where email !~ '\.test$'`)
	expectNone(t, pool, "customer, supplier emails outside .test", `
		select email from customers where email !~ '\.test$'
		union all select email from suppliers where email !~ '\.test$'`)
}
