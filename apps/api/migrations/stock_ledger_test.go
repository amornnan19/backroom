package migrations_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/amornnan19/backroom/apps/api/internal/testdb"
	"github.com/amornnan19/backroom/apps/api/migrations"
)

func levelOf(t *testing.T, pool *pgxpool.Pool, f fixture) (onHand, version int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `select on_hand, version from stock_levels where branch_id = $1 and variant_id = $2`, f.branch, f.variant).Scan(&onHand, &version); err != nil {
		t.Fatal(err)
	}
	return onHand, version
}

func movementCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from stock_movements`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A movement moves its level, and creates it when there is none. One that
// would break a CHECK of the level is refused with the movement, not after it.
func TestAMovementMovesItsLevel(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	steps := []struct{ delta, onHand, version int }{{5, 5, 2}, {3, 8, 3}, {-2, 6, 4}}
	for _, s := range steps {
		if err := f.move(pool, "adjustment", s.delta, nil, nil); err != nil {
			t.Fatal(err)
		}
		if on, v := levelOf(t, pool, f); on != s.onHand || v != s.version {
			t.Errorf("after %+d: on_hand %d version %d, want %d and %d", s.delta, on, v, s.onHand, s.version)
		}
	}
	before := movementCount(t, pool)
	expectCode(t, f.move(pool, "adjustment", -7, nil, nil), checkViolation, "a movement that would take the level below zero")
	if n := movementCount(t, pool); n != before {
		t.Errorf("the refused movement was stored: %d rows, want %d", n, before)
	}
	if on, v := levelOf(t, pool, f); on != 6 || v != 4 {
		t.Errorf("level after the refusal: on_hand %d version %d, want 6 and 4", on, v)
	}
	// A movement of another variant or branch leaves this level alone.
	var other uuid.UUID
	if err := pool.QueryRow(context.Background(), `insert into branches (name, code) values ('Chiang Mai', 'CNX') returning id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `insert into stock_movements (branch_id, variant_id, delta, reason) values ($1, $2, 9, 'adjustment')`, other, f.variant)
	if on, _ := levelOf(t, pool, f); on != 6 {
		t.Errorf("a movement in another branch moved this level to %d", on)
	}
}

// Nothing but the movement trigger may set on_hand: not an update, not an
// insert with stock, not a function that does either. The constraint name says
// why.
func TestOnHandCannotBeSetByHand(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	if err := f.move(pool, "adjustment", 5, nil, nil); err != nil {
		t.Fatal(err)
	}
	var branch2 uuid.UUID
	if err := pool.QueryRow(ctx, `insert into branches (name, code) values ('Chiang Mai', 'CNX') returning id`).Scan(&branch2); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, sql string
		args      []any
	}{
		{"update on_hand", `update stock_levels set on_hand = 99`, nil},
		{"update on_hand to zero", `update stock_levels set on_hand = 0`, nil},
		{"insert with stock", `insert into stock_levels (branch_id, variant_id, on_hand) values ($1, $2, 3)`, []any{branch2, f.variant}},
		{"update inside a function", `do $$ begin update stock_levels set on_hand = 99; end $$`, nil},
		{"upsert with stock", `insert into stock_levels (branch_id, variant_id, on_hand) values ($1, $2, 3)
			on conflict (branch_id, variant_id) do update set on_hand = excluded.on_hand`, []any{f.branch, f.variant}},
	}
	for _, c := range cases {
		_, err := pool.Exec(ctx, c.sql, c.args...)
		expectCode(t, err, checkViolation, c.name)
		if pg, ok := err.(*pgconn.PgError); ok && pg.ConstraintName != "stock_levels_on_hand_by_ledger" {
			t.Errorf("%s: constraint %q, want stock_levels_on_hand_by_ledger", c.name, pg.ConstraintName)
		}
	}
	if on, _ := levelOf(t, pool, f); on != 5 {
		t.Errorf("on_hand = %d after the refusals, want 5", on)
	}

	// What stays allowed: a level at 0 (the writer creates the row it locks),
	// reserved, and an update that leaves on_hand as it is.
	mustExec(t, pool, `insert into stock_levels (branch_id, variant_id) values ($1, $2)`, branch2, f.variant)
	mustExec(t, pool, `update stock_levels set reserved = 2 where branch_id = $1`, f.branch)
	mustExec(t, pool, `update stock_levels set on_hand = on_hand`)
}

