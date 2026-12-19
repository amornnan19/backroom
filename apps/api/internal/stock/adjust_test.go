package stock_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

type adjustResult struct {
	Data struct {
		Movement movement `json:"movement"`
		Level    level    `json:"level"`
	} `json:"data"`
	Fields map[string][]string `json:"errors"`
}

type movement struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	Variant   struct {
		ID, SKU, Name string
	} `json:"variant"`
	Product struct {
		ID, SKU, Name string
	} `json:"product"`
	Delta           int                        `json:"delta"`
	Reason          string                     `json:"reason"`
	OrderID         *string                    `json:"order_id"`
	PurchaseOrderID *string                    `json:"purchase_order_id"`
	Staff           *struct{ ID, Name string } `json:"staff"`
	Note            *string                    `json:"note"`
}

func (e *env) adjust(branch string, s session, variant any, delta any, note any) (int, adjustResult) {
	e.t.Helper()
	body := map[string]any{}
	for k, v := range map[string]any{"variant_id": variant, "delta": delta, "note": note} {
		if v != nil {
			body[k] = v
		}
	}
	status, b := e.call("POST", "/api/v1/stock-adjustments", branch, s, body)
	var out adjustResult
	if err := json.Unmarshal(b, &out); err != nil {
		e.t.Fatalf("adjust answered %d %s", status, b)
	}
	return status, out
}

func TestAdjustmentWritesTheMovementAndMovesTheLevel(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	var variant string
	if err := e.pool.QueryRow(context.Background(), `select variant_id::text from stock_levels where branch_id = $1 order by variant_id limit 1`, bkk).Scan(&variant); err != nil {
		t.Fatal(err)
	}
	on, res, version, _ := e.levelOf(bkk, variant)
	cnxOn, cnxRes, cnxVersion, cnxFound := e.levelOf(cnx, variant)
	moves := e.count(`select count(*) from stock_movements`)

	status, out := e.adjust(bkk, s, variant, 3, "  Recount  ")
	if status != 201 {
		t.Fatalf("status %d, %+v", status, out)
	}
	m, l := out.Data.Movement, out.Data.Level
	if m.Delta != 3 || m.Reason != "adjustment" || m.Note == nil || *m.Note != "Recount" || m.OrderID != nil || m.PurchaseOrderID != nil {
		t.Errorf("movement %+v", m)
	}
	if m.Staff == nil || m.Staff.ID != ownerID || m.Staff.Name == "" {
		t.Errorf("movement staff %+v, want the owner", m.Staff)
	}
	if m.Variant.ID != variant || m.Variant.SKU == "" || m.Product.ID == "" || m.ID == "" || m.CreatedAt == "" {
		t.Errorf("movement refs %+v", m)
	}
	if l.OnHand != on+3 || l.Reserved != res || l.Available != on+3-res || l.Version != version+1 || l.Variant.ID != variant {
		t.Errorf("level %+v, want on_hand %d reserved %d version %d", l, on+3, res, version+1)
	}
	// What is stored is what was answered.
	var branch, staff, reason string
	var delta int
	if err := e.pool.QueryRow(context.Background(), `select branch_id::text, staff_id::text, reason, delta from stock_movements where id = $1`, m.ID).Scan(&branch, &staff, &reason, &delta); err != nil {
		t.Fatal(err)
	}
	if branch != bkk || staff != ownerID || reason != "adjustment" || delta != 3 {
		t.Errorf("stored movement: branch %s staff %s reason %s delta %d", branch, staff, reason, delta)
	}
	if n := e.count(`select count(*) from stock_movements`); n != moves+1 {
		t.Errorf("%d movements, want %d", n, moves+1)
	}
	// The other branch's level of the same variant is as it was.
	if on2, res2, v2, found := e.levelOf(cnx, variant); on2 != cnxOn || res2 != cnxRes || v2 != cnxVersion || found != cnxFound {
		t.Errorf("the level in the other branch changed: %d %d %d %v", on2, res2, v2, found)
	}
	// The same movement is readable.
	if status, body := e.get("/api/v1/stock-movements/"+m.ID, bkk); status != 200 || !strings.Contains(string(body), m.ID) {
		t.Errorf("get the movement: %d %s", status, body)
	}
}

