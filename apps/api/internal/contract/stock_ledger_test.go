package contract

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/amornnan19/backroom/apps/api/internal/mailer"
	"github.com/amornnan19/backroom/apps/api/internal/seed"
	"github.com/amornnan19/backroom/apps/api/internal/testdb"
)

const (
	movementsBase   = "/api/v1/stock-movements"
	adjustmentsBase = "/api/v1/stock-adjustments"
)

// notExercisedLedger lists documented responses of the movement and
// adjustment routes no test here can trigger, each with the reason. There are
// none.
var notExercisedLedger = map[string]string{}

func TestStockMovementsAndAdjustmentsResponsesMatchDocument(t *testing.T) {
	doc := loadDoc(t)
	pool := testdb.New(t)
	ctx := context.Background()
	if err := seed.Run(ctx, pool); err != nil {
		t.Fatalf("seed: %v", err)
	}
	srv := newServer(t, pool, mailer.None{Logger: quietLog()})
	x := newExerciser(t, doc, srv.URL)
	owner, csrf := signIn(t, x, "owner@backroom.test")
	cashier, cashierCSRF := signIn(t, x, "cashier.bkk@backroom.test") // BKK only, no stock:adjust

	var bkkMovement, cnxMovement, variant string
	for branch, dst := range map[string]*string{bkkBranch: &bkkMovement, cnxBranch: &cnxMovement} {
		if err := pool.QueryRow(ctx, `select id::text from stock_movements where branch_id = $1 order by id limit 1`, branch).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `select variant_id::text from stock_levels where branch_id = $1 order by id limit 1`, bkkBranch).Scan(&variant); err != nil {
		t.Fatal(err)
	}
	inBKK := map[string]string{"X-Branch-Id": bkkBranch}
	write := map[string]string{"X-Branch-Id": bkkBranch, "X-CSRF-Token": csrf}
	item := movementsBase + "/" + bkkMovement

	// list
	x.do(call{method: "GET", path: movementsBase, header: inBKK, want: 401})
	cursor := x.do(call{method: "GET", path: movementsBase + "?cursor=&per_page=5", session: owner, header: inBKK, want: 200})
	if _, ok := cursor.json()["next_cursor"]; !ok {
		t.Error("a cursor-mode list has no next_cursor")
	}
	next, _ := cursor.json()["next_cursor"].(string)
	x.do(call{method: "GET", path: movementsBase + "?per_page=5&cursor=" + url.QueryEscape(next), session: owner, header: inBKK, want: 200})
	many := x.do(call{method: "GET", path: movementsBase + "?ids=" + bkkMovement + "," + cnxMovement, session: owner, header: inBKK, want: 200})
	if _, ok := many.json()["next_cursor"]; ok {
		t.Error("a many-mode list has a next_cursor")
	}
	filters := `[{"field":"reason","operator":"in","value":["sale","adjustment"]},{"field":"variant.id","operator":"eq","value":"` + variant + `"},{"field":"delta","operator":"lt","value":0}]`
	x.do(call{method: "GET", path: movementsBase + "?cursor=&filters=" + url.QueryEscape(filters), session: owner, header: inBKK, want: 200})
	x.do(call{method: "GET", path: movementsBase, session: owner, want: 400, invalid: true})
	x.do(call{method: "GET", path: movementsBase, session: owner, header: map[string]string{"X-Branch-Id": "not-a-uuid"}, want: 400, invalid: true})
	x.do(call{method: "GET", path: movementsBase, session: cashier, header: map[string]string{"X-Branch-Id": cnxBranch}, want: 403})
	x.do(call{method: "GET", path: movementsBase, session: owner, header: map[string]string{"X-Branch-Id": noBranch}, want: 403})
	x.do(call{method: "GET", path: movementsBase, session: owner, header: inBKK, want: 422, invalid: true})                         // page mode
	x.do(call{method: "GET", path: movementsBase + "?cursor=&sort=delta", session: owner, header: inBKK, want: 422, invalid: true}) // no sort

	// get
	x.do(call{method: "GET", path: item, header: inBKK, want: 401})
	got := x.do(call{method: "GET", path: item, session: owner, header: inBKK, want: 200})
	if got.data()["id"] != bkkMovement {
		t.Errorf("get returned %v", got.data())
	}
	x.do(call{method: "GET", path: item, session: owner, want: 400, invalid: true})
	x.do(call{method: "GET", path: item, session: cashier, header: map[string]string{"X-Branch-Id": cnxBranch}, want: 403})
	x.do(call{method: "GET", path: movementsBase + "/" + uuid.NewString(), session: owner, header: inBKK, want: 404})
	x.do(call{method: "GET", path: movementsBase + "/" + cnxMovement, session: owner, header: inBKK, want: 404}) // another branch's record
	x.do(call{method: "GET", path: movementsBase + "/not-a-uuid", session: owner, header: inBKK, want: 404, invalid: true})

	// The ledger has no write route.
	for _, m := range []string{"PATCH", "PUT", "DELETE"} {
		x.do(call{method: m, path: item, body: "{}", session: owner, header: write, want: 405})
		x.do(call{method: m, path: movementsBase, body: "{}", session: owner, header: write, want: 405})
	}
	x.do(call{method: "GET", path: adjustmentsBase, session: owner, header: inBKK, want: 405})

	// adjust
	body := map[string]any{"variant_id": variant, "delta": 2, "note": "Recount"}
	x.do(call{method: "POST", path: adjustmentsBase, body: body, header: write, want: 401})
	x.do(call{method: "POST", path: adjustmentsBase, body: body, session: owner, header: map[string]string{"X-Branch-Id": bkkBranch, "X-CSRF-Token": "wrong"}, want: 403, invalid: true})
	x.do(call{method: "POST", path: adjustmentsBase, body: body, session: cashier, header: map[string]string{"X-Branch-Id": bkkBranch, "X-CSRF-Token": cashierCSRF}, want: 403}) // no stock:adjust
	x.do(call{method: "POST", path: adjustmentsBase, body: body, session: cashier, header: map[string]string{"X-Branch-Id": cnxBranch, "X-CSRF-Token": cashierCSRF}, want: 403})
	x.do(call{method: "POST", path: adjustmentsBase, body: body, session: owner, header: map[string]string{"X-CSRF-Token": csrf}, want: 400, invalid: true}) // no branch
	created := x.do(call{method: "POST", path: adjustmentsBase, body: body, session: owner, header: write, want: 201})
	level, _ := created.data()["level"].(map[string]any)
	movement, _ := created.data()["movement"].(map[string]any)
	if movement["delta"] != float64(2) || movement["reason"] != "adjustment" || movement["note"] != "Recount" || level["variant"] == nil {
		t.Errorf("the adjustment answered %v", created.data())
	}
	x.do(call{method: "GET", path: movementsBase + "/" + movement["id"].(string), session: owner, header: inBKK, want: 200})
	x.do(call{method: "POST", path: adjustmentsBase, body: map[string]any{"zzz_unknown_field": 1}, session: owner, header: write, want: 400, invalid: true})
	x.do(call{method: "POST", path: adjustmentsBase, body: map[string]any{"variant_id": variant, "delta": 2, "note": "x", "branch_id": cnxBranch}, session: owner, header: write, want: 400, invalid: true})
	x.do(call{method: "POST", path: adjustmentsBase, body: `{"x":"` + strings.Repeat("a", 1<<20) + `"}`, session: owner, header: write, want: 413, invalid: true})
	x.do(call{method: "POST", path: adjustmentsBase, body: "{}", contentType: "text/plain", session: owner, header: write, want: 415, invalid: true})
	x.do(call{method: "POST", path: adjustmentsBase, body: map[string]any{"variant_id": variant, "delta": 0, "note": "x"}, session: owner, header: write, want: 422})
	x.do(call{method: "POST", path: adjustmentsBase, body: map[string]any{"variant_id": variant, "delta": -1000000, "note": "x"}, session: owner, header: write, want: 422})
	x.do(call{method: "POST", path: adjustmentsBase, body: map[string]any{"variant_id": uuid.NewString(), "delta": 1, "note": "x"}, session: owner, header: write, want: 422})

	// 503: while a table lock holds the statement past the pool's statement
	// timeout. The branch check reads other tables and passes.
	busy := newServer(t, slowPool(t, pool), mailer.None{Logger: quietLog()})
	bx := x.at(busy.URL)
	for _, table := range []string{"stock_movements", "stock_levels"} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `lock table `+table+` in access exclusive mode`); err != nil {
			t.Fatal(err)
		}
		calls := []call{{method: "GET", path: movementsBase + "?cursor="}, {method: "GET", path: item}}
		if table == "stock_levels" {
			calls = []call{{method: "POST", path: adjustmentsBase, body: body}}
		}
		for _, c := range calls {
			c.session, c.header, c.want = owner, write, 503
			if res := bx.do(c); res.header.Get("Retry-After") == "" {
				t.Errorf("%s %s: 503 without Retry-After", c.method, c.path)
			}
		}
		_ = tx.Rollback(ctx)
	}

	x.requireExercised([]string{movementsBase, adjustmentsBase}, notExercisedLedger)
}