// A level's key cannot change, at any depth: its stock would then be explained
// by the movements of another pair. The constraint name is the guard's.
func TestALevelsKeyCannotChange(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	if err := f.move(pool, "adjustment", 5, nil, nil); err != nil {
		t.Fatal(err)
	}
	var branch2, variant2 uuid.UUID
	if err := pool.QueryRow(ctx, `insert into branches (name, code) values ('Chiang Mai', 'CNX') returning id`).Scan(&branch2); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into product_variants (product_id, sku, name) values ($1, 'other', 'other') returning id`, f.product).Scan(&variant2); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, sql string
		arg       uuid.UUID
	}{
		{"move to another variant", `update stock_levels set variant_id = $1`, variant2},
		{"move to another branch", `update stock_levels set branch_id = $1`, branch2},
		{"move to another variant inside a function", `do $$ begin update stock_levels set variant_id = '` + variant2.String() + `'; end $$`, uuid.Nil},
	}
	for _, c := range cases {
		args := []any{}
		if c.arg != uuid.Nil {
			args = append(args, c.arg)
		}
		_, err := pool.Exec(ctx, c.sql, args...)
		expectCode(t, err, checkViolation, c.name)
		if pg, ok := err.(*pgconn.PgError); ok && pg.ConstraintName != "stock_levels_on_hand_by_ledger" {
			t.Errorf("%s: constraint %q, want stock_levels_on_hand_by_ledger", c.name, pg.ConstraintName)
		}
	}
	if got := queryStrings(t, pool, `select l.branch_id || ':' || l.variant_id || ':' || l.on_hand from stock_levels l`); !slices.Equal(got, []string{f.branch.String() + ":" + f.variant.String() + ":5"}) {
		t.Errorf("levels after the refusals = %v", got)
	}
	if got := queryStrings(t, pool, `select l.variant_id::text from stock_levels l
		full join (select branch_id, variant_id, sum(delta) as total from stock_movements group by 1, 2) m
		  on m.branch_id = l.branch_id and m.variant_id = l.variant_id
		where coalesce(l.on_hand, 0) <> coalesce(m.total, 0)`); len(got) != 0 {
		t.Errorf("levels that differ from the ledger: %v", got)
	}
}

// The movements list is newest first inside a branch.
func TestStockMovementsHaveABranchIDIndex(t *testing.T) {
	pool := testdb.New(t)
	got := queryStrings(t, pool, `select indexdef from pg_indexes where indexname = 'stock_movements_branch_id_id_idx'`)
	want := []string{"CREATE INDEX stock_movements_branch_id_id_idx ON public.stock_movements USING btree (branch_id, id DESC)"}
	if !slices.Equal(got, want) {
		t.Errorf("index = %v, want %v", got, want)
	}
}

// A level is kept for good: there is no delete, with movements or without.
func TestStockLevelsCannotBeDeleted(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	mustExec(t, pool, `insert into stock_levels (branch_id, variant_id) values ($1, $2)`, f.branch, f.variant)
	_, err := pool.Exec(context.Background(), `delete from stock_levels`)
	expectCode(t, err, restrictViolation, "delete a level with no movements")
	if err := f.move(pool, "adjustment", 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(context.Background(), `delete from stock_levels`)
	expectCode(t, err, restrictViolation, "delete a level with movements")
}

// A database from before 00012 may hold levels the ledger does not explain.
// Migrating repairs them with an `Opening balance` adjustment, so that the
// ledger explains them, and loses no stock.
func TestUpgradeRepairsLevelsThatDisagreeWithTheLedger(t *testing.T) {
	pool := testdb.New(t)
	f := newFixture(t, pool)
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 11); err != nil {
		t.Fatalf("down to 11: %v", err)
	}

	variants := map[string]uuid.UUID{}
	for _, name := range []string{"level only", "level above ledger", "level below ledger", "ledger only", "negative ledger", "agrees"} {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `insert into product_variants (product_id, sku, name) values ($1, $2, $2) returning id`, f.product, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		variants[name] = id
	}
	level := func(name string, onHand int) {
		mustExec(t, pool, `insert into stock_levels (branch_id, variant_id, on_hand) values ($1, $2, $3)`, f.branch, variants[name], onHand)
	}
	move := func(name string, delta int) {
		mustExec(t, pool, `insert into stock_movements (branch_id, variant_id, delta, reason) values ($1, $2, $3, 'adjustment')`, f.branch, variants[name], delta)
	}
	level("level only", 7)
	level("level above ledger", 5)
	move("level above ledger", 2)
	level("level below ledger", 1)
	move("level below ledger", 4)
	move("ledger only", 4)
	move("negative ledger", -3)
	level("agrees", 3)
	move("agrees", 3)
	untouched := movementCount(t, pool)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	// Stock is what the levels said, or what the ledger says when there was no
	// level; a ledger that was negative cannot be a level, so it is 0.
	want := []string{"agrees:3", "ledger only:4", "level above ledger:5", "level below ledger:1", "level only:7", "negative ledger:0"}
	got := queryStrings(t, pool, `select v.name || ':' || l.on_hand from stock_levels l join product_variants v on v.id = l.variant_id
		where v.product_id = $1 order by v.name`, f.product)
	if !slices.Equal(got, want) {
		t.Errorf("levels after the upgrade = %v, want %v", got, want)
	}
	if got := queryStrings(t, pool, `select l.variant_id::text from stock_levels l
		full join (select branch_id, variant_id, sum(delta) as total from stock_movements group by 1, 2) m
		  on m.branch_id = l.branch_id and m.variant_id = l.variant_id
		where coalesce(l.on_hand, 0) <> coalesce(m.total, 0)`); len(got) != 0 {
		t.Errorf("levels that differ from the ledger after the upgrade: %v", got)
	}
	// One adjustment for each pair that needed it, none for the others.
	gotMoves := queryStrings(t, pool, `select v.name || ':' || m.delta from stock_movements m join product_variants v on v.id = m.variant_id
		where m.note = 'Opening balance' order by v.name`)
	wantMoves := []string{"level above ledger:3", "level below ledger:-3", "level only:7", "negative ledger:3"}
	if !slices.Equal(gotMoves, wantMoves) {
		t.Errorf("opening balances = %v, want %v", gotMoves, wantMoves)
	}
	if n := movementCount(t, pool); n != untouched+len(wantMoves) {
		t.Errorf("%d movements after, want %d", n, untouched+len(wantMoves))
	}
	// And the rule holds from here on.
	_, err = pool.Exec(ctx, `update stock_levels set on_hand = on_hand + 1`)
	expectCode(t, err, checkViolation, "a level set by hand after the upgrade")
}