func TestAdjustmentOfAVariantWithNoLevelCreatesIt(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	if _, _, _, found := e.levelOf(bkk, v); found {
		t.Fatal("the variant has a level already")
	}
	status, out := e.adjust(bkk, s, v, 7, "Found in the back")
	if status != 201 || out.Data.Level.OnHand != 7 || out.Data.Level.Reserved != 0 {
		t.Fatalf("%d %+v", status, out)
	}
	if on, _, _, found := e.levelOf(bkk, v); !found || on != 7 {
		t.Errorf("level after: found %v on_hand %d", found, on)
	}
}

func TestAdjustmentValidation(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	moves := e.count(`select count(*) from stock_movements`)
	long := strings.Repeat("é", 501)
	cases := []struct {
		name                 string
		variant, delta, note any
		field, message       string
	}{
		{"no variant", nil, 1, "x", "variant_id", "is required"},
		{"variant is not a uuid", "not-a-uuid", 1, "x", "variant_id", "must be a UUID"},
		{"variant without hyphens", strings.ReplaceAll(v, "-", ""), 1, "x", "variant_id", "must be a UUID"},
		{"unknown variant", "01940700-0000-7000-8000-0000000000ff", 1, "x", "variant_id", "does not exist"},
		{"no delta", v, nil, "x", "delta", "is required"},
		{"zero delta", v, 0, "x", "delta", "must not be zero"},
		{"delta too large", v, 1000001, "x", "delta", "is too large"},
		{"delta too small", v, -1000001, "x", "delta", "is too large"},
		{"no note", v, 1, nil, "note", "is required"},
		{"empty note", v, 1, "", "note", "is required"},
		{"blank note", v, 1, " \t ", "note", "is required"},
		{"note of 501 characters", v, 1, long, "note", "must be at most 500 characters"},
		{"note with NUL", v, 1, "a\u0000b", "note", "contains an invalid character"},
	}
	for _, c := range cases {
		status, out := e.adjust(bkk, s, c.variant, c.delta, c.note)
		if status != 422 || !slicesContain(out.Fields[c.field], c.message) {
			t.Errorf("%s: %d %v, want 422 with %s: %q", c.name, status, out.Fields, c.field, c.message)
		}
	}
	if n := e.count(`select count(*) from stock_movements`); n != moves {
		t.Errorf("refused adjustments left %d movements", n-moves)
	}
	if _, _, _, found := e.levelOf(bkk, v); found {
		t.Error("a refused adjustment left a level behind")
	}
	// The bounds themselves, and a 500-character note, are allowed.
	if status, out := e.adjust(bkk, s, v, 1000000, strings.Repeat("é", 500)); status != 201 {
		t.Errorf("the largest adjustment: %d %v", status, out.Fields)
	}
	if status, out := e.adjust(bkk, s, v, -1000000, "back"); status != 201 {
		t.Errorf("the largest negative adjustment: %d %v", status, out.Fields)
	}
}

func slicesContain(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestAdjustmentCannotTakeStockBelowZeroOrReserved(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	if status, out := e.adjust(bkk, s, v, 10, "Opening count"); status != 201 {
		t.Fatalf("stock up: %d %v", status, out.Fields)
	}
	if _, err := e.pool.Exec(context.Background(), `update stock_levels set reserved = 8 where branch_id = $1 and variant_id = $2`, bkk, v); err != nil {
		t.Fatal(err)
	}
	moves := e.count(`select count(*) from stock_movements where variant_id = $1`, v)
	for _, c := range []struct {
		delta   int
		message string
	}{
		{-11, "would make stock negative"},
		{-3, "would go below reserved stock"}, // 7 left, 8 reserved
	} {
		status, out := e.adjust(bkk, s, v, c.delta, "Too many")
		if status != 422 || !slicesContain(out.Fields["delta"], c.message) {
			t.Errorf("delta %d: %d %v, want 422 delta: %q", c.delta, status, out.Fields, c.message)
		}
	}
	if on, res, _, _ := e.levelOf(bkk, v); on != 10 || res != 8 {
		t.Errorf("level after the refusals: on_hand %d reserved %d, want 10 and 8", on, res)
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != moves {
		t.Errorf("a refused adjustment wrote %d movements", n-moves)
	}
	// Down to exactly the reserved stock is fine.
	if status, out := e.adjust(bkk, s, v, -2, "To the limit"); status != 201 || out.Data.Level.OnHand != 8 || out.Data.Level.Available != 0 {
		t.Errorf("down to reserved: %d %+v", status, out.Data.Level)
	}
}

// on_hand is an int32: an adjustment past it is a 422 on delta, not a 500.
func TestAdjustmentCannotMakeStockTooLarge(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	if _, err := e.pool.Exec(context.Background(), `insert into stock_movements (branch_id, variant_id, delta, reason, note) values ($1, $2, $3, 'adjustment', 'test')`, bkk, v, math.MaxInt32-1); err != nil {
		t.Fatal(err)
	}
	moves := e.count(`select count(*) from stock_movements where variant_id = $1`, v)
	status, out := e.adjust(bkk, s, v, 2, "Too many")
	if status != 422 || !slicesContain(out.Fields["delta"], "would make stock too large") {
		t.Errorf("past the maximum: %d %v, want 422 delta: would make stock too large", status, out.Fields)
	}
	if on, _, _, _ := e.levelOf(bkk, v); on != math.MaxInt32-1 {
		t.Errorf("on_hand = %d after the refusal, want %d", on, math.MaxInt32-1)
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != moves {
		t.Errorf("a refused adjustment wrote %d movements", n-moves)
	}
	if status, out := e.adjust(bkk, s, v, 1, "To the maximum"); status != 201 || out.Data.Level.OnHand != math.MaxInt32 {
		t.Errorf("to the maximum: %d %+v", status, out.Data.Level)
	}
}

func TestAdjustmentNeedsStockAdjust(t *testing.T) {
	e := newEnv(t)
	cashier := e.login("cashier.bkk@backroom.test") // reads stock, may not adjust
	v := e.freeVariants(bkk, 1)[0]
	moves := e.count(`select count(*) from stock_movements`)
	status, b := e.call("POST", "/api/v1/stock-adjustments", bkk, cashier, map[string]any{"variant_id": v, "delta": 1, "note": "x"})
	if status != 403 {
		t.Errorf("a cashier adjusting: %d %s, want 403", status, b)
	}
	if n := e.count(`select count(*) from stock_movements`); n != moves {
		t.Errorf("a refused call wrote %d movements", n-moves)
	}
	if status, b := e.call("GET", "/api/v1/stock-movements?cursor=", bkk, cashier, nil); status != 200 {
		t.Errorf("a cashier reading the ledger: %d %s, want 200", status, b)
	}
}

func TestAdjustmentActsInTheHeadersBranchNotTheBodys(t *testing.T) {
	e := newEnv(t)
	s := e.owner()
	v := e.freeVariants(bkk, 1)[0]
	status, b := e.call("POST", "/api/v1/stock-adjustments", bkk, s, map[string]any{"variant_id": v, "delta": 1, "note": "x", "branch_id": cnx})
	if status != 400 {
		t.Errorf("a branch_id in the body: %d %s, want 400", status, b)
	}
	if n := e.count(`select count(*) from stock_movements where variant_id = $1`, v); n != 0 {
		t.Errorf("the refused call wrote %d movements", n)
	}
	if status, _ := e.adjust(cnx, s, v, 4, "In Chiang Mai"); status != 201 {
		t.Fatalf("adjust in cnx: %d", status)
	}
	if on, _, _, found := e.levelOf(bkk, v); found || on != 0 {
		t.Errorf("an adjustment in cnx made a level in bkk: %v %d", found, on)
	}
	if on, _, _, _ := e.levelOf(cnx, v); on != 4 {
		t.Errorf("cnx on_hand = %d, want 4", on)
	}
}

// The database refuses what the API never offers, each with the SQLSTATE of
// its own reason: 23514 (check) for a level set by hand, 23001 (restrict) for
// a delete or a change of the append-only ledger.
func TestTheDatabaseRefusesAHandWrittenLevelOrMovementChange(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, c := range []struct{ name, sql, code string }{
		{"set on_hand", `update stock_levels set on_hand = on_hand + 1`, "23514"},
		{"insert a level with stock", `insert into stock_levels (branch_id, variant_id, on_hand) values ('` + bkk + `', '01940700-0000-7000-8000-000000000009', 3)`, "23514"},
		{"delete a level", `delete from stock_levels`, "23001"},
		{"update a movement", `update stock_movements set delta = delta + 1`, "23001"},
		{"delete a movement", `delete from stock_movements`, "23001"},
	} {
		_, err := e.pool.Exec(ctx, c.sql)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != c.code {
			t.Errorf("%s: %v, want SQLSTATE %s", c.name, err, c.code)
		}
	}
}
